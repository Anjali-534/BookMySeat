import { Stack, useLocalSearchParams } from "expo-router";
import { useCallback, useEffect, useRef, useState } from "react";
import { ActivityIndicator, Alert, ScrollView, StyleSheet, Text, View } from "react-native";
import {
  apiErrorMessage,
  BOOKING_STATUS_LABELS,
  FLIGHT_CANCEL_REASONS,
  formatPaise,
  formatShowDate,
  formatShowTime,
  gstRateLabel,
  RESERVATION_STATUS_LABELS,
  tableLabel,
  type Booking,
} from "@bookmyseat/types";
import { BusTicket } from "@/components/BusTicket";
import { FareChangeCard, FlightTicket } from "@/components/FlightTicket";
import { Poster } from "@/components/Poster";
import { RestaurantCover } from "@/components/RestaurantsHome";
import { TicketQR } from "@/components/TicketQR";
import { Button, ErrorText } from "@/components/ui";
import { addToCalendar } from "@/lib/calendar";
import { api, newIdempotencyKey } from "@/lib/api";
import { colors, radius, spacing, type } from "@/theme/theme";

const REFUND: Record<string, string> = {
  pending: "Refund queued",
  processing: "Refund in progress (5-7 working days)",
  processed: "Refunded",
  failed: "Refund failed: support has been notified",
};

const BUS_CANCEL: Record<string, string> = {
  user: "You cancelled this ticket.",
  ticket_failed: "The operator couldn't issue your ticket. You get a full refund, including the convenience fee.",
  operator_cancelled: "The operator cancelled this bus. You get a full refund, including the convenience fee.",
  late_payment: "Your payment arrived after the seats were released. It's being refunded in full.",
  admin: "Cancelled by support.",
};

