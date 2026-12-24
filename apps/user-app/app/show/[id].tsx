import { Stack, useLocalSearchParams } from "expo-router";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ActivityIndicator, ScrollView, StyleSheet, Text, View } from "react-native";
import {
  apiErrorCode,
  apiErrorMessage,
  categoryName,
  formatPaise,
  formatShowDate,
  formatShowTime,
  type LayoutCategory,
  type MapSeat,
  type Price,
  type ShowDetail,
} from "@bookmyseat/types";
import { CheckoutView, type Held } from "@/components/Checkout";
import { SeatGrid } from "@/components/SeatGrid";
import { Button, ErrorText } from "@/components/ui";
import { api, newIdempotencyKey } from "@/lib/api";
import { colors, spacing, type } from "@/theme/theme";

const MAX_SEATS = 10;
// Expo Go has no EventSource, so the app polls the seat map while this screen
// is open (the web uses the live SSE stream).
const POLL_MS = 5000;

export default function ShowScreen() {
  const { id } = useLocalSearchParams<{ id: string }>();
  const [show, setShow] = useState<ShowDetail | null>(null);
  const [prices, setPrices] = useState<Price[]>([]);
  const [categories, setCategories] = useState<LayoutCategory[]>([]);
  const [seats, setSeats] = useState<MapSeat[] | null>(null);
  const [selected, setSelected] = useState<string[]>([]);
  const [held, setHeld] = useState<Held | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const holdKey = useRef<string | null>(null);
  const priceOf = useMemo(() => new Map(prices.map((p) => [p.category, p.price_paise])), [prices]);

  const loadSeats = useCallback(async () => {
    if (!id) return;
    const { data } = await api.GET("/api/v1/shows/{showId}/seats", { params: { path: { showId: id } } }).catch(() => ({ data: undefined }));
    if (data) {
      setSeats(data.seats);
      setCategories(data.categories);
    }
  }, [id]);

  useEffect(() => {
    if (!id) return;
    api.GET("/api/v1/shows/{showId}", { params: { path: { showId: id } } }).then(({ data }) => {
      if (data) {
        setShow(data.show);
        setPrices(data.prices);
      }
    });
    loadSeats();
  }, [id, loadSeats]);

  useEffect(() => {
    if (held) return;
    const t = setInterval(loadSeats, POLL_MS);
    return () => clearInterval(t);
  }, [held, loadSeats]);

  // Drop seats that someone else took meanwhile.
  useEffect(() => {
    if (held || !seats) return;
    setSelected((cur) => cur.filter((sid) => seats.find((s) => s.seat_id === sid)?.status === "available"));
  }, [seats, held]);

  function toggle(s: MapSeat) {
    if (s.status !== "available") return;
    setSelected((cur) => (cur.includes(s.seat_id) ? cur.filter((x) => x !== s.seat_id) : cur.length >= MAX_SEATS ? cur : [...cur, s.seat_id]));
  }

  async function hold() {
    if (!id) return;
    setBusy(true);
    setError(null);
    holdKey.current ??= newIdempotencyKey();
    const { data, error: err } = await api
      .POST("/api/v1/shows/{showId}/holds", { params: { path: { showId: id }, header: { "Idempotency-Key": holdKey.current } }, body: { seat_ids: selected } })
      .catch(() => ({ data: undefined, error: { error: { code: "network", message: "Network error. Try again." } } }));
    setBusy(false);
    holdKey.current = null;
    if (!data) {
      setError(apiErrorMessage(err));
      if (apiErrorCode(err) === "seats_unavailable") loadSeats();
      return;
    }
    setHeld(data);
  }

  if (!show || !seats) return <ActivityIndicator style={{ marginTop: spacing.xxl }} color={colors.primary} />;

  if (held) {
    return (
      <CheckoutView
        held={held}
        onRelease={async () => {
          await api.POST("/api/v1/bookings/{bookingId}/release", { params: { path: { bookingId: held.booking.id } } }).catch(() => undefined);
          setHeld(null);
          setSelected([]);
          loadSeats();
        }}
      />
    );
  }

  const tickets = selected.reduce((a, sid) => {
    const s = seats.find((x) => x.seat_id === sid);
    return a + (s ? (priceOf.get(s.category) ?? 0) : 0);
  }, 0);

  return (
    <View style={{ flex: 1, backgroundColor: colors.bg }}>
      <Stack.Screen options={{ title: show.movie_title }} />
      <ScrollView contentContainerStyle={{ padding: spacing.lg }}>
        <Text style={type.caption}>
          {show.venue_name} · {show.screen_name} · {formatShowDate(show.starts_at)}, {formatShowTime(show.starts_at)} · {show.language} {show.format}
        </Text>
        <Text style={[type.caption, { marginTop: spacing.xs }]}>
          {prices.map((p) => `${categoryName(p.category, categories)} ${formatPaise(p.price_paise)}`).join("  ·  ")}
        </Text>
        <SeatGrid seats={seats} selected={selected} categories={categories} onToggle={toggle} stageLabel="Screen this way" />
        {error && <ErrorText>{error}</ErrorText>}
      </ScrollView>
      <View style={footer.bar}>
        <Text style={type.body}>
          {selected.length === 0 ? "Pick your seats" : `${selected.length} seat${selected.length > 1 ? "s" : ""} · ${formatPaise(tickets)} + fee`}
        </Text>
        <View style={{ width: 150 }}>
          <Button title="Continue" onPress={hold} disabled={selected.length === 0} loading={busy} />
        </View>
      </View>
    </View>
  );
}

const footer = StyleSheet.create({
  bar: {
    flexDirection: "row", alignItems: "center", justifyContent: "space-between", padding: spacing.lg,
    backgroundColor: colors.surface, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.line,
  },
});
