import { useEffect, useState } from "react";
import { StyleSheet, Text, View } from "react-native";
import {
  apiErrorMessage,
  BOOKING_STATUS_LABELS,
  CABIN_LABELS,
  flightFareLines,
  flightRefundLines,
  flightRuleLines,
  flightTrip,
  formatDateOnly,
  formatPaise,
  formatShowDate,
  formatShowTime,
  gstRateLabel,
  PAX_TYPE_LABELS,
  scheduleChangeLines,
  tripDuration,
  type Booking,
  type FlightBooking,
  type FlightFareChange,
  type FlightSegment,
} from "@bookmyseat/types";
import { usePayment } from "@/components/Checkout";
import { Button, ErrorText } from "@/components/ui";
import { api } from "@/lib/api";
import { razorpayAvailable } from "@/lib/razorpay";
import { colors, radius, spacing, type } from "@/theme/theme";

const REFUND: Record<string, string> = {
  pending: "Refund queued",
  processing: "Refund in progress",
  processed: "Refunded",
  failed: "Refund delayed: support has been notified",
};

const when = (iso: string) => `${formatShowDate(iso)}, ${formatShowTime(iso)}`;
const secondsLeft = (iso: string) => Math.max(0, Math.floor((Date.parse(iso) - Date.now()) / 1000));

/** Each flight of an itinerary with airports and terminals. */
export function FlightLegs({ segments }: { segments: FlightSegment[] }) {
  return (
    <>
      {segments.map((s, i) => (
        <View key={`${s.flight_no}-${s.departs_at}`} style={{ marginTop: spacing.md }}>
          {i > 0 && (
            <Text style={[type.caption, styles.note, { marginTop: 0, marginBottom: spacing.md }]}>
              Change planes in {s.from_city}: {tripDuration(segments[i - 1]!.arrives_at, s.departs_at)}
            </Text>
          )}
          <Text style={type.caption}>{s.carrier} · {s.flight_no} · {tripDuration(s.departs_at, s.arrives_at)}</Text>
          <Text style={[type.body, { fontWeight: "600" }]}>{when(s.departs_at)} · {s.from_city} ({s.from})</Text>
          <Text style={type.caption}>{s.from_airport}{s.from_terminal ? `, Terminal ${s.from_terminal}` : ""}</Text>
          <Text style={[type.body, { fontWeight: "600", marginTop: spacing.xs }]}>{when(s.arrives_at)} · {s.to_city} ({s.to})</Text>
          <Text style={type.caption}>{s.to_airport}{s.to_terminal ? `, Terminal ${s.to_terminal}` : ""}</Text>
        </View>
      ))}
    </>
  );
}

/** The fare rose after payment: pay the difference, or decline and get everything back. */
export function FareChangeCard({ bookingId, change: c, onSettled }: { bookingId: string; change: FlightFareChange; onSettled: () => void }) {
  const { busy, setBusy, error, setError, fake, pay } = usePayment(bookingId, c.checkout, onSettled);
  const [left, setLeft] = useState(() => secondsLeft(c.expires_at));
  useEffect(() => {
    const t = setInterval(() => setLeft(secondsLeft(c.expires_at)), 1000);
    return () => clearInterval(t);
  }, [c.expires_at]);

  async function decline() {
    setBusy(true);
    setError(null);
    const { data, error: err } = await api
      .POST("/api/v1/bookings/{bookingId}/fare-change/decline", { params: { path: { bookingId } } })
      .catch(() => ({ data: undefined, error: undefined }));
    setBusy(false);
    if (!data) setError(apiErrorMessage(err, "Network error. Try again."));
    onSettled();
  }

  const native = razorpayAvailable();
  return (
    <View style={[styles.card, { borderColor: colors.warning }]}>
      <Text style={type.heading}>The airline raised this fare</Text>
      <Text style={[type.caption, { color: left < 60 ? colors.danger : colors.muted }]}>
        {left > 0 ? `${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")} left to decide` : "Time's up: we're refunding everything you paid."}
      </Text>
      <Text style={[type.body, { marginTop: spacing.sm }]}>It went up between your payment and the ticket being issued. Nothing is booked yet: you decide.</Text>
      <PayRow k="Fare you paid" v={formatPaise(c.old_fare_paise)} />
      <PayRow k="Fare now" v={formatPaise(c.new_fare_paise)} />
      <PayRow k="To pay now" v={formatPaise(c.extra_paise)} bold />
      <Text style={[type.caption, { marginTop: spacing.sm }]}>
        No extra convenience fee. If you decline or time runs out, everything you paid is refunded, convenience fee included.
      </Text>
      {error && <ErrorText>{error}</ErrorText>}
      {left > 0 && (
        <View style={{ marginTop: spacing.md, gap: spacing.sm }}>
          <Button title={`Pay ${formatPaise(c.extra_paise)} more${fake ? " (test)" : ""}`} onPress={pay} loading={busy} disabled={!fake && !native} />
          <Button title="Decline and refund me" variant="ghost" onPress={decline} disabled={busy} />
        </View>
      )}
    </View>
  );
}

