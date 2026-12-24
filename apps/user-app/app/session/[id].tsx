import { Stack, useLocalSearchParams } from "expo-router";
import { useCallback, useEffect, useRef, useState } from "react";
import { ActivityIndicator, Pressable, ScrollView, StyleSheet, Text, View } from "react-native";
import {
  ageLabel,
  apiErrorMessage,
  formatPaise,
  formatShowDate,
  formatShowTime,
  gstRateLabel,
  type LayoutCategory,
  type MapSeat,
  type PublicTicketType,
  type SessionDetail,
} from "@bookmyseat/types";
import { CheckoutView, type Held } from "@/components/Checkout";
import { SeatGrid } from "@/components/SeatGrid";
import { Button, ErrorText } from "@/components/ui";
import { api, newIdempotencyKey } from "@/lib/api";
import { colors, spacing, type } from "@/theme/theme";

const MAX_PER_ORDER = 10;
const POLL_MS = 5000;

/** An event session: GA quantity steppers, or the seat map for seated sessions. */
export default function SessionScreen() {
  const { id } = useLocalSearchParams<{ id: string }>();
  const [session, setSession] = useState<SessionDetail | null>(null);
  const [types, setTypes] = useState<PublicTicketType[]>([]);
  const [seats, setSeats] = useState<MapSeat[] | null>(null);
  const [categories, setCategories] = useState<LayoutCategory[]>([]);
  const [qty, setQty] = useState<Record<string, number>>({});
  const [selected, setSelected] = useState<string[]>([]);
  const [held, setHeld] = useState<Held | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const holdKey = useRef<string | null>(null);
  const seated = session?.seating_mode === "seated";

  const load = useCallback(async () => {
    if (!id) return;
    const { data } = await api.GET("/api/v1/sessions/{sessionId}", { params: { path: { sessionId: id } } }).catch(() => ({ data: undefined }));
    if (!data) return setError("Couldn't load this session");
    setSession(data.session);
    setTypes(data.ticket_types);
    if (data.session.seating_mode === "seated") {
      const m = await api.GET("/api/v1/sessions/{sessionId}/seats", { params: { path: { sessionId: id } } }).catch(() => ({ data: undefined }));
      if (m.data) {
        setSeats(m.data.seats);
        setCategories(m.data.categories);
      }
    }
  }, [id]);

  useEffect(() => {
    load();
  }, [load]);

  useEffect(() => {
    if (held || !seated) return;
    const t = setInterval(load, POLL_MS);
    return () => clearInterval(t);
  }, [held, seated, load]);

  useEffect(() => {
    if (held || !seats) return;
    setSelected((cur) => cur.filter((sid) => seats.find((s) => s.seat_id === sid)?.status === "available"));
  }, [seats, held]);

  const priceOf = new Map(types.filter((t) => t.seat_category).map((t) => [t.seat_category as string, t.price_paise]));
  const count = seated ? selected.length : Object.values(qty).reduce((a, b) => a + b, 0);
  const total = seated
    ? selected.reduce((a, sid) => a + (priceOf.get(seats?.find((s) => s.seat_id === sid)?.category ?? "") ?? 0), 0)
    : types.reduce((a, t) => a + (qty[t.id] ?? 0) * t.price_paise, 0);

  function step(t: PublicTicketType, d: number) {
    setQty((cur) => {
      if (d > 0 && count >= MAX_PER_ORDER) return cur;
      return { ...cur, [t.id]: Math.max(0, Math.min((cur[t.id] ?? 0) + d, t.per_order_max, t.remaining)) };
    });
  }

  async function hold() {
    if (!id) return;
    setBusy(true);
    setError(null);
    holdKey.current ??= newIdempotencyKey();
    const body = seated
      ? { seat_ids: selected }
      : { items: Object.entries(qty).filter(([, n]) => n > 0).map(([ticket_type_id, quantity]) => ({ ticket_type_id, quantity })) };
    const { data, error: err } = await api
      .POST("/api/v1/sessions/{sessionId}/holds", { params: { path: { sessionId: id }, header: { "Idempotency-Key": holdKey.current } }, body })
      .catch(() => ({ data: undefined, error: { error: { code: "network", message: "Network error. Try again." } } }));
    setBusy(false);
    holdKey.current = null;
    if (!data) {
      setError(apiErrorMessage(err));
      load();
      return;
    }
    setHeld(data);
  }

  if (!session) return error ? <ErrorText>{error}</ErrorText> : <ActivityIndicator style={{ marginTop: spacing.xxl }} color={colors.primary} />;

  if (held) {
    return (
      <CheckoutView
        held={held}
        changeLabel={seated ? "Change seats" : "Change tickets"}
        onRelease={async () => {
          await api.POST("/api/v1/bookings/{bookingId}/release", { params: { path: { bookingId: held.booking.id } } }).catch(() => undefined);
          setHeld(null);
          setSelected([]);
          load();
        }}
      />
    );
  }

  const tiers = session.cancellation_policy.tiers;
  return (
    <View style={{ flex: 1, backgroundColor: colors.bg }}>
      <Stack.Screen options={{ title: session.event_title }} />
      <ScrollView contentContainerStyle={{ padding: spacing.lg }}>
        <Text style={type.caption}>
          {[session.venue_name, session.screen_name].filter(Boolean).join(", ")} · {formatShowDate(session.starts_at)}, {formatShowTime(session.starts_at)} ·{" "}
          {ageLabel(session.age_limit)}
        </Text>
        <Text style={[type.caption, { marginTop: spacing.xs }]}>
          {tiers.length === 0 ? "Tickets can't be cancelled." : `Cancellation: ${tiers.map((t) => `${t.refund_bps / 100}% up to ${t.hours_before}h before`).join(", ")}`}
        </Text>
        {!session.bookable ? (
          <ErrorText>This session is no longer open for booking.</ErrorText>
        ) : seated ? (
          seats ? (
            <>
              <Text style={[type.caption, { marginTop: spacing.xs }]}>
                {types.filter((t) => t.seat_category).map((t) => `${t.name} ${formatPaise(t.price_paise)}`).join("  ·  ")}
              </Text>
              <SeatGrid
                seats={seats}
                selected={selected}
                categories={categories}
                stageLabel="Stage this way"
                onToggle={(s) =>
                  s.status === "available" &&
                  setSelected((cur) => (cur.includes(s.seat_id) ? cur.filter((x) => x !== s.seat_id) : cur.length >= MAX_PER_ORDER ? cur : [...cur, s.seat_id]))
                }
              />
            </>
          ) : (
            <ActivityIndicator style={{ marginTop: spacing.xl }} color={colors.primary} />
          )
        ) : (
          types.map((t) => {
            const n = qty[t.id] ?? 0;
            return (
              <View key={t.id} style={styles.row}>
                <View style={{ flex: 1 }}>
                  <Text style={[type.body, { fontWeight: "600" }]}>{t.name}</Text>
                  {!!t.description && <Text style={type.caption}>{t.description}</Text>}
                  <Text style={type.caption}>
                    {formatPaise(t.price_paise)} incl. GST {gstRateLabel(t.gst_rate_bps)}
                  </Text>
                </View>
                {t.remaining <= 0 ? (
                  <Text style={type.caption}>Sold out</Text>
                ) : !t.on_sale ? (
                  <Text style={type.caption}>Not on sale</Text>
                ) : (
                  <View style={{ flexDirection: "row", alignItems: "center", gap: spacing.md }}>
                    <Stepper label="−" a11y={`Remove one ${t.name}`} disabled={n === 0} onPress={() => step(t, -1)} />
                    <Text style={[type.body, { width: 18, textAlign: "center" }]}>{n}</Text>
                    <Stepper
                      label="+"
                      a11y={`Add one ${t.name}`}
                      disabled={n >= Math.min(t.per_order_max, t.remaining) || count >= MAX_PER_ORDER}
                      onPress={() => step(t, 1)}
                    />
                  </View>
                )}
              </View>
            );
          })
        )}
        {error && <ErrorText>{error}</ErrorText>}
      </ScrollView>
      <View style={styles.footer}>
        <Text style={type.body}>
          {count === 0 ? (seated ? "Pick your seats" : "Choose tickets") : `${count} ticket${count > 1 ? "s" : ""} · ${formatPaise(total)} + fee`}
        </Text>
        <View style={{ width: 150 }}>
          <Button title="Continue" onPress={hold} disabled={count === 0 || !session.bookable} loading={busy} />
        </View>
      </View>
    </View>
  );
}

function Stepper({ label, a11y, disabled, onPress }: { label: string; a11y: string; disabled: boolean; onPress: () => void }) {
  return (
    <Pressable
      onPress={onPress}
      disabled={disabled}
      accessibilityRole="button"
      accessibilityLabel={a11y}
      style={[styles.stepper, disabled && { opacity: 0.4 }]}
    >
      <Text style={{ fontSize: 18, color: colors.primary }}>{label}</Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  row: {
    flexDirection: "row", alignItems: "center", gap: spacing.md, paddingVertical: spacing.md,
    borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.line,
  },
  stepper: { width: 32, height: 32, borderRadius: 16, borderWidth: 1, borderColor: colors.primary, alignItems: "center", justifyContent: "center" },
  footer: {
    flexDirection: "row", alignItems: "center", justifyContent: "space-between", padding: spacing.lg,
    backgroundColor: colors.surface, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.line,
  },
});
