"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { apiErrorMessage, formatPaise, type FlightFareChange } from "@bookmyseat/types";
import { browserApi } from "@bookmyseat/web-core/client";
import { PayLine } from "@/components/FlightTicket";
import { usePayment } from "@/components/SeatPicker";

const secondsLeft = (iso: string) => Math.max(0, Math.floor((Date.parse(iso) - Date.now()) / 1000));

/** The fare rose after payment: pay the difference, or decline and get everything back. */
export function FlightFareChangePanel({ bookingId, change: c }: { bookingId: string; change: FlightFareChange }) {
  const router = useRouter();
  const { busy, setBusy, error, setError, isFake, pay } = usePayment(bookingId, c.checkout, () => router.refresh());
  const [left, setLeft] = useState<number | null>(null); // set on the client only: the server's clock differs
  useEffect(() => {
    const tick = () => setLeft(secondsLeft(c.expires_at));
    tick();
    const t = setInterval(tick, 1000);
    return () => clearInterval(t);
  }, [c.expires_at]);
  const expired = left === 0;
  // After paying, declining or running out of time the server settles it: keep asking.
  useEffect(() => {
    const t = setInterval(() => router.refresh(), 5000);
    return () => clearInterval(t);
  }, [router]);

  async function decline() {
    setBusy(true);
    setError(null);
    const { data, error: err } = await browserApi.POST("/api/v1/bookings/{bookingId}/fare-change/decline", { params: { path: { bookingId } } });
    setBusy(false);
    if (!data) setError(apiErrorMessage(err));
    router.refresh();
  }

  return (
    <section aria-labelledby="fare-change" className="space-y-3 rounded-card border border-warning bg-surface p-5 text-sm shadow-card">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="fare-change" className="text-lg font-semibold">The airline raised this fare</h2>
        {left !== null && (
          <span className={`rounded-full px-2.5 py-1 text-xs font-medium ${left < 60 ? "bg-danger/10 text-danger" : "bg-bg text-muted"}`}>
            {expired ? "Time's up" : `${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")} left`}
          </span>
        )}
      </div>
      <p>It went up between your payment and the ticket being issued. Nothing is booked yet: you decide.</p>
      <dl className="space-y-1.5">
        <PayLine k="Fare you paid" v={formatPaise(c.old_fare_paise)} />
        <PayLine k="Fare now" v={formatPaise(c.new_fare_paise)} />
        <PayLine k="To pay now" v={formatPaise(c.extra_paise)} bold />
      </dl>
      <p className="text-xs text-muted">No extra convenience fee. If you decline or time runs out, everything you paid is refunded, convenience fee included.</p>
      {error && <p role="alert" className="text-danger">{error}</p>}
      {expired ? (
        <p>Time ran out, so we&apos;re refunding everything you paid. This page updates automatically.</p>
      ) : (
        <div className="flex flex-wrap gap-3">
          <button type="button" onClick={pay} disabled={busy} className="flex-1 rounded-btn bg-primary px-4 py-2.5 font-medium text-primary-fg hover:bg-primary-hover disabled:opacity-50">
            {busy ? "Working…" : `Pay ${formatPaise(c.extra_paise)} more${isFake ? " (test, no money moves)" : ""}`}
          </button>
          <button type="button" onClick={decline} disabled={busy} className="rounded-btn border border-line px-4 py-2.5 font-medium disabled:opacity-50">
            Decline and refund me
          </button>
        </div>
      )}
    </section>
  );
}
