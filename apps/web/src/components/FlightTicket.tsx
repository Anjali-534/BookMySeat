import {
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
  type FlightRefund,
  type FlightSegment,
} from "@bookmyseat/types";

const REFUND_STATUS: Record<string, string> = {
  pending: "Refund queued",
  processing: "Refund in progress",
  processed: "Refunded",
  failed: "Refund delayed: our team has been notified",
};

const when = (iso: string) => `${formatShowDate(iso)}, ${formatShowTime(iso)}`;

/** Each flight of an itinerary with airports and terminals, and the layover between them. */
export function FlightLegs({ segments }: { segments: FlightSegment[] }) {
  const end = (title: string, at: string, code: string, city: string, airport: string, terminal: string) => (
    <div>
      <p className="text-xs uppercase tracking-wide text-muted">{title}</p>
      <p className="font-medium">{when(at)}</p>
      <p>{city} ({code})</p>
      <p className="text-xs text-muted">{airport}{terminal && `, Terminal ${terminal}`}</p>
    </div>
  );
  return (
    <ol className="space-y-4 text-sm">
      {segments.map((s, i) => (
        <li key={`${s.flight_no}-${s.departs_at}`}>
          {i > 0 && (
            <p className="mb-4 rounded-btn bg-bg px-3 py-2 text-xs text-muted">
              Change planes in {s.from_city}: {tripDuration(segments[i - 1]!.arrives_at, s.departs_at)}
            </p>
          )}
          <p className="text-xs text-muted">
            {s.carrier} · <span className="font-medium text-ink">{s.flight_no}</span> · {tripDuration(s.departs_at, s.arrives_at)}{s.aircraft && ` · ${s.aircraft}`}
          </p>
          <div className="mt-2 grid gap-3 sm:grid-cols-2">
            {end("Departs", s.departs_at, s.from, s.from_city, s.from_airport, s.from_terminal)}
            {end("Arrives", s.arrives_at, s.to, s.to_city, s.to_airport, s.to_terminal)}
          </div>
        </li>
      ))}
    </ol>
  );
}

export function PayLine({ k, v, bold, sub }: { k: string; v: string; bold?: boolean; sub?: boolean }) {
  return (
    <div className={`flex justify-between gap-4 ${bold ? "border-t border-line pt-2 font-semibold" : ""} ${sub ? "pl-4 text-xs" : ""}`}>
      <dt className={bold ? "" : "text-muted"}>{k}</dt>
      <dd>{v}</dd>
    </div>
  );
}

/** How a cancellation refund adds up. */
export function FlightRefundLines({ refund: r }: { refund: FlightRefund }) {
  return (
    <dl className="space-y-1.5 rounded-btn bg-bg p-3">
      {flightRefundLines(r).map((l) => (
        <PayLine key={l.label} k={l.label} v={l.paise < 0 ? `− ${formatPaise(-l.paise)}` : formatPaise(l.paise)} />
      ))}
      <PayLine k="Refund" v={formatPaise(r.refund_paise)} bold />
      {r.gst_not_refunded_paise > 0 && (
        <p className="text-xs text-muted">GST of {formatPaise(r.gst_not_refunded_paise)} on the airline&apos;s charge isn&apos;t refunded.</p>
      )}
    </dl>
  );
}

