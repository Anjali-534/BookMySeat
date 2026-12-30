"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import {
  apiErrorCode,
  apiErrorMessage,
  categoryName,
  DEFAULT_CATEGORY_COLOURS,
  formatPaise,
  type Booking,
  type Checkout,
  type LayoutCategory,
  type MapSeat,
  type SeatEvent,
} from "@bookmyseat/types";
import { browserApi, newIdempotencyKey } from "@bookmyseat/web-core/client";
import { openRazorpay } from "@/lib/razorpay";

const MAX_SEATS = 10;
const FEE_GST_BPS = 1800;

/** A movie show or a seated event session: both use the same hold engine and seat stream. */
export type SeatTarget = { kind: "show" | "session"; id: string };
type Props = {
  target: SeatTarget;
  prices: { category: string; price_paise: number }[];
  categories: LayoutCategory[];
  feePaise: number;
  /** Where to come back after logging in. */
  returnPath: string;
};
export type Held = { booking: Booking; checkout: Checkout };

export function SeatPicker({ target, prices, categories, feePaise, returnPath }: Props) {
  const showId = target.id;
  const router = useRouter();
  const [seats, setSeats] = useState<MapSeat[] | null>(null);
  const [selected, setSelected] = useState<string[]>([]);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [held, setHeld] = useState<Held | null>(null);
  const [live, setLive] = useState(false);
  const holdKey = useRef<string | null>(null);
  const priceOf = useMemo(() => new Map(prices.map((p) => [p.category, p.price_paise])), [prices]);
  const colourOf = useMemo(
    () => new Map(categories.map((c) => [c.id, c.colour])),
    [categories],
  );
  const colour = (cat: string) => colourOf.get(cat) ?? DEFAULT_CATEGORY_COLOURS[cat] ?? "#6b7280";

  const loadMap = useCallback(async () => {
    const { data } =
      target.kind === "show"
        ? await browserApi.GET("/api/v1/shows/{showId}/seats", { params: { path: { showId } } })
        : await browserApi.GET("/api/v1/sessions/{sessionId}/seats", { params: { path: { sessionId: showId } } });
    if (data) setSeats(data.seats);
  }, [showId, target.kind]);

  // Live updates: { seat_id, status } only. Refetch the map after any reconnect.
  useEffect(() => {
    loadMap();
    const es = new EventSource(`/api/bff/api/v1/${target.kind === "show" ? "shows" : "sessions"}/${showId}/seats/stream`);
    let poll: ReturnType<typeof setInterval> | null = null;
    es.onopen = () => {
      setLive(true);
      if (poll) clearInterval(poll);
      poll = null;
      loadMap();
    };
    es.addEventListener("seat", (e) => {
      const ev = JSON.parse((e as MessageEvent<string>).data) as SeatEvent;
      setSeats((cur) => cur?.map((s) => (s.seat_id === ev.seat_id ? { ...s, status: ev.status } : s)) ?? cur);
    });
    es.onerror = () => {
      setLive(false);
      // Stream refused (e.g. too many tabs) or dropped: poll until it's back.
      poll ??= setInterval(loadMap, 10_000);
    };
    return () => {
      es.close();
      if (poll) clearInterval(poll);
    };
  }, [showId, target.kind, loadMap]);

  // Drop selected seats that someone else just took.
  useEffect(() => {
    if (held || !seats) return;
    const gone = selected.filter((id) => seats.find((s) => s.seat_id === id)?.status !== "available");
    if (gone.length) {
      setSelected((cur) => cur.filter((id) => !gone.includes(id)));
      setNotice("A seat you picked was just taken by someone else.");
    }
  }, [seats, selected, held]);

  function toggle(s: MapSeat) {
    setNotice(null);
    if (s.status !== "available") return;
    setSelected((cur) => {
      if (cur.includes(s.seat_id)) return cur.filter((id) => id !== s.seat_id);
      if (cur.length >= MAX_SEATS) {
        setNotice(`You can pick up to ${MAX_SEATS} seats.`);
        return cur;
      }
      return [...cur, s.seat_id];
    });
  }

  const ticketTotal = selected.reduce((sum, id) => {
    const s = seats?.find((x) => x.seat_id === id);
    return sum + (s ? (priceOf.get(s.category) ?? 0) : 0);
  }, 0);
  const fee = feePaise * selected.length;
  const feeGst = Math.round((fee * FEE_GST_BPS) / 10000);

  async function hold() {
    setError(null);
    setBusy(true);
    holdKey.current ??= newIdempotencyKey();
    const key = holdKey.current;
    const { data, error: err, response } =
      target.kind === "show"
        ? await browserApi.POST("/api/v1/shows/{showId}/holds", {
            params: { path: { showId }, header: { "Idempotency-Key": key } },
            body: { seat_ids: selected },
          })
        : await browserApi.POST("/api/v1/sessions/{sessionId}/holds", {
            params: { path: { sessionId: showId }, header: { "Idempotency-Key": key } },
            body: { seat_ids: selected },
          });
    setBusy(false);
    if (response.status === 401) {
      router.push(`/login?next=${encodeURIComponent(returnPath)}`);
      return;
    }
    if (!data) {
      holdKey.current = null;
      setError(apiErrorMessage(err));
      if (apiErrorCode(err) === "seats_unavailable") loadMap();
      return;
    }
    holdKey.current = null;
    setHeld(data);
  }

  async function release() {
    if (!held) return;
    await browserApi.POST("/api/v1/bookings/{bookingId}/release", { params: { path: { bookingId: held.booking.id } } });
    setHeld(null);
    setSelected([]);
    loadMap();
  }

  if (!seats) return <p className="text-sm text-muted">Loading seats…</p>;
  if (held) return <CheckoutPanel held={held} onRelease={release} onDone={(id) => router.push(`/bookings/${id}`)} />;

  const rows = groupRows(seats);
  const cols = Math.max(...seats.map((s) => s.col_index)) + 1;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-4 text-xs text-muted">
        {prices.map((p) => (
          <span key={p.category} className="flex items-center gap-1.5">
            <span className="h-3 w-3 rounded border-2" style={{ borderColor: colour(p.category) }} aria-hidden />
            {categoryName(p.category, categories)} {formatPaise(p.price_paise)}
          </span>
        ))}
        <span className="ml-auto flex items-center gap-1.5" title={live ? "Live" : "Reconnecting"}>
          <span className={`h-2 w-2 rounded-full ${live ? "bg-success" : "bg-warning"}`} /> {live ? "Live" : "Updating every 10s"}
        </span>
      </div>

      <div className="overflow-x-auto rounded-card border border-line bg-surface p-4 shadow-card">
        <div className="mx-auto mb-6 h-1.5 w-2/3 rounded-full bg-line" aria-hidden />
        <p className="-mt-5 mb-4 text-center text-[11px] uppercase tracking-widest text-muted">
          {target.kind === "show" ? "Screen this way" : "Stage this way"}
        </p>
        <div className="mx-auto w-max space-y-1.5">
          {rows.map(({ label, seats: rs }) => (
            <div key={label} className="flex items-center gap-2">
              <span className="w-5 text-right text-xs text-muted">{label}</span>
              <div className="grid gap-1.5" style={{ gridTemplateColumns: `repeat(${cols}, 1.75rem)` }}>
                {rs.map((s) => {
                  const mine = selected.includes(s.seat_id);
                  const taken = s.status !== "available";
                  return (
                    <button
                      key={s.seat_id}
                      type="button"
                      onClick={() => toggle(s)}
                      disabled={taken}
                      aria-pressed={mine}
                      aria-label={`${s.row_label}${s.seat_number} ${categoryName(s.category, categories)} ${taken ? "unavailable" : formatPaise(priceOf.get(s.category) ?? 0)}`}
                      style={{
                        gridColumnStart: s.col_index + 1,
                        ...(mine || taken ? {} : { borderColor: colour(s.category), color: colour(s.category) }),
                      }}
                      className={`h-7 rounded-md border text-[10px] font-medium transition ${
                        mine
                          ? "border-primary bg-primary text-primary-fg"
                          : taken
                            ? "cursor-not-allowed border-line bg-line text-muted/60"
                            : "hover:bg-bg"
                      }`}
                    >
                      {s.seat_number}
                    </button>
                  );
                })}
              </div>
            </div>
          ))}
        </div>
        <div className="mt-5 flex flex-wrap justify-center gap-4 text-xs text-muted">
          <Legend className="border-success" label="Available" />
          <Legend className="border-primary bg-primary" label="Selected" />
          <Legend className="border-line bg-line" label="Taken" />
        </div>
      </div>

      {notice && <p className="text-sm text-warning">{notice}</p>}
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}

      <div className="sticky bottom-0 flex flex-wrap items-center justify-between gap-3 rounded-card border border-line bg-surface p-4 shadow-card">
        <div className="text-sm">
          {selected.length === 0 ? (
            <span className="text-muted">Pick your seats</span>
          ) : (
            <>
              <span className="font-medium">{selected.length} seat{selected.length > 1 ? "s" : ""}</span>
              <span className="text-muted"> · {formatPaise(ticketTotal)} + fee {formatPaise(fee + feeGst)} (incl. GST)</span>
            </>
          )}
        </div>
        <button
          type="button"
          onClick={hold}
          disabled={selected.length === 0 || busy}
          className="rounded-btn bg-primary px-5 py-2.5 font-medium text-primary-fg hover:bg-primary-hover disabled:opacity-50"
        >
          {busy ? "Holding seats…" : selected.length ? `Pay ${formatPaise(ticketTotal + fee + feeGst)}` : "Continue"}
        </button>
      </div>
    </div>
  );
}

