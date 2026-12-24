import { router, Stack, useLocalSearchParams } from "expo-router";
import { useCallback, useEffect, useRef, useState } from "react";
import { ActivityIndicator, Linking, Pressable, ScrollView, StyleSheet, Text, TextInput, View } from "react-native";
import {
  apiErrorMessage,
  formatPaise,
  formatShowDate,
  formatShowTime,
  istToday,
  minutesLabel,
  type PublicRestaurant,
  type PublicSlots,
} from "@bookmyseat/types";
import { CheckoutView, type Held } from "@/components/Checkout";
import { Chip } from "@/components/EventsHome";
import { RestaurantCover } from "@/components/RestaurantsHome";
import { Button, ErrorText } from "@/components/ui";
import { api, newIdempotencyKey } from "@/lib/api";
import { colors, radius, spacing, type } from "@/theme/theme";

const FEE_GST_BPS = 1800;
const DAYS = 7;

function dayLabel(d: string, i: number) {
  if (i === 0) return "Today";
  if (i === 1) return "Tomorrow";
  return formatShowDate(`${d}T12:00:00+05:30`);
}

/** A restaurant: details, then date → party → time → request → reserve (free) or hold + pay the deposit. */
export default function RestaurantScreen() {
  const { slug } = useLocalSearchParams<{ slug: string }>();
  const days = Array.from({ length: DAYS }, (_, i) => istToday(i));
  const [r, setR] = useState<PublicRestaurant | null>(null);
  const [names, setNames] = useState<Record<string, string>>({});
  const [date, setDate] = useState(days[0] ?? istToday());
  const [party, setParty] = useState(2);
  const [slots, setSlots] = useState<PublicSlots | null>(null);
  const [slotId, setSlotId] = useState<string | null>(null);
  const [request, setRequest] = useState("");
  const [held, setHeld] = useState<Held | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const key = useRef<string | null>(null);

  useEffect(() => {
    if (!slug) return;
    (async () => {
      const [a, c] = await Promise.all([
        api.GET("/api/v1/restaurants/{slug}", { params: { path: { slug } } }).catch(() => ({ data: undefined })),
        api.GET("/api/v1/cuisines").catch(() => ({ data: undefined })),
      ]);
      if (!a.data) return setError("Couldn't load this restaurant");
      setR(a.data.restaurant);
      setNames(Object.fromEntries((c.data?.cuisines ?? []).map((x) => [x.slug, x.name])));
    })();
  }, [slug]);

  const loadSlots = useCallback(async () => {
    if (!slug) return;
    const { data } = await api
      .GET("/api/v1/restaurants/{slug}/slots", { params: { path: { slug }, query: { date, party } } })
      .catch(() => ({ data: undefined }));
    setSlots(data ?? null);
  }, [slug, date, party]);

  useEffect(() => {
    setSlotId(null);
    key.current = null;
    setSlots(null);
    loadSlots();
  }, [loadSlots]);

  async function reserve() {
    if (!slotId) return;
    setBusy(true);
    setError(null);
    key.current ??= newIdempotencyKey();
    const { data, error: err } = await api
      .POST("/api/v1/restaurant-slots/{slotId}/reservations", {
        params: { path: { slotId }, header: { "Idempotency-Key": key.current } },
        body: { party_size: party, special_request: request.trim() || undefined },
      })
      .catch(() => ({ data: undefined, error: { error: { code: "network", message: "Network error. Try again." } } }));
    setBusy(false);
    key.current = null;
    if (!data) {
      setError(apiErrorMessage(err));
      loadSlots();
      return;
    }
    if (!data.checkout) {
      router.replace({ pathname: "/booking/[id]", params: { id: data.booking.id } });
      return;
    }
    setHeld({ booking: data.booking, checkout: data.checkout });
  }

  if (!r) return error ? <ErrorText>{error}</ErrorText> : <ActivityIndicator style={{ marginTop: spacing.xxl }} color={colors.primary} />;

  if (held) {
    return (
      <CheckoutView
        held={held}
        changeLabel="Change table"
        onRelease={async () => {
          await api.POST("/api/v1/bookings/{bookingId}/release", { params: { path: { bookingId: held.booking.id } } }).catch(() => undefined);
          setHeld(null);
          loadSlots();
        }}
      />
    );
  }

  const slot = slots?.slots.find((s) => s.id === slotId) ?? null;
  const deposit = slots?.deposit ?? null;
  const feeGst = deposit ? Math.round((deposit.fee_paise * FEE_GST_BPS) / 10000) : 0;
  const tiers = r.cancellation_policy.tiers;

  return (
    <View style={{ flex: 1, backgroundColor: colors.bg }}>
      <Stack.Screen options={{ title: r.name }} />
      <ScrollView contentContainerStyle={{ padding: spacing.lg, paddingBottom: spacing.xxl }} keyboardShouldPersistTaps="handled">
        <RestaurantCover slug={r.slug} name={r.name} uri={r.photos[0]} height={180} />
        <Text style={[type.title, { marginTop: spacing.md }]}>{r.name}</Text>
        <Text style={type.caption}>
          {r.cuisines.map((c) => names[c] ?? c).join(", ")}
          {r.veg_only ? " · Pure veg" : ""} · {formatPaise(r.cost_for_two_paise)} for two
        </Text>
        <Pressable onPress={() => Linking.openURL(r.map_url)} accessibilityRole="link">
          <Text style={[type.caption, { marginTop: spacing.xs }]}>
            {r.venue_name}, {r.venue_address} · <Text style={{ color: colors.primary }}>Map</Text>
          </Text>
        </Pressable>
        {!!r.description && <Text style={[type.body, { marginTop: spacing.md }]}>{r.description}</Text>}

        <View style={styles.card}>
          <Text style={type.heading}>Book a table</Text>
          <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm, marginTop: spacing.md }}>
            {days.map((d, i) => (
              <Chip key={d} label={dayLabel(d, i)} active={date === d} onPress={() => setDate(d)} />
            ))}
          </ScrollView>

          <View style={{ flexDirection: "row", alignItems: "center", gap: spacing.md, marginTop: spacing.md }}>
            <Text style={type.body}>Guests</Text>
            <Pressable style={styles.step} onPress={() => setParty((p) => Math.max(1, p - 1))} accessibilityLabel="One fewer guest">
              <Text style={styles.stepText}>−</Text>
            </Pressable>
            <Text style={[type.body, { fontWeight: "600", minWidth: 20, textAlign: "center" }]}>{party}</Text>
            <Pressable style={styles.step} onPress={() => setParty((p) => Math.min(r.max_party_size, p + 1))} accessibilityLabel="One more guest">
              <Text style={styles.stepText}>+</Text>
            </Pressable>
          </View>

          <Text style={[type.caption, { marginTop: spacing.md }]}>Pick a time</Text>
          {slots === null ? (
            <ActivityIndicator style={{ marginTop: spacing.sm }} color={colors.primary} />
          ) : slots.slots.length === 0 ? (
            <Text style={[type.caption, { marginTop: spacing.sm }]}>No tables left to book on this day. Try another date.</Text>
          ) : (
            <View style={{ flexDirection: "row", flexWrap: "wrap", gap: spacing.sm, marginTop: spacing.sm }}>
              {slots.slots.map((s) => {
                const active = slotId === s.id;
                return (
                  <Pressable
                    key={s.id}
                    disabled={!s.available}
                    onPress={() => setSlotId(s.id)}
                    accessibilityRole="button"
                    accessibilityState={{ selected: active, disabled: !s.available }}
                    style={[styles.slot, active && styles.slotActive, !s.available && { opacity: 0.35 }]}
                  >
                    <Text style={{ color: active ? colors.surface : colors.ink, fontWeight: "500" }}>{formatShowTime(s.starts_at)}</Text>
                    {s.offer_text && s.available && <Text style={{ color: active ? colors.surface : colors.accent, fontSize: 10 }}>Offer</Text>}
                  </Pressable>
                );
              })}
            </View>
          )}
          {slot?.offer_text && <Text style={{ color: colors.accent, fontWeight: "600", marginTop: spacing.sm }}>Offer: {slot.offer_text}</Text>}

          <TextInput
            value={request}
            onChangeText={setRequest}
            maxLength={200}
            placeholder="Special request (optional)"
            placeholderTextColor={colors.muted}
            style={styles.input}
          />

          {r.reservation_mode === "deposit" && deposit ? (
            <Text style={[type.caption, { marginTop: spacing.md }]}>
              Deposit {formatPaise(deposit.amount_paise)} for {party} (GST included), deducted from your bill at the restaurant. Plus convenience fee{" "}
              {formatPaise(deposit.fee_paise)} + GST {formatPaise(feeGst)}.{" "}
              {tiers.length === 0
                ? "Deposits are not refundable."
                : `Cancel: ${tiers.map((t) => `${t.refund_bps / 100}% back up to ${t.hours_before}h before`).join(", ")}.`}
            </Text>
          ) : (
            <Text style={[type.caption, { marginTop: spacing.md }]}>
              Free reservation, nothing to pay now. Cancel free up to {minutesLabel(r.free_cancel_minutes)} before. Three no-shows in 90 days pauses free
              reservations.
            </Text>
          )}
          {error && <ErrorText>{error}</ErrorText>}
          <View style={{ marginTop: spacing.md }}>
            <Button
              title={
                !slot
                  ? "Pick a time"
                  : r.reservation_mode === "deposit" && deposit
                    ? `Reserve · pay ${formatPaise(deposit.amount_paise + deposit.fee_paise + feeGst)}`
                    : `Reserve at ${formatShowTime(slot.starts_at)}`
              }
              onPress={reserve}
              disabled={!slot}
              loading={busy}
            />
          </View>
        </View>

        <View style={styles.card}>
          <Text style={type.heading}>Opening hours</Text>
          {[...r.opening_hours.slice(1), ...r.opening_hours.slice(0, 1)].map((d) => (
            <View key={d.weekday} style={{ flexDirection: "row", justifyContent: "space-between", marginTop: spacing.xs }}>
              <Text style={type.caption}>{d.day}</Text>
              <Text style={type.body}>{d.text === "closed" ? "Closed" : d.text}</Text>
            </View>
          ))}
          {r.amenities.length > 0 && <Text style={[type.caption, { marginTop: spacing.md }]}>{r.amenities.join(" · ")}</Text>}
        </View>
      </ScrollView>
    </View>
  );
}

const styles = StyleSheet.create({
  card: { backgroundColor: colors.surface, borderRadius: radius.card, padding: spacing.lg, borderWidth: 1, borderColor: colors.line, marginTop: spacing.lg },
  step: { width: 34, height: 34, borderRadius: 17, borderWidth: 1, borderColor: colors.line, alignItems: "center", justifyContent: "center" },
  stepText: { fontSize: 18, color: colors.ink },
  slot: { paddingHorizontal: spacing.md, paddingVertical: spacing.sm, borderRadius: radius.btn, borderWidth: 1, borderColor: colors.line, alignItems: "center", minWidth: 72 },
  slotActive: { backgroundColor: colors.ink, borderColor: colors.ink },
  input: { marginTop: spacing.md, borderWidth: 1, borderColor: colors.line, borderRadius: radius.btn, padding: spacing.md, color: colors.ink, fontSize: 15 },
});