/** The flight ticket: status, PNR, schedule changes, itinerary, travellers. */
export function FlightTicket({ booking: b, flight: f }: { booking: Booking; flight: FlightBooking }) {
  const ticketed = b.status === "confirmed" && f.status === "confirmed";
  const t = flightTrip(f.segments);
  return (
    <div className="overflow-hidden rounded-card border border-line bg-surface shadow-card">
      <div className="p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span
            className={`rounded-full px-2 py-0.5 text-xs font-medium ${
              ticketed ? "bg-success/10 text-success" : b.status === "processing" ? "bg-warning/10 text-warning" : "bg-bg text-muted"
            }`}
          >
            {f.status === "fare_changed" ? "Waiting for you" : BOOKING_STATUS_LABELS[b.status]}
          </span>
          <span className="text-xs text-muted">Booking {b.code}</span>
        </div>
        <h1 className="mt-2 text-xl font-semibold">
          {t.first.from_city} → {t.last.to_city}
        </h1>
        <p className="text-sm text-muted">
          {f.carrier} · {CABIN_LABELS[f.cabin]} · {f.fare_name} · {t.stopsLabel} · {tripDuration(t.departsAt, t.arrivesAt)}
        </p>
        {f.status_note && <p className="mt-3 rounded-btn bg-bg p-3 text-sm">{f.status_note}</p>}
        {f.no_show && (
          <p className="mt-3 rounded-btn bg-warning/10 p-3 text-sm text-warning">
            The airline says you didn&apos;t take this flight. Airport fees and other statutory charges are being refunded; the fare isn&apos;t.
          </p>
        )}

        {f.schedule_changes.length > 0 && (
          <div className="mt-3 rounded-btn bg-warning/10 p-3 text-sm text-warning">
            <p className="font-medium">The airline changed this flight&apos;s times</p>
            <ul className="mt-1 space-y-1">
              {f.schedule_changes.map((c, i) => (
                <li key={c.changed_at + i}>
                  {scheduleChangeLines(f, c).map((l) => <span key={l} className="block">{l}</span>)}
                  <span className="text-xs">Told to us {when(c.changed_at)}</span>
                </li>
              ))}
            </ul>
            {f.free_cancel && <p className="mt-2 font-medium">If the new times don&apos;t suit you, cancel below and get everything back, convenience fee included.</p>}
          </div>
        )}

        <div className="mt-4">
          <FlightLegs segments={f.segments} />
        </div>
        <p className="mt-4 text-xs text-muted">
          Baggage per traveller: {f.baggage.checkin_kg} kg check-in, {f.baggage.cabin_kg} kg cabin
        </p>
      </div>

      {f.pnr && (
        <div className="border-t border-dashed border-line bg-bg px-5 py-4 text-center">
          <p className="text-xs uppercase tracking-widest text-muted">{ticketed ? "Airline PNR: use this to check in" : "Airline PNR (not valid for travel)"}</p>
          <p className="font-mono text-2xl font-bold tracking-[0.15em]">{f.pnr}</p>
        </div>
      )}

      <div className="border-t border-line p-5 text-sm">
        <h2 className="font-medium">Travellers</h2>
        {f.pii_purged ? (
          <p className="mt-2 text-muted">Traveller details were removed 90 days after the journey, as our privacy policy says.</p>
        ) : (
          <ul className="mt-2 divide-y divide-line">
            {f.passengers.map((p, i) => (
              <li key={i} className="flex flex-wrap justify-between gap-2 py-2">
                <span>
                  <span className="font-medium">{p.title} {p.first_name} {p.last_name}</span>
                  <span className="text-muted"> · {PAX_TYPE_LABELS[p.type]}</span>
                  {p.ticket_number && <span className="block font-mono text-xs text-muted">Ticket {p.ticket_number}</span>}
                </span>
                <span className="text-xs text-muted">{formatPaise(p.fare_paise)}</span>
              </li>
            ))}
          </ul>
        )}
        {f.contact_phone_masked && <p className="mt-2 text-xs text-muted">Ticket SMS to {f.contact_phone_masked}</p>}
      </div>
    </div>
  );
}

/** What was paid for a flight: the airline's fare breakdown, the visible fee + GST, refunds and the fare rules. */
export function FlightPayment({ booking: b, flight: f }: { booking: Booking; flight: FlightBooking }) {
  const paid = b.status !== "pending_payment" && b.status !== "expired" && b.status !== "released";
  return (
    <section className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
      <h2 className="font-medium">Payment</h2>
      <dl className="mt-3 space-y-1.5">
        <PayLine k={`Air fare (${f.fares.length} ${f.fares.length === 1 ? "traveller" : "travellers"})`} v={formatPaise(f.fare_paise)} />
        {flightFareLines(f.fares).map((l) => <PayLine key={l.label} sub k={l.label} v={formatPaise(l.paise)} />)}
        <PayLine k={f.fee.fee_mode === "per_pax" ? "Convenience fee (per traveller)" : "Convenience fee"} v={formatPaise(f.fee.fee_paise)} />
        <PayLine k={`GST on fee (${gstRateLabel(f.fee.fee_gst_rate_bps)})`} v={formatPaise(f.fee.fee_gst_paise)} />
        <PayLine k={paid ? "Total paid" : "Total"} v={formatPaise(b.total_paise)} bold />
      </dl>
      {f.refund && (
        <div className="mt-4">
          <h3 className="mb-2 font-medium">Your refund</h3>
          <FlightRefundLines refund={f.refund} />
        </div>
      )}
      {b.refunds.length > 0 && (
        <ul className="mt-4 space-y-1 border-t border-line pt-3">
          {b.refunds.map((r) => (
            <li key={r.id} className="flex justify-between">
              <span>{REFUND_STATUS[r.status] ?? r.status}</span>
              <span className="font-medium">{formatPaise(r.amount_paise)}</span>
            </li>
          ))}
          {f.refund_by && <li className="text-xs text-muted">It reaches your original payment method by {formatDateOnly(f.refund_by)} at the latest.</li>}
        </ul>
      )}
      <p className="mt-4 rounded-btn bg-bg p-3 text-xs">{f.fee.note}</p>
      <h3 className="mt-4 font-medium">Cancellation rules (airline&apos;s)</h3>
      <ul className="mt-1 list-disc space-y-0.5 pl-5 text-xs text-muted">
        {flightRuleLines(f.rules).map((l) => <li key={l}>{l}</li>)}
      </ul>
    </section>
  );
}
