"use client";

import { useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { apiErrorMessage, formatPaise, formatShowDate, formatShowTime, gstRateLabel, type PublicTicketType } from "@bookmyseat/types";
import { browserApi, newIdempotencyKey } from "@bookmyseat/web-core/client";
import { CheckoutPanel, type Held } from "@/components/SeatPicker";

const FEE_GST_BPS = 1800;
const MAX_PER_ORDER = 10;

type Props = { sessionId: string; ticketTypes: PublicTicketType[]; feePaise: number };

/** General admission: a quantity stepper per ticket type, then the same 10-minute hold and checkout. */
export function GAPicker({ sessionId, ticketTypes, feePaise }: Props) {
  const router = useRouter();
  const [qty, setQty] = useState<Record<string, number>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [held, setHeld] = useState<Held | null>(null);
  const [types, setTypes] = useState(ticketTypes);
  const holdKey = useRef<string | null>(null);

  const count = Object.values(qty).reduce((a, b) => a + b, 0);
  const tickets = types.reduce((sum, t) => sum + (qty[t.id] ?? 0) * t.price_paise, 0);
  const fee = feePaise * count;
  const feeGst = Math.round((fee * FEE_GST_BPS) / 10000);

  function step(t: PublicTicketType, d: number) {
    setError(null);
    setQty((cur) => {
      const n = Math.max(0, Math.min((cur[t.id] ?? 0) + d, t.per_order_max, t.remaining));
      if (d > 0 && count >= MAX_PER_ORDER) return cur;
      return { ...cur, [t.id]: n };
    });
  }

  async function refresh() {
    const { data } = await browserApi.GET("/api/v1/sessions/{sessionId}", { params: { path: { sessionId } } });
    if (data) setTypes(data.ticket_types);
  }

  async function hold() {
    setError(null);
    setBusy(true);
    holdKey.current ??= newIdempotencyKey();
    const items = Object.entries(qty)
      .filter(([, n]) => n > 0)
      .map(([ticket_type_id, quantity]) => ({ ticket_type_id, quantity }));
    const { data, error: err, response } = await browserApi.POST("/api/v1/sessions/{sessionId}/holds", {
      params: { path: { sessionId }, header: { "Idempotency-Key": holdKey.current } },
      body: { items },
    });
    setBusy(false);
    if (response.status === 401) {
      router.push(`/login?next=${encodeURIComponent(`/sessions/${sessionId}`)}`);
      return;
    }
    holdKey.current = null;
    if (!data) {
      setError(apiErrorMessage(err));
      refresh();
      return;
    }
    setHeld(data);
  }

  async function release() {
    if (!held) return;
    await browserApi.POST("/api/v1/bookings/{bookingId}/release", { params: { path: { bookingId: held.booking.id } } });
    setHeld(null);
    refresh();
  }

  if (held) {
    return <CheckoutPanel held={held} onRelease={release} onDone={(id) => router.push(`/bookings/${id}`)} changeLabel="Change tickets" />;
  }

  return (
    <div className="space-y-4">
      <ul className="divide-y divide-line rounded-card border border-line bg-surface shadow-card">
        {types.map((t) => {
          const n = qty[t.id] ?? 0;
          const soldOut = t.remaining <= 0;
          const notYet = !t.on_sale && Date.parse(t.sale_starts_at) > Date.now();
          return (
            <li key={t.id} className="flex flex-wrap items-center justify-between gap-3 p-4">
              <div>
                <p className="font-medium">{t.name}</p>
                {t.description && <p className="text-sm text-muted">{t.description}</p>}
                <p className="text-sm">
                  {formatPaise(t.price_paise)}{" "}
                  <span className="text-xs text-muted">
                    incl. GST {gstRateLabel(t.gst_rate_bps)} ({formatPaise(t.gst_paise)})
                  </span>
                </p>
                {t.on_sale && !soldOut && t.remaining <= 20 && <p className="text-xs text-warning">Only {t.remaining} left</p>}
              </div>
              {soldOut ? (
                <span className="text-sm font-medium text-muted">Sold out</span>
              ) : !t.on_sale ? (
                <span className="text-sm text-muted">
                  {notYet ? `On sale ${formatShowDate(t.sale_starts_at)}, ${formatShowTime(t.sale_starts_at)}` : "Sales closed"}
                </span>
              ) : (
                <div className="flex items-center gap-3">
                  <button
                    type="button"
                    onClick={() => step(t, -1)}
                    disabled={n === 0}
                    aria-label={`Remove one ${t.name}`}
                    className="h-8 w-8 rounded-full border border-line text-lg disabled:opacity-40"
                  >
                    −
                  </button>
                  <span className="w-5 text-center font-medium" aria-live="polite">{n}</span>
                  <button
                    type="button"
                    onClick={() => step(t, 1)}
                    disabled={n >= Math.min(t.per_order_max, t.remaining) || count >= MAX_PER_ORDER}
                    aria-label={`Add one ${t.name}`}
                    className="h-8 w-8 rounded-full border border-primary text-lg text-primary disabled:opacity-40"
                  >
                    +
                  </button>
                </div>
              )}
            </li>
          );
        })}
      </ul>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      <div className="sticky bottom-0 flex flex-wrap items-center justify-between gap-3 rounded-card border border-line bg-surface p-4 shadow-card">
        <div className="text-sm">
          {count === 0 ? (
            <span className="text-muted">Choose your tickets</span>
          ) : (
            <>
              <span className="font-medium">{count} ticket{count > 1 ? "s" : ""}</span>
              <span className="text-muted"> · {formatPaise(tickets)} + fee {formatPaise(fee + feeGst)} (incl. GST)</span>
            </>
          )}
        </div>
        <button
          type="button"
          onClick={hold}
          disabled={count === 0 || busy}
          className="rounded-btn bg-primary px-5 py-2.5 font-medium text-primary-fg hover:bg-primary-hover disabled:opacity-50"
        >
          {busy ? "Holding tickets…" : count ? `Pay ${formatPaise(tickets + fee + feeGst)}` : "Continue"}
        </button>
      </div>
    </div>
  );
}
