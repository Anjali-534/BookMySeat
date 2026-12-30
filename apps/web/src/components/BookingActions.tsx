"use client";

import { useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { apiErrorMessage, formatPaise, formatShowDate, formatShowTime, type Booking } from "@bookmyseat/types";
import { browserApi, newIdempotencyKey } from "@bookmyseat/web-core/client";
import { FlightRefundLines } from "@/components/FlightTicket";

/** Cancel button, plus auto-refresh while a payment or refund is in flight. */
export function BookingActions({ booking: b }: { booking: Booking }) {
  const router = useRouter();
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const key = useRef<string | null>(null);

  const inFlight = b.status === "pending_payment" || b.status === "processing" || b.refunds.some((r) => r.status === "pending" || r.status === "processing");
  useEffect(() => {
    if (!inFlight) return;
    const t = setInterval(() => router.refresh(), 4000);
    return () => clearInterval(t);
  }, [inFlight, router]);

  async function cancel() {
    setBusy(true);
    setError(null);
    key.current ??= newIdempotencyKey();
    const { data, error: err } = await browserApi.POST("/api/v1/bookings/{bookingId}/cancel", {
      params: { path: { bookingId: b.id }, header: { "Idempotency-Key": key.current } },
    });
    setBusy(false);
    if (!data) {
      setError(apiErrorMessage(err));
      return;
    }
    key.current = null;
    setConfirming(false);
    router.refresh();
  }

  if (b.status === "pending_payment") {
    return <p className="text-center text-sm text-muted">Confirming your payment… this page updates automatically.</p>;
  }
  if (b.status === "processing" && b.flight?.fare_change) return null; // FlightFareChangePanel asks the customer
  if (b.status === "processing") {
    return (
      <p className="text-center text-sm text-muted">
        Payment received. We&apos;re getting your ticket from the {b.vertical === "flight" ? "airline" : "operator"}… this page updates automatically.
      </p>
    );
  }
  const c = b.cancellation;
  if (b.status !== "confirmed") return null;
  if (!c.cancellable) {
    return c.reason ? <p className="text-center text-xs text-muted">{c.reason}</p> : null;
  }
  const isFlight = b.vertical === "flight";
  const freeTable = b.vertical === "restaurant" && b.total_paise === 0;
  const until = c.deadline ? `${formatShowDate(c.deadline)}, ${formatShowTime(c.deadline)}` : "before the show";
  return (
    <div className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
      {!confirming ? (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="text-muted">
            {freeTable ? `Plans changed? Cancel free until ${until}.` : c.free_cancel ? `The airline moved this flight: cancel until ${until} and get everything back.` : `Cancel until ${until} for a ${formatPaise(c.refund_paise)} refund.`}
          </p>
          <button type="button" onClick={() => setConfirming(true)} className="rounded-btn border border-danger px-4 py-2 font-medium text-danger">
            {b.vertical === "restaurant" ? "Cancel reservation" : b.vertical === "bus" || isFlight ? "Cancel ticket" : "Cancel booking"}
          </button>
        </div>
      ) : (
        <div className="space-y-3">
          {freeTable ? (
            <p>Cancel your table? The restaurant is told straight away.</p>
          ) : (
          <p>
            Cancel and get <span className="font-semibold">{formatPaise(c.refund_paise)}</span> back to your original payment method{" "}
            {isFlight ? "within 14 working days (usually 5-7)?" : "in 5-7 working days?"}{" "}
            {c.free_cancel
              ? "That's everything you paid, convenience fee included, because the airline moved this flight."
              : b.vertical === "bus"
                ? "The operator's cancellation charge and the convenience fee aren't refunded."
                : "The convenience fee isn't refunded."}
          </p>
          )}
          {c.breakdown && !c.free_cancel && <FlightRefundLines refund={c.breakdown} />}
          {error && <p role="alert" className="text-danger">{error}</p>}
          <div className="flex gap-3">
            <button type="button" onClick={cancel} disabled={busy} className="rounded-btn bg-danger px-4 py-2 font-medium text-white disabled:opacity-60">
              {busy ? "Cancelling…" : "Yes, cancel"}
            </button>
            <button type="button" onClick={() => setConfirming(false)} className="rounded-btn px-4 py-2 text-muted">
              Keep booking
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
