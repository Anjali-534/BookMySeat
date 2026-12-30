import type { Metadata } from "next";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import {
  BOOKING_STATUS_LABELS,
  FLIGHT_CANCEL_REASONS,
  RESERVATION_STATUS_LABELS,
  formatPaise,
  formatShowDate,
  formatShowTime,
  gstRateLabel,
  tableLabel,
} from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { BookingActions } from "@/components/BookingActions";
import { BusPayment, BusTicket } from "@/components/BusTicket";
import { FlightFareChangePanel } from "@/components/FlightFareChangePanel";
import { FlightPayment, FlightTicket } from "@/components/FlightTicket";
import { Poster } from "@/components/Poster";
import { RestaurantCover } from "@/components/RestaurantCover";
import { TicketQR } from "@/components/TicketQR";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ bookingId: string }> };

export const metadata: Metadata = { title: "Your booking", robots: { index: false } };

const REFUND_STATUS: Record<string, string> = {
  pending: "Refund queued",
  processing: "Refund in progress (5-7 working days)",
  processed: "Refunded",
  failed: "Refund failed: our team has been notified",
};

const CANCEL_REASON: Record<string, string> = {
  user: "You cancelled this booking.",
  show_cancelled: "The organiser cancelled this show. You get a full refund, including the convenience fee.",
  late_payment: "Your payment arrived after your hold ran out and the tickets went to someone else. It's being refunded in full.",
  amount_mismatch: "There was a problem with the payment amount. It's being refunded in full.",
  admin: "Cancelled by support.",
  ticket_failed: "The operator couldn't issue your ticket. You get a full refund, including the convenience fee.",
  operator_cancelled: "The operator cancelled this bus. You get a full refund, including the convenience fee.",
};