/** Flight ticket: status, PNR, schedule changes, itinerary, travellers, payment and the airline's rules. */
export function FlightTicket({ booking: b, flight: f }: { booking: Booking; flight: FlightBooking }) {
  const ticketed = b.status === "confirmed" && f.status === "confirmed";
  const t = flightTrip(f.segments);
  return (
    <>
      <View style={styles.card}>
        <Text style={[type.caption, { color: ticketed ? colors.success : b.status === "processing" ? colors.warning : colors.muted, fontWeight: "600" }]}>
          {f.status === "fare_changed" ? "Waiting for you" : BOOKING_STATUS_LABELS[b.status]} · {b.code}
        </Text>
        <Text style={type.heading}>{t.first.from_city} → {t.last.to_city}</Text>
        <Text style={type.caption}>{f.carrier} · {CABIN_LABELS[f.cabin]} · {f.fare_name} · {t.stopsLabel}</Text>
        {!!f.status_note && <Text style={[type.body, styles.note]}>{f.status_note}</Text>}
        {f.no_show && (
          <Text style={[type.caption, styles.warn]}>
            The airline says you didn&apos;t take this flight. Airport fees and other statutory charges are being refunded; the fare isn&apos;t.
          </Text>
        )}
        {f.schedule_changes.length > 0 && (
          <View style={styles.warn}>
            <Text style={{ color: colors.warning, fontWeight: "600" }}>The airline changed this flight&apos;s times</Text>
            {f.schedule_changes.flatMap((c, i) => scheduleChangeLines(f, c).map((l) => <Text key={`${i}-${l}`} style={{ color: colors.warning, marginTop: 2 }}>{l}</Text>))}
            {f.free_cancel && (
              <Text style={{ color: colors.warning, marginTop: spacing.xs, fontWeight: "600" }}>
                If the new times don&apos;t suit you, cancel below and get everything back, convenience fee included.
              </Text>
            )}
          </View>
        )}
        <FlightLegs segments={f.segments} />
        <Text style={[type.caption, { marginTop: spacing.md }]}>
          Baggage per traveller: {f.baggage.checkin_kg} kg check-in, {f.baggage.cabin_kg} kg cabin
        </Text>
        {f.pnr && (
          <View style={styles.pnr}>
            <Text style={[type.caption, { fontSize: 11, letterSpacing: 1.2 }]}>{ticketed ? "AIRLINE PNR: USE THIS TO CHECK IN" : "AIRLINE PNR (NOT VALID FOR TRAVEL)"}</Text>
            <Text selectable style={styles.pnrText}>{f.pnr}</Text>
          </View>
        )}
      </View>

      <View style={styles.card}>
        <Text style={type.heading}>Travellers</Text>
        {f.pii_purged ? (
          <Text style={[type.caption, { marginTop: spacing.sm }]}>Traveller details were removed 90 days after the journey.</Text>
        ) : (
          f.passengers.map((p, i) => (
            <View key={i} style={{ marginTop: spacing.sm }}>
              <Text style={[type.body, { fontWeight: "600" }]}>{p.title} {p.first_name} {p.last_name}</Text>
              <Text style={type.caption}>{PAX_TYPE_LABELS[p.type]}{p.ticket_number ? ` · Ticket ${p.ticket_number}` : ""}</Text>
            </View>
          ))
        )}
        {!!f.contact_phone_masked && <Text style={[type.caption, { marginTop: spacing.sm }]}>Ticket SMS to {f.contact_phone_masked}</Text>}
      </View>

      <View style={styles.card}>
        <Text style={type.heading}>Payment</Text>
        <PayRow k={`Air fare (${f.fares.length} ${f.fares.length === 1 ? "traveller" : "travellers"})`} v={formatPaise(f.fare_paise)} />
        {flightFareLines(f.fares).map((l) => <PayRow key={l.label} sub k={l.label} v={formatPaise(l.paise)} />)}
        <PayRow k="Convenience fee" v={formatPaise(f.fee.fee_paise)} />
        <PayRow k={`GST on fee (${gstRateLabel(f.fee.fee_gst_rate_bps)})`} v={formatPaise(f.fee.fee_gst_paise)} />
        <PayRow k={b.status === "pending_payment" || b.status === "expired" || b.status === "released" ? "Total" : "Total paid"} v={formatPaise(b.total_paise)} bold />
        {f.refund && (
          <View style={styles.note}>
            <Text style={[type.body, { fontWeight: "600" }]}>Your refund</Text>
            {flightRefundLines(f.refund).map((l) => (
              <PayRow key={l.label} k={l.label} v={`${l.paise < 0 ? "− " : ""}${formatPaise(Math.abs(l.paise))}`} />
            ))}
            <PayRow k="Refund" v={formatPaise(f.refund.refund_paise)} bold />
          </View>
        )}
        {b.refunds.map((r) => <PayRow key={r.id} k={REFUND[r.status] ?? r.status} v={formatPaise(r.amount_paise)} />)}
        {f.refund_by && <Text style={[type.caption, { marginTop: spacing.xs }]}>It reaches your original payment method by {formatDateOnly(f.refund_by)} at the latest.</Text>}
        <Text style={[type.caption, { marginTop: spacing.md }]}>{f.fee.note}</Text>
        <Text style={[type.body, { fontWeight: "600", marginTop: spacing.md }]}>Cancellation rules (airline&apos;s)</Text>
        {flightRuleLines(f.rules).map((l) => <Text key={l} style={[type.caption, { marginTop: 2 }]}>• {l}</Text>)}
      </View>
    </>
  );
}

export function PayRow({ k, v, bold, sub }: { k: string; v: string; bold?: boolean; sub?: boolean }) {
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
  note: { marginTop: spacing.md, padding: spacing.md, backgroundColor: colors.bg, borderRadius: radius.btn },
  warn: { marginTop: spacing.md, padding: spacing.md, backgroundColor: "#fff7ed", borderRadius: radius.btn },
  pnr: { marginTop: spacing.lg, paddingTop: spacing.lg, borderTopWidth: 1, borderStyle: "dashed", borderTopColor: colors.line, alignItems: "center" },
  pnrText: { fontSize: 26, fontWeight: "700", letterSpacing: 3, fontFamily: "monospace", color: colors.ink, marginTop: spacing.xs },
});