export default function BookingScreen() {
  const { id } = useLocalSearchParams<{ id: string }>();
  const [b, setB] = useState<Booking | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const key = useRef<string | null>(null);

  const load = useCallback(async () => {
    if (!id) return;
    const { data, error: err } = await api.GET("/api/v1/bookings/{bookingId}", { params: { path: { bookingId: id } } }).catch(() => ({ data: undefined, error: undefined }));
    if (data) setB(data.booking);
    else setError(apiErrorMessage(err, "Couldn't load this booking"));
  }, [id]);

  useEffect(() => {
    load();
  }, [load]);

  // Keep checking while a payment or refund is still in flight.
  const inFlight = !!b && (b.status === "pending_payment" || b.status === "processing" || b.refunds.some((r) => r.status === "pending" || r.status === "processing"));
  useEffect(() => {
    if (!inFlight) return;
    const t = setInterval(load, 4000);
    return () => clearInterval(t);
  }, [inFlight, load]);

  function confirmCancel() {
    if (!b) return;
    const freeTable = b.vertical === "restaurant" && b.total_paise === 0;
    const bus = b.vertical === "bus";
    const flight = b.vertical === "flight";
    const br = b.cancellation.breakdown;
    Alert.alert(
      freeTable ? "Cancel reservation?" : bus || flight ? "Cancel ticket?" : "Cancel booking?",
      freeTable
        ? "The restaurant is told straight away."
        : flight
          ? b.cancellation.free_cancel
            ? `The airline moved this flight, so you'll get all ${formatPaise(b.cancellation.refund_paise)} back, convenience fee included, within 14 working days.`
            : `You'll get ${formatPaise(b.cancellation.refund_paise)} back within 14 working days (usually 5-7).${br ? ` The airline keeps ${formatPaise(br.charge_paise + br.gst_not_refunded_paise)}, GST included.` : ""} The convenience fee isn't refunded.`
        : `You'll get ${formatPaise(b.cancellation.refund_paise)} back in 5-7 working days. ${bus ? "The operator's cancellation charge and the convenience fee aren't refunded." : "The convenience fee isn't refunded."}`,
      [
        { text: freeTable ? "Keep table" : "Keep booking", style: "cancel" },
        { text: freeTable ? "Cancel reservation" : "Cancel booking", style: "destructive", onPress: cancel },
      ],
    );
  }

  async function cancel() {
    if (!b) return;
    setBusy(true);
    key.current ??= newIdempotencyKey();
    const { data, error: err } = await api
      .POST("/api/v1/bookings/{bookingId}/cancel", { params: { path: { bookingId: b.id }, header: { "Idempotency-Key": key.current } } })
      .catch(() => ({ data: undefined, error: undefined }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err, "Couldn't cancel. Try again."));
    key.current = null;
    setB(data.booking);
  }

  if (!b) return error ? <ErrorText>{error}</ErrorText> : <ActivityIndicator style={{ marginTop: spacing.xxl }} color={colors.primary} />;
  const s = b.show;
  const confirmed = b.status === "confirmed";
  const rv = b.reservation;
  const table = b.vertical === "restaurant" && rv !== null;

  if (b.vertical === "bus" && b.bus) {
    return (
      <ScrollView style={{ flex: 1, backgroundColor: colors.bg }} contentContainerStyle={{ padding: spacing.lg, gap: spacing.lg }}>
        <Stack.Screen options={{ title: "Your bus ticket" }} />
        <BusTicket booking={b} bus={b.bus} />
        {b.status === "pending_payment" && <Text style={type.caption}>Confirming your payment…</Text>}
        {b.status === "processing" && <Text style={type.caption}>Payment received. We're getting your ticket from the operator…</Text>}
        {b.cancel_reason && <Text style={[type.caption, { color: colors.warning }]}>{BUS_CANCEL[b.cancel_reason] ?? "This booking was cancelled."}</Text>}
        {error && <ErrorText>{error}</ErrorText>}
        {confirmed && b.cancellation.cancellable && <Button title="Cancel ticket" variant="ghost" onPress={confirmCancel} loading={busy} />}
        {confirmed && !b.cancellation.cancellable && b.cancellation.reason ? (
          <Text style={[type.caption, { textAlign: "center" }]}>{b.cancellation.reason}</Text>
        ) : null}
      </ScrollView>
    );
  }

  if (b.vertical === "flight" && b.flight) {
    const f = b.flight;
    return (
      <ScrollView style={{ flex: 1, backgroundColor: colors.bg }} contentContainerStyle={{ padding: spacing.lg, gap: spacing.lg }}>
        <Stack.Screen options={{ title: "Your flight ticket" }} />
        {f.fare_change && <FareChangeCard key={f.fare_change.checkout.order_id} bookingId={b.id} change={f.fare_change} onSettled={load} />}
        <FlightTicket booking={b} flight={f} />
        {b.status === "pending_payment" && <Text style={type.caption}>Confirming your payment…</Text>}
        {b.status === "processing" && !f.fare_change && <Text style={type.caption}>Payment received. We're getting your ticket from the airline…</Text>}
        {b.cancel_reason && <Text style={[type.caption, { color: colors.warning }]}>{FLIGHT_CANCEL_REASONS[b.cancel_reason] ?? "This booking was cancelled."}</Text>}
        {error && <ErrorText>{error}</ErrorText>}
        {confirmed && b.cancellation.cancellable && <Button title="Cancel ticket" variant="ghost" onPress={confirmCancel} loading={busy} />}
        {confirmed && !b.cancellation.cancellable && b.cancellation.reason ? (
          <Text style={[type.caption, { textAlign: "center" }]}>{b.cancellation.reason}</Text>
        ) : null}
      </ScrollView>
    );
  }

  return (
    <ScrollView style={{ flex: 1, backgroundColor: colors.bg }} contentContainerStyle={{ padding: spacing.lg, gap: spacing.lg }}>
      <Stack.Screen options={{ title: table ? "Your table" : "Your ticket" }} />
      <View style={styles.card}>
        <View style={{ flexDirection: "row", gap: spacing.md }}>
          {table ? (
            <View style={{ width: 80 }}>
              <RestaurantCover slug={s.slug} name={s.title} uri={s.poster_url ?? undefined} height={80} />
            </View>
          ) : (
            <Poster slug={s.slug} title={s.title} uri={s.poster_url} width={80} />
          )}
          <View style={{ flex: 1 }}>
            <Text style={[type.caption, { color: confirmed ? colors.success : colors.muted, fontWeight: "600" }]}>{BOOKING_STATUS_LABELS[b.status]}</Text>
            <Text style={type.heading}>{s.title}</Text>
            {!table && <Text style={type.caption}>{[s.rating, s.language, b.vertical === "event" ? null : s.format].filter(Boolean).join(" · ")}</Text>}
            <Text style={[type.body, { marginTop: spacing.sm, fontWeight: "600" }]}>{formatShowDate(s.starts_at)}, {formatShowTime(s.starts_at)}</Text>
            <Text style={type.caption}>{[s.venue_name, s.hall_name].filter(Boolean).join(", ")}</Text>
            {table && rv ? (
              <>
                <Text style={[type.body, { fontWeight: "600" }]}>
                  {tableLabel(rv.party_size)}
                  {confirmed && rv.status !== "booked" ? ` · ${RESERVATION_STATUS_LABELS[rv.status]}` : ""}
                </Text>
                {!!rv.special_request && <Text style={type.caption}>Your request: {rv.special_request}</Text>}
              </>
            ) : (
              <Text style={type.body}>{b.seats.map((x) => x.label).join(", ")}</Text>
            )}
          </View>
        </View>
        {confirmed && (
          <View style={styles.code}>
            <Text style={[type.caption, { letterSpacing: 1.5, fontSize: 11, textAlign: "center" }]}>
              {table ? "SHOW THIS QR AT THE RESTAURANT" : b.tickets.length > 1 ? "ONE QR PER PERSON: SHOW THEM AT THE ENTRANCE" : "SHOW THIS QR AT THE ENTRANCE"}
            </Text>
            {b.tickets.map((t) => (
              <View key={t.ticket_id} style={{ marginTop: spacing.md, alignItems: "center" }}>
                {t.qr_token && (
                  <View style={{ padding: spacing.sm, backgroundColor: "#fff", borderRadius: radius.btn }}>
                    <TicketQR token={t.qr_token} size={200} />
                  </View>
                )}
                <Text style={[type.body, { fontWeight: "600", marginTop: spacing.xs }]}>{t.kind === "seat" ? `Seat ${t.seat_label}` : t.seat_label}</Text>
                {t.status === "used" && t.checked_in_at && (
                  <Text style={{ color: colors.success }}>Scanned at {formatShowTime(t.checked_in_at)}</Text>
                )}
              </View>
            ))}
            <Text style={[type.caption, { marginTop: spacing.md }]}>Can't scan? Give the booking code</Text>
            <Text selectable style={styles.codeText}>{b.code}</Text>
          </View>
        )}
        {b.status === "pending_payment" && <Text style={[type.caption, { marginTop: spacing.md }]}>Confirming your payment…</Text>}
      </View>

      {rv?.no_show_at && (
        <Text style={[type.caption, { color: colors.warning }]}>The restaurant marked this reservation as a no-show. Three no-shows in 90 days pauses free reservations.</Text>
      )}

      {table && rv?.mode === "free" ? (
        <View style={styles.card}>
          <Text style={type.heading}>Free reservation</Text>
          <Text style={[type.caption, { marginTop: spacing.sm }]}>
            Nothing to pay now: you pay the restaurant for your meal as usual.
            {confirmed && b.cancellation.cancellable && b.cancellation.deadline ? ` Cancel free until ${formatShowTime(b.cancellation.deadline)}.` : ""}
          </Text>
        </View>
      ) : (
      <View style={styles.card}>
        <Text style={type.heading}>Payment</Text>
        <Row k={table ? `Deposit for ${b.seat_count} (GST included)` : `Tickets (${b.seat_count}, GST included)`} v={formatPaise(b.ticket_amount_paise)} />
        {b.ticket_gst.map((g) => (
          <Row key={g.rate_bps} sub k={`of which GST ${gstRateLabel(g.rate_bps)} on ${formatPaise(g.taxable_paise)}`} v={formatPaise(g.gst_paise)} />
        ))}
        <Row k="Convenience fee + GST" v={formatPaise(b.fee_paise + b.fee_gst_paise)} />
        <Row k="Total paid" v={formatPaise(b.total_paise)} bold />
        {b.refunds.map((r) => (
          <Row key={r.id} k={REFUND[r.status] ?? r.status} v={formatPaise(r.amount_paise)} />
        ))}
        {table && confirmed && (
          <Text style={[type.caption, { marginTop: spacing.md }]}>
            The restaurant deducts your {formatPaise(b.ticket_amount_paise)} deposit from the bill. Show the booking code when you pay.
          </Text>
        )}
      </View>
      )}

      {confirmed && b.ticket_status === "valid" && <Button title="Add to calendar" variant="ghost" onPress={() => addToCalendar(b)} />}
      {error && <ErrorText>{error}</ErrorText>}
      {confirmed && b.cancellation.cancellable && <Button title={table ? "Cancel reservation" : "Cancel booking"} variant="ghost" onPress={confirmCancel} loading={busy} />}
      {confirmed && !b.cancellation.cancellable && b.cancellation.reason ? (
        <Text style={[type.caption, { textAlign: "center" }]}>{b.cancellation.reason}</Text>
      ) : null}
    </ScrollView>
  );
}

function Row({ k, v, bold, sub }: { k: string; v: string; bold?: boolean; sub?: boolean }) {
  const text = [sub ? type.caption : type.body, bold && { fontWeight: "700" as const }];
  return (
    <View style={{ flexDirection: "row", justifyContent: "space-between", gap: spacing.md, marginTop: spacing.sm, paddingLeft: sub ? spacing.md : 0 }}>
      <Text style={[text, { flexShrink: 1 }]}>{k}</Text>
      <Text style={text}>{v}</Text>
    </View>
  );
}

const styles = StyleSheet.create({
  card: { backgroundColor: colors.surface, borderRadius: radius.card, padding: spacing.lg, borderWidth: 1, borderColor: colors.line },
  code: { marginTop: spacing.lg, paddingTop: spacing.lg, borderTopWidth: 1, borderStyle: "dashed", borderTopColor: colors.line, alignItems: "center" },
  codeText: { fontSize: 28, fontWeight: "700", letterSpacing: 4, fontFamily: "monospace", color: colors.ink, marginTop: spacing.xs },
});