function Legend({ className, label }: { className: string; label: string }) {
  return (
    <span className="flex items-center gap-1.5">
      <span className={`h-3.5 w-3.5 rounded border ${className}`} /> {label}
    </span>
  );
}

function groupRows(seats: MapSeat[]) {
  const rows: { label: string; seats: MapSeat[] }[] = [];
  for (const s of seats) {
    const last = rows[rows.length - 1];
    if (last && last.label === s.row_label) last.seats.push(s);
    else rows.push({ label: s.row_label, seats: [s] });
  }
  return rows;
}

// ---------- checkout ----------

/** Pays a payment order (Razorpay, or the dev simulator) and verifies it with the API. */
export function usePayment(bookingId: string, checkout: Checkout, onDone: (bookingId: string) => void) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const isFake = checkout.provider === "fake";

  async function verify(paymentId: string, signature: string) {
    const { data, error: err, response } = await browserApi.POST("/api/v1/bookings/{bookingId}/verify", {
      params: { path: { bookingId } },
      body: { razorpay_payment_id: paymentId, razorpay_signature: signature },
    });
    // 202 / 502 = still confirming: the booking page keeps checking.
    if (data || response.status === 202 || response.status === 502) return onDone(bookingId);
    setError(apiErrorMessage(err, "Payment could not be verified"));
  }

  async function pay() {
    setError(null);
    setBusy(true);
    try {
      if (isFake) {
        const { data, error: err } = await browserApi.POST("/api/v1/dev/razorpay/simulate", {
          body: { booking_id: bookingId, event: "payment.captured" },
        });
        if (!data?.checkout) {
          setError(apiErrorMessage(err, "Dev simulator unavailable: set DEV_WEBHOOK_SIM=true in services/api/.env"));
          return;
        }
        await verify(data.checkout.razorpay_payment_id, data.checkout.razorpay_signature);
        return;
      }
      const out = await openRazorpay(checkout);
      if (out.kind === "paid") await verify(out.paymentId, out.signature);
      else if (out.kind === "unavailable") setError("Couldn't load Razorpay Checkout. Check your connection and try again.");
    } finally {
      setBusy(false);
    }
  }

  return { busy, setBusy, error, setError, isFake, pay };
}

