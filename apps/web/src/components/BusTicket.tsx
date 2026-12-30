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

const REFUND_STATUS: Record<string, string> = {
  pending: "Refund queued",
  processing: "Refund in progress (5-7 working days)",
  processed: "Refunded",
  failed: "Refund failed: our team has been notified",
};

const idLabel = (t: string | null) => (t ? (ID_TYPE_LABELS as Record<string, string>)[t] ?? t : null);

/** The bus ticket: status, PNR, itinerary, travellers (ID numbers masked). */
export function BusTicket({ booking: b, bus }: { booking: Booking; bus: BusBooking }) {
  const ticketed = b.status === "confirmed" && bus.status === "confirmed";
  return (
    <div className="overflow-hidden rounded-card border border-line bg-surface shadow-card">
      <div className="p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span
            className={`rounded-full px-2 py-0.5 text-xs font-medium ${
              ticketed ? "bg-success/10 text-success" : b.status === "processing" ? "bg-warning/10 text-warning" : "bg-bg text-muted"
            }`}
          >
            {BOOKING_STATUS_LABELS[b.status]}
          </span>
          <span className="text-xs text-muted">Booking {b.code}</span>
        </div>
        <h1 className="mt-2 text-xl font-semibold">
          {bus.origin} → {bus.destination}
        </h1>
        <p className="text-sm text-muted">
          {bus.operator} · {bus.bus_type} · {tripDuration(bus.departs_at, bus.arrives_at)}
        </p>
        {bus.status_note && <p className="mt-3 rounded-btn bg-bg p-3 text-sm">{bus.status_note}</p>}

        <div className="mt-4 grid gap-4 sm:grid-cols-2">
          <Point title="Boarding" p={bus.boarding_point} />
          <Point title="Dropping" p={bus.dropping_point} />
        </div>
      </div>

      {(bus.pnr || bus.ticket_ref) && (
        <div className="grid gap-2 border-t border-dashed border-line bg-bg px-5 py-4 text-center sm:grid-cols-2">
          {bus.pnr && (
            <div>
              <p className="text-xs uppercase tracking-widest text-muted">{b.status === "cancelled" ? "Operator PNR (not valid for travel)" : "Operator PNR: show this when you board"}</p>
              <p className="font-mono text-2xl font-bold tracking-[0.15em]">{bus.pnr}</p>
            </div>
          )}
          {bus.ticket_ref && (
            <div>
              <p className="text-xs uppercase tracking-widest text-muted">Ticket number</p>
              <p className="font-mono text-lg font-semibold">{bus.ticket_ref}</p>
            </div>
          )}
        </div>
      )}

      <div className="border-t border-line p-5 text-sm">
        <h2 className="font-medium">Travellers</h2>
        {bus.pii_purged ? (
          <p className="mt-2 text-muted">Traveller details were removed 90 days after the journey, as our privacy policy says.</p>
        ) : (
          <ul className="mt-2 divide-y divide-line">
            {bus.passengers.map((p) => (
              <li key={p.seat_label} className="flex flex-wrap justify-between gap-2 py-2">
                <span>
                  <span className="font-medium">{p.name}</span>
                  <span className="text-muted"> · {p.gender === "F" ? "Female" : "Male"}, {p.age}</span>
                  {p.primary && <span className="ml-2 text-xs text-muted">Primary</span>}
                  {p.id_masked && (
                    <span className="block text-xs text-muted">
                      {idLabel(p.id_type)} {p.id_masked}
                    </span>
                  )}
                </span>
                <span className="text-right">
                  Seat {p.seat_label}
                  <span className="block text-xs text-muted">{formatPaise(p.fare_paise)}</span>
                </span>
              </li>
            ))}
          </ul>
        )}
        {bus.contact_phone_masked && <p className="mt-2 text-xs text-muted">Ticket SMS to {bus.contact_phone_masked}</p>}
      </div>
    </div>
  );
}

function Point({ title, p }: { title: string; p: BusPoint }) {
  return (
    <div className="text-sm">
      <p className="text-xs uppercase tracking-wide text-muted">{title}</p>
      <p className="font-medium">
        {formatShowDate(p.time)}, {formatShowTime(p.time)}
      </p>
      <p>{p.name}</p>
      <p className="text-xs text-muted">{[p.landmark, p.address].filter(Boolean).join(", ")}</p>
    </div>
  );
}

/** What was paid for a bus booking: fare, the visible fee + GST, refunds and the operator's policy. */
export function BusPayment({ booking: b, bus }: { booking: Booking; bus: BusBooking }) {
  const line = (k: string, v: string, opts: { bold?: boolean; sub?: boolean } = {}) => (
    <div className={`flex justify-between gap-4 ${opts.bold ? "border-t border-line pt-2 font-semibold" : ""} ${opts.sub ? "pl-4 text-xs" : ""}`}>
      <dt className={opts.bold ? "" : "text-muted"}>{k}</dt>
      <dd>{v}</dd>
    </div>
  );
  return (
    <section className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
      <h2 className="font-medium">Payment</h2>
      <dl className="mt-3 space-y-1.5">
        {line(`Bus fare (${b.seat_count} ${b.seat_count === 1 ? "seat" : "seats"}, includes GST)`, formatPaise(bus.fare_paise))}
        {bus.fare_gst &&
          line(
            `of which GST ${gstRateLabel(bus.fare_gst.rate_bps)}${bus.fare_gst.liable === "operator" ? " (charged by the operator)" : ""}`,
            formatPaise(bus.fare_gst.gst_paise),
            { sub: true },
          )}
        {line(bus.fee.fee_mode === "per_pax" ? "Convenience fee (per traveller)" : "Convenience fee", formatPaise(bus.fee.fee_paise))}
        {line(`GST on fee (${gstRateLabel(bus.fee.fee_gst_rate_bps)})`, formatPaise(bus.fee.fee_gst_paise))}
        {line("Total paid", formatPaise(b.total_paise), { bold: true })}
      </dl>
      {bus.cancellation_charge_paise !== null && (
        <p className="mt-3 text-xs text-muted">Operator&apos;s cancellation charge: {formatPaise(bus.cancellation_charge_paise)}</p>
      )}
      {b.refunds.length > 0 && (
        <ul className="mt-4 space-y-1 border-t border-line pt-3">
          {b.refunds.map((r) => (
            <li key={r.id} className="flex justify-between">
              <span>{REFUND_STATUS[r.status] ?? r.status}</span>
              <span className="font-medium">{formatPaise(r.amount_paise)}</span>
            </li>
          ))}
        </ul>
      )}
      <p className="mt-4 rounded-btn bg-bg p-3 text-xs">{bus.fee.note}</p>
      <h3 className="mt-4 font-medium">Cancellation policy (operator&apos;s)</h3>
      <ul className="mt-1 list-disc space-y-0.5 pl-5 text-xs text-muted">
        {busPolicyLines(bus.cancellation_policy).map((l) => (
          <li key={l}>{l}</li>
        ))}
      </ul>
    </section>
  );
}