export default async function BookingPage({ params }: Props) {
  const { bookingId } = await params;
  const api = await serverApi(authConfig);
  const { data, response } = await api.GET("/api/v1/bookings/{bookingId}", { params: { path: { bookingId } } });
  if (response.status === 401) redirect(`${authConfig.loginPath}?next=/bookings/${bookingId}`);
  if (response.status === 404 || !data) notFound();
  const b = data.booking;
  const s = b.show;
  const confirmed = b.status === "confirmed";
  const isEvent = b.vertical === "event";
  const r = b.reservation;
  const isTable = b.vertical === "restaurant" && r !== null;
  const ticketLabel = (t: { kind: string; seat_label: string }) => (t.kind === "seat" ? `Seat ${t.seat_label}` : t.seat_label);
  const bus = b.vertical === "bus" ? b.bus : null;

  if (bus) {
    return (
      <div className="mx-auto max-w-2xl space-y-6">
        <Link href="/account" className="text-sm text-primary">← My bookings</Link>
        <BusTicket booking={b} bus={bus} />
        {b.cancel_reason && (
          <p className="rounded-card bg-warning/10 p-4 text-sm text-warning">{CANCEL_REASON[b.cancel_reason]}</p>
        )}
        <BusPayment booking={b} bus={bus} />
        <BookingActions booking={b} />
      </div>
    );
  }

  const flight = b.vertical === "flight" ? b.flight : null;
  if (flight) {
    return (
      <div className="mx-auto max-w-2xl space-y-6">
        <Link href="/account" className="text-sm text-primary">← My bookings</Link>
        {flight.fare_change && <FlightFareChangePanel bookingId={b.id} change={flight.fare_change} />}
        <FlightTicket booking={b} flight={flight} />
        {b.cancel_reason && (
          <p className="rounded-card bg-warning/10 p-4 text-sm text-warning">{FLIGHT_CANCEL_REASONS[b.cancel_reason] ?? "This booking was cancelled."}</p>
        )}
        <FlightPayment booking={b} flight={flight} />
        <BookingActions booking={b} />
      </div>
    );
  }

  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <Link href="/account" className="text-sm text-primary">← My bookings</Link>
      <div className="overflow-hidden rounded-card border border-line bg-surface shadow-card">
        <div className="grid gap-4 p-5 sm:grid-cols-[120px_1fr]">
          <div className="w-[120px]">
            {isTable ? (
              <RestaurantCover slug={s.slug} name={s.title} photo={s.poster_url} className="!aspect-square" />
            ) : (
              <Poster slug={s.slug} title={s.title} posterUrl={s.poster_url} />
            )}
          </div>
          <div>
            <span className={`rounded-full px-2 py-0.5 text-xs font-medium ${confirmed ? "bg-success/10 text-success" : "bg-bg text-muted"}`}>
              {BOOKING_STATUS_LABELS[b.status]}
            </span>
            <h1 className="mt-2 text-xl font-semibold">{s.title}</h1>
            {!isTable && (
              <p className="text-sm text-muted">
                {[s.rating, s.language, isEvent ? null : s.format].filter(Boolean).join(" · ")}
              </p>
            )}
            <p className="mt-3 font-medium">
              {formatShowDate(s.starts_at)}, {formatShowTime(s.starts_at)}
            </p>
            <p className="text-sm text-muted">
              {[s.venue_name, s.hall_name].filter(Boolean).join(", ")}
            </p>
            <p className="text-sm text-muted">{s.venue_address}</p>
            {isTable && r ? (
              <div className="mt-3 space-y-1 text-sm">
                <p>
                  <span className="font-medium">{tableLabel(r.party_size)}</span>
                  {confirmed && r.status !== "booked" && <span className="ml-2 text-muted">· {RESERVATION_STATUS_LABELS[r.status]}</span>}
                </p>
                {r.special_request && <p className="text-muted">Your request: {r.special_request}</p>}
              </div>
            ) : (
              <p className="mt-3 text-sm">
                {b.seats.some((x) => x.kind === "seat") ? "Seats" : "Tickets"}{" "}
                <span className="font-medium">{b.seats.map((x) => x.label).join(", ")}</span>
              </p>
            )}
          </div>
        </div>
        {confirmed && (
          <div className="border-t border-dashed border-line bg-bg px-5 py-4 text-center">
            <p className="text-xs uppercase tracking-widest text-muted">
              {isTable
                ? "Show this QR (or the code) at the restaurant"
                : b.tickets.length > 1
                  ? "One QR per person: show them at the entrance"
                  : "Show this QR at the entrance"}
            </p>
            <div className="mt-3 flex flex-wrap justify-center gap-4">
              {b.tickets.map((t) => (
                <div key={t.ticket_id} className="text-center">
                  {t.qr_token && <TicketQR token={t.qr_token} size={160} />}
                  <p className="mt-1 text-sm font-medium">{ticketLabel(t)}</p>
                  {t.status === "used" && t.checked_in_at && (
                    <p className="text-xs text-success">Scanned at {formatShowTime(t.checked_in_at)}</p>
                  )}
                </div>
              ))}
            </div>
            <p className="mt-3 text-xs text-muted">Can't scan? Give the booking code</p>
            <p className="font-mono text-2xl font-bold tracking-[0.2em]">{b.code}</p>
          </div>
        )}
      </div>

      {b.cancel_reason && (
        <p className="rounded-card bg-warning/10 p-4 text-sm text-warning">
          {isTable && b.cancel_reason === "show_cancelled"
            ? `The restaurant cancelled this slot.${b.total_paise > 0 ? " You get a full refund, including the convenience fee." : ""}`
            : CANCEL_REASON[b.cancel_reason]}
        </p>
      )}

      {isTable && r && r.no_show_at && (
        <p className="rounded-card bg-warning/10 p-4 text-sm text-warning">
          The restaurant marked this reservation as a no-show. Three no-shows in 90 days pauses free reservations.
        </p>
      )}

      {isTable && r && r.mode === "free" ? (
        <section className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
          <h2 className="font-medium">Free reservation</h2>
          <p className="mt-2 text-muted">Nothing to pay now: you pay the restaurant for your meal as usual.</p>
        </section>
      ) : (
      <section className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
        <h2 className="font-medium">Payment</h2>
        <dl className="mt-3 space-y-1.5">
          <Line
            k={isTable ? `Deposit for ${b.seat_count} (GST included)` : `Tickets (${b.seat_count}, GST included)`}
            v={formatPaise(b.ticket_amount_paise)}
          />
          {b.ticket_gst.map((g) => (
            <Line key={g.rate_bps} sub k={`  of which GST ${gstRateLabel(g.rate_bps)} on ${formatPaise(g.taxable_paise)}`} v={formatPaise(g.gst_paise)} />
          ))}
          <Line k="Convenience fee" v={formatPaise(b.fee_paise)} />
          <Line k="GST on fee" v={formatPaise(b.fee_gst_paise)} />
          <Line k="Total paid" v={formatPaise(b.total_paise)} bold />
        </dl>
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
        {isTable && confirmed && (
          <p className="mt-4 rounded-btn bg-bg p-3 text-xs">
            The restaurant deducts your {formatPaise(b.ticket_amount_paise)} deposit from the bill. Show the booking code when you pay.
          </p>
        )}
      </section>
      )}

      <BookingActions booking={b} />
    </div>
  );
}

function Line({ k, v, bold, sub }: { k: string; v: string; bold?: boolean; sub?: boolean }) {
  return (
    <div className={`flex justify-between gap-4 ${bold ? "border-t border-line pt-2 font-semibold" : ""} ${sub ? "pl-4 text-xs" : ""}`}>
      <dt className={bold ? "" : "text-muted"}>{k}</dt>
      <dd>{v}</dd>
    </div>
  );
}
