import { StyleSheet, Text, View } from "react-native";
import {
  BOOKING_STATUS_LABELS,
  busPolicyLines,
  formatPaise,
  formatShowDate,
  formatShowTime,
  gstRateLabel,
  ID_TYPE_LABELS,
  tripDuration,
  type Booking,
  type BusBooking,
  type BusPoint,
} from "@bookmyseat/types";
import { colors, radius, spacing, type } from "@/theme/theme";

const REFUND: Record<string, string> = {
  pending: "Refund queued",
  processing: "Refund in progress (5-7 working days)",
  processed: "Refunded",
  failed: "Refund failed: support has been notified",
};

const idLabel = (t: string | null) => (t ? (ID_TYPE_LABELS as Record<string, string>)[t] ?? t : "");

/** Bus ticket: status, PNR, itinerary, travellers (ID numbers masked), payment and the operator's policy. */
export function BusTicket({ booking: b, bus }: { booking: Booking; bus: BusBooking }) {
  const ticketed = b.status === "confirmed" && bus.status === "confirmed";
  return (
    <>
      <View style={styles.card}>
        <Text style={[type.caption, { color: ticketed ? colors.success : b.status === "processing" ? colors.warning : colors.muted, fontWeight: "600" }]}>
          {BOOKING_STATUS_LABELS[b.status]} · {b.code}
        </Text>
        <Text style={type.heading}>
          {bus.origin} → {bus.destination}
        </Text>
        <Text style={type.caption}>
          {bus.operator} · {bus.bus_type} · {tripDuration(bus.departs_at, bus.arrives_at)}
        </Text>
        {!!bus.status_note && <Text style={[type.body, styles.note]}>{bus.status_note}</Text>}
        <Point title="Boarding" p={bus.boarding_point} />
        <Point title="Dropping" p={bus.dropping_point} />
        {(bus.pnr || bus.ticket_ref) && (
          <View style={styles.pnr}>
            {bus.pnr && (
              <>
                <Text style={[type.caption, { fontSize: 11, letterSpacing: 1.2 }]}>{b.status === "cancelled" ? "OPERATOR PNR (NOT VALID FOR TRAVEL)" : "OPERATOR PNR: SHOW THIS WHEN YOU BOARD"}</Text>
                <Text selectable style={styles.pnrText}>{bus.pnr}</Text>
              </>
            )}
            {bus.ticket_ref && <Text selectable style={type.caption}>Ticket number {bus.ticket_ref}</Text>}
          </View>
        )}
      </View>

      <View style={styles.card}>
        <Text style={type.heading}>Travellers</Text>
        {bus.pii_purged ? (
          <Text style={[type.caption, { marginTop: spacing.sm }]}>Traveller details were removed 90 days after the journey.</Text>
        ) : (
          bus.passengers.map((p) => (
            <View key={p.seat_label} style={{ flexDirection: "row", justifyContent: "space-between", marginTop: spacing.sm, gap: spacing.md }}>
              <View style={{ flexShrink: 1 }}>
                <Text style={[type.body, { fontWeight: "600" }]}>{p.name}</Text>
                <Text style={type.caption}>
                  {p.gender === "F" ? "Female" : "Male"}, {p.age}
                  {p.id_masked ? ` · ${idLabel(p.id_type)} ${p.id_masked}` : ""}
                </Text>
              </View>
              <Text style={type.body}>Seat {p.seat_label}</Text>
            </View>
          ))
        )}
        {!!bus.contact_phone_masked && <Text style={[type.caption, { marginTop: spacing.sm }]}>Ticket SMS to {bus.contact_phone_masked}</Text>}
      </View>

      <View style={styles.card}>
        <Text style={type.heading}>Payment</Text>
        <Row k={`Bus fare (${b.seat_count} ${b.seat_count === 1 ? "seat" : "seats"}, includes GST)`} v={formatPaise(bus.fare_paise)} />
        {bus.fare_gst && <Row sub k={`of which GST ${gstRateLabel(bus.fare_gst.rate_bps)}`} v={formatPaise(bus.fare_gst.gst_paise)} />}
        <Row k={`Convenience fee + GST (${gstRateLabel(bus.fee.fee_gst_rate_bps)})`} v={formatPaise(bus.fee.fee_paise + bus.fee.fee_gst_paise)} />
        <Row k="Total paid" v={formatPaise(b.total_paise)} bold />
        {bus.cancellation_charge_paise !== null && <Row k="Operator's cancellation charge" v={formatPaise(bus.cancellation_charge_paise)} />}
        {b.refunds.map((r) => (
          <Row key={r.id} k={REFUND[r.status] ?? r.status} v={formatPaise(r.amount_paise)} />
        ))}
        <Text style={[type.caption, { marginTop: spacing.md }]}>{bus.fee.note}</Text>
        <Text style={[type.body, { fontWeight: "600", marginTop: spacing.md }]}>Cancellation policy (operator&apos;s)</Text>
        {busPolicyLines(bus.cancellation_policy).map((l) => (
          <Text key={l} style={[type.caption, { marginTop: 2 }]}>• {l}</Text>
        ))}
      </View>
    </>
  );
}

function Point({ title, p }: { title: string; p: BusPoint }) {
  return (
    <View style={{ marginTop: spacing.md }}>
      <Text style={type.caption}>{title}</Text>
      <Text style={[type.body, { fontWeight: "600" }]}>
        {formatShowDate(p.time)}, {formatShowTime(p.time)} · {p.name}
      </Text>
      <Text style={type.caption}>{[p.landmark, p.address].filter(Boolean).join(", ")}</Text>
    </View>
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
  note: { marginTop: spacing.md, padding: spacing.md, backgroundColor: colors.bg, borderRadius: radius.btn },
  pnr: { marginTop: spacing.lg, paddingTop: spacing.lg, borderTopWidth: 1, borderStyle: "dashed", borderTopColor: colors.line, alignItems: "center" },
  pnrText: { fontSize: 26, fontWeight: "700", letterSpacing: 3, fontFamily: "monospace", color: colors.ink, marginTop: spacing.xs },
});