export function CheckoutPanel({
  held,
  onRelease,
  onDone,
  changeLabel = "Change seats",
}: {
  held: Held;
  onRelease: () => void;
  onDone: (bookingId: string) => void;
  changeLabel?: string;
}) {
  const { booking: b, checkout } = held;
  const [left, setLeft] = useState(() => secondsLeft(b.hold_expires_at));
  const { busy, setBusy, error, setError, isFake, pay } = usePayment(b.id, checkout, onDone);
  const isTable = b.vertical === "restaurant";
  const isBus = b.vertical === "bus";
  const isFlight = b.vertical === "flight";

  useEffect(() => {
    const t = setInterval(() => setLeft(secondsLeft(b.hold_expires_at)), 1000);
    return () => clearInterval(t);
  }, [b.hold_expires_at]);

  async function simulateFailure() {
    setBusy(true);
    await browserApi.POST("/api/v1/dev/razorpay/simulate", { body: { booking_id: b.id, event: "payment.failed" } });
    setBusy(false);
    setError(`Payment failed (simulated). ${isTable ? "Your table is" : isBus ? "Your seats are" : isFlight ? "Your booking is" : "Your tickets are"} still held; you can try again.`);
  }

  const expired = left <= 0;
  return (
    <div className="mx-auto max-w-md space-y-4 rounded-card border border-line bg-surface p-6 shadow-card">
      <div className="flex items-center justify-between">
        <h2 className="text-lg font-semibold">Review &amp; pay</h2>
        <span className={`rounded-full px-2.5 py-1 text-xs font-medium ${left < 60 ? "bg-danger/10 text-danger" : "bg-bg text-muted"}`}>
          {expired ? "Hold expired" : `Held ${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`}
        </span>
      </div>
      <p className="text-sm text-muted">{b.seats.map((s) => s.label).join(", ")}</p>
      {b.vertical === "event" && b.ticket_gst.length > 0 && (
        <p className="text-xs text-muted">
          Includes GST {b.ticket_gst.map((g) => `${g.rate_bps / 100}% ${formatPaise(g.gst_paise)}`).join(" · ")}
        </p>
      )}
      <dl className="space-y-1.5 text-sm">
        <Row
          k={
            isTable
              ? `Deposit (${b.seat_count} ${b.seat_count === 1 ? "guest" : "guests"})`
              : isBus
                ? `Bus fare (${b.seat_count} ${b.seat_count === 1 ? "seat" : "seats"})`
                : isFlight
                  ? `Air fare (${b.flight?.fares.length === 1 ? "1 traveller" : `${b.flight?.fares.length} travellers`})`
                  : `Tickets (${b.seat_count})`
          }
          v={formatPaise(b.ticket_amount_paise)}
        />
        <Row k="Convenience fee" v={formatPaise(b.fee_paise)} />
        <Row k="GST on fee (18%)" v={formatPaise(b.fee_gst_paise)} />
        <div className="border-t border-line pt-2">
          <Row k="Total" v={formatPaise(b.total_paise)} bold />
        </div>
      </dl>
      <p className="text-xs text-muted">
        {isTable
          ? "The deposit includes GST and is deducted from your bill at the restaurant. The convenience fee isn’t refunded if you cancel."
          : isBus
            ? `The fare includes GST, as the operator charges it. ${b.bus?.fee.note ?? ""}`
            : isFlight
              ? `The fare includes taxes and GST, as the airline charges it. ${b.flight?.fee.note ?? ""}`
              : "Ticket prices include GST. The convenience fee isn’t refunded if you cancel."}
      </p>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      <button
        type="button"
        onClick={pay}
        disabled={busy || expired}
        className="w-full rounded-btn bg-primary py-3 font-medium text-primary-fg hover:bg-primary-hover disabled:opacity-50"
      >
        {busy ? "Processing…" : isFake ? `Pay ${formatPaise(b.total_paise)} (test, no money moves)` : `Pay ${formatPaise(b.total_paise)}`}
      </button>
      {isFake && (
        <button type="button" onClick={simulateFailure} disabled={busy || expired} className="w-full text-sm text-muted underline">
          Simulate a failed payment
        </button>
      )}
      <button type="button" onClick={onRelease} disabled={busy} className="w-full text-sm text-primary">
        {changeLabel}
      </button>
      {isFake && (
        <p className="rounded-btn bg-warning/10 px-3 py-2 text-xs text-warning">
          Dev mode: PAYMENT_PROVIDER=fake. Payment goes through the signed-webhook simulator.
        </p>
      )}
    </div>
  );
}

function Row({ k, v, bold }: { k: string; v: string; bold?: boolean }) {
  return (
    <div className={`flex justify-between ${bold ? "font-semibold" : ""}`}>
      <dt>{k}</dt>
      <dd>{v}</dd>
    </div>
  );
}

function secondsLeft(iso: string) {
  return Math.max(0, Math.floor((Date.parse(iso) - Date.now()) / 1000));
}
