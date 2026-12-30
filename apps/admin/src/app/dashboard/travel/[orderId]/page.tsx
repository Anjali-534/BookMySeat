import Link from "next/link";
import { notFound } from "next/navigation";
import {
  BOOKING_STATUS_LABELS,
  busPolicyLines,
  formatPaise,
  formatShowDate,
  formatShowTime,
  gstRateLabel,
  TRAVEL_ORDER_STATUS_LABELS,
} from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { RecheckOrder, ResolveOrder } from "@/components/TravelAdmin";
import { FlightOrder } from "@/components/FlightOrder";
import { CallsTable } from "@/components/TravelCalls";
import { authConfig } from "@/lib/auth-config";
import { TravelOff } from "../off";

export const metadata = { title: "Travel order" };

type Props = { params: Promise<{ orderId: string }> };

const when = (iso: string) => `${formatShowDate(iso)}, ${formatShowTime(iso)}`;

export default async function TravelOrderPage({ params }: Props) {
  const { orderId } = await params;
  const api = await serverApi(authConfig);
  const { data, response, error } = await api.GET("/api/v1/admin/travel/orders/{orderId}", { params: { path: { orderId } } });
  if (response.status === 404 && (error as { error?: { code?: string } } | undefined)?.error?.code === "feature_disabled") return <TravelOff />;
  if (!data) notFound();
  if (data.flight_order) return <FlightOrder o={data.flight_order} />;
  const o = data.order;
  if (!o) notFound();
  const waiting = o.status === "ticketing" || o.status === "needs_attention";

  return (
    <div className="space-y-5">
      <Link href="/dashboard/travel" className="text-sm text-primary">← Travel orders</Link>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold">
            <span className="font-mono">{o.code}</span> · {o.origin} → {o.destination}
          </h1>
          <p className="text-sm text-muted">
            {o.operator} ({o.operator_entity_type.replace("_", "-")}) · {o.bus_type} · departs {when(o.departs_at)}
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

      {waiting && (
        <div className="space-y-3">
          <RecheckOrder orderId={o.order_id} />
          <ResolveOrder orderId={o.order_id} />
        </div>
      )}

      <div className="grid gap-4 lg:grid-cols-2">
        <section className="rounded-card border border-line bg-surface p-4 text-sm shadow-card">
          <h2 className="font-medium">Supplier</h2>
          <dl className="mt-2 space-y-1">
            <Row k="Supplier" v={o.supplier} />
            <Row k="Trip" v={o.trip_id} mono />
            <Row k="Block key" v={o.block_key} mono />
            <Row k="Block expires" v={when(o.block_expires_at)} />
            <Row k="Ticket number" v={o.ticket_ref ?? "None"} mono />
            <Row k="PNR" v={o.pnr ?? "None"} mono />
            <Row k="Confirm attempts" v={String(o.confirm_attempts)} />
            <Row k="Status checks" v={String(o.status_checks)} />
            <Row k="Created" v={when(o.created_at)} />
          </dl>
        </section>
        <section className="rounded-card border border-line bg-surface p-4 text-sm shadow-card">
          <h2 className="font-medium">Money</h2>
          <dl className="mt-2 space-y-1">
            <Row k="Fare (GST-inclusive)" v={formatPaise(o.fare_paise)} />
            <Row k={`Fare GST ${gstRateLabel(o.gst.rate_bps)} (liable: ${o.gst.liable})`} v={formatPaise(o.gst.gst_paise)} />
            <Row k={`Convenience fee (${o.fee.fee_mode.replace("_", " ")})`} v={formatPaise(o.fee.fee_paise)} />
            <Row k="GST on fee" v={formatPaise(o.fee.fee_gst_paise)} />
            <Row k="Customer paid" v={formatPaise(o.total_paise)} />
            <Row k="Supplier wallet debit" v={formatPaise(o.supplier_net_paise)} />
            {o.cancellation_charge_paise !== null && <Row k="Cancellation charge" v={formatPaise(o.cancellation_charge_paise)} />}
            {o.refund_paise !== null && <Row k="Refund" v={formatPaise(o.refund_paise)} />}
          </dl>
          <p className="mt-2 text-xs text-muted">TODO(CA): fare GST liability comes from BUS_GST_LIABILITY; customers see it only once that is set.</p>
          {o.refunds.length > 0 && (
            <ul className="mt-3 space-y-1 border-t border-line pt-2 text-xs">
              {o.refunds.map((r) => (
                <li key={r.id} className="flex justify-between">
                  <span>Refund {r.status}</span>
                  <span>{formatPaise(r.amount_paise)}</span>
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>

      <section className="rounded-card border border-line bg-surface p-4 text-sm shadow-card">
        <h2 className="font-medium">Itinerary and travellers</h2>
        <p className="mt-2">Boarding: {when(o.boarding_point.time)}, {o.boarding_point.name}</p>
        <p>Dropping: {when(o.dropping_point.time)}, {o.dropping_point.name}</p>
        {o.pii_purged ? (
          <p className="mt-2 text-muted">Traveller details purged (90 days after arrival).</p>
        ) : (
          <ul className="mt-2 space-y-1">
            {o.passengers.map((p) => (
              <li key={p.seat_label}>
                Seat {p.seat_label}: {p.name} ({p.gender}, {p.age}){p.primary ? " · primary" : ""}
                {p.id_masked && <span className="text-muted"> · {p.id_type} {p.id_masked}</span>}
              </li>
            ))}
          </ul>
        )}
        {o.contact_phone_masked && <p className="mt-2 text-xs text-muted">Contact {o.contact_phone_masked}</p>}
        <ul className="mt-3 list-disc pl-5 text-xs text-muted">
          {busPolicyLines(o.cancellation_policy).map((l) => (
            <li key={l}>{l}</li>
          ))}
        </ul>
      </section>

      <section className="rounded-card border border-line bg-surface p-4 text-sm shadow-card">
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
