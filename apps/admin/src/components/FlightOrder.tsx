import Link from "next/link";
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
  PAX_TYPE_LABELS,
  scheduleChangeLines,
  TRAVEL_ORDER_STATUS_LABELS,
  type AdminFlightOrder,
} from "@bookmyseat/types";
import { RecheckOrder, ResolveOrder } from "@/components/TravelAdmin";
import { CallsTable } from "@/components/TravelCalls";

const when = (iso: string) => `${formatShowDate(iso)}, ${formatShowTime(iso)}`;
const card = "rounded-card border border-line bg-surface p-4 text-sm shadow-card";

/** A flight order as admins see it. Dates of birth are never shown. */
export function FlightOrder({ o }: { o: AdminFlightOrder }) {
  const t = flightTrip(o.segments);
  const waiting = o.status === "ticketing" || o.status === "needs_attention";
  return (
    <div className="space-y-5">
      <Link href="/dashboard/travel?vertical=flight" className="text-sm text-primary">← Flight orders</Link>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold">
            <span className="font-mono">{o.code}</span> · {t.first.from} → {t.last.to}
          </h1>
          <p className="text-sm text-muted">
            {o.carrier} · {t.numbers} · {CABIN_LABELS[o.cabin]} · {o.fare_name} · departs {when(t.departsAt)}
          </p>
        </div>
        <div className="text-right text-sm">
          <p className="font-medium">{TRAVEL_ORDER_STATUS_LABELS[o.status]}</p>
          <p className="text-xs text-muted">Booking: {BOOKING_STATUS_LABELS[o.booking_status]}</p>
        </div>
      </div>

      {o.attention_reason && <p className="rounded-card bg-danger/10 p-3 text-sm text-danger">{o.attention_reason}</p>}
      {o.last_error && <p className="rounded-card bg-bg p-3 font-mono text-xs">Last error: {o.last_error}</p>}
      {o.resolution_note && <p className="rounded-card bg-bg p-3 text-sm">Resolution note: {o.resolution_note}</p>}
      {o.no_show && <p className="rounded-card bg-warning/10 p-3 text-sm text-warning">The airline reported a no-show: airport fees and other statutory charges were refunded.</p>}
      {o.free_cancel && <p className="rounded-card bg-warning/10 p-3 text-sm text-warning">The schedule changed: the customer can cancel for a full refund.</p>}

      {waiting && (
        <div className="space-y-3">
          <RecheckOrder orderId={o.order_id} />
          <ResolveOrder orderId={o.order_id} />
        </div>
      )}

      <div className="grid gap-4 lg:grid-cols-2">
        <section className={card}>
          <h2 className="font-medium">Supplier</h2>
          <dl className="mt-2 space-y-1">
            <Row k="Supplier" v={o.supplier} />
            <Row k="Offer" v={o.offer_id} mono />
            <Row k="Fare held at the airline" v={o.instant ? "No: booked at ticketing" : `Until ${when(o.block_expires_at)}`} />
            <Row k={o.instant ? "Our reference" : "Hold reference"} v={o.block_key} mono />
            <Row k="Ticket reference" v={o.ticket_ref ?? "None"} mono />
            <Row k="PNR" v={o.pnr ?? "None"} mono />
            <Row k="Ticket attempts" v={String(o.confirm_attempts)} />
            <Row k="Status checks" v={String(o.status_checks)} />
            <Row k="Created" v={when(o.created_at)} />
          </dl>
        </section>
        <section className={card}>
          <h2 className="font-medium">Money</h2>
          <dl className="mt-2 space-y-1">
            <Row k="Air fare" v={formatPaise(o.fare_paise)} />
            {flightFareLines(o.fares).map((l) => <Row key={l.label} k={`· ${l.label}`} v={formatPaise(l.paise)} />)}
            <Row k={`Convenience fee (${o.fee.fee_mode.replace("_", " ")})`} v={formatPaise(o.fee.fee_paise)} />
            <Row k="GST on fee" v={formatPaise(o.fee.fee_gst_paise)} />
            <Row k="Customer paid" v={formatPaise(o.total_paise)} />
            <Row k="Supplier wallet debit" v={formatPaise(o.supplier_net_paise)} />
          </dl>
          {o.refund && (
            <dl className="mt-3 space-y-1 border-t border-line pt-2">
              {flightRefundLines(o.refund).map((l) => (
                <Row key={l.label} k={l.label} v={`${l.paise < 0 ? "− " : ""}${formatPaise(Math.abs(l.paise))}`} />
              ))}
              <Row k="Refund" v={formatPaise(o.refund.refund_paise)} />
            </dl>
          )}
          {o.refunds.length > 0 && (
            <ul className="mt-3 space-y-1 border-t border-line pt-2 text-xs">
              {o.refunds.map((r) => (
                <li key={r.id} className="flex justify-between">
                  <span>Refund {r.status} ({r.reason.replaceAll("_", " ")})</span>
                  <span>{formatPaise(r.amount_paise)}</span>
                </li>
              ))}
              {o.refund_by && <li className="text-muted">Must reach the customer by {formatDateOnly(o.refund_by)}</li>}
            </ul>
          )}
        </section>
      </div>

      <section className={card}>
        <h2 className="font-medium">Itinerary and travellers</h2>
        <ul className="mt-2 space-y-1">
          {o.segments.map((s) => (
            <li key={`${s.flight_no}-${s.departs_at}`}>
              {s.flight_no}: {s.from} {when(s.departs_at)} → {s.to} {when(s.arrives_at)}
            </li>
          ))}
        </ul>
        {o.schedule_changes.length > 0 && (
          <div className="mt-3">
            <h3 className="font-medium">Schedule changes</h3>
            <ul className="mt-1 space-y-1 text-xs">
              {o.schedule_changes.map((c, i) => (
                <li key={c.changed_at + i}>
                  <span className="text-muted">{when(c.changed_at)}{c.free_cancel ? " · full refund offered" : ""}</span>
                  {scheduleChangeLines(o, c).map((l) => <span key={l} className="block">{l}</span>)}
                </li>
              ))}
            </ul>
          </div>
        )}
        {o.pii_purged ? (
          <p className="mt-3 text-muted">Traveller details purged (90 days after arrival).</p>
        ) : (
          <ul className="mt-3 space-y-1">
            {o.passengers.map((p, i) => (
              <li key={i}>
                {PAX_TYPE_LABELS[p.type]}: {p.title} {p.first_name} {p.last_name}
                {p.ticket_number && <span className="font-mono text-xs text-muted"> · {p.ticket_number}</span>}
              </li>
            ))}
          </ul>
        )}
        {o.contact_phone_masked && <p className="mt-2 text-xs text-muted">Contact {o.contact_phone_masked}</p>}
        <ul className="mt-3 list-disc pl-5 text-xs text-muted">
          {flightRuleLines(o.rules).map((l) => <li key={l}>{l}</li>)}
        </ul>
      </section>

      <section className={card}>
        <h2 className="font-medium">Supplier calls</h2>
        <CallsTable calls={o.calls} />
      </section>
    </div>
  );
}

function Row({ k, v, mono }: { k: string; v: string; mono?: boolean }) {
  return (
    <div className="flex justify-between gap-4">
      <dt className="text-muted">{k}</dt>
      <dd className={`text-right ${mono ? "break-all font-mono text-xs" : ""}`}>{v}</dd>
    </div>
  );
}
