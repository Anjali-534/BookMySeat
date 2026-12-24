"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { apiErrorMessage, formatPaise, formatShowTime, istToday, minutesLabel, type PublicSlots, type ReservationMode } from "@bookmyseat/types";
import { browserApi, newIdempotencyKey } from "@bookmyseat/web-core/client";
import { CheckoutPanel, type Held } from "@/components/SeatPicker";

const FEE_GST_BPS = 1800;
const DAYS_AHEAD = 7;

type Props = {
  slug: string;
  mode: ReservationMode;
  maxParty: number;
  initialParty: number;
  freeCancelMinutes: number;
};

/** "Today", "Tomorrow", then "Sat 27". Dates are IST days. */
function dayChip(date: string, i: number) {
  if (i === 0) return "Today";
  if (i === 1) return "Tomorrow";
  const d = new Date(`${date}T12:00:00+05:30`);
  return new Intl.DateTimeFormat("en-IN", { timeZone: "Asia/Kolkata", weekday: "short", day: "numeric" }).format(d);
}

/** Date chips → party size → slot chips → special request → reserve (free) or hold + pay (deposit). */
export function TableBooker({ slug, mode, maxParty, initialParty, freeCancelMinutes }: Props) {
  const router = useRouter();
  const days = Array.from({ length: DAYS_AHEAD }, (_, i) => istToday(i));
  const [date, setDate] = useState(days[0] ?? istToday());
  const [party, setParty] = useState(Math.min(Math.max(initialParty, 1), maxParty));
  const [data, setData] = useState<PublicSlots | null>(null);
  const [loading, setLoading] = useState(true);
  const [slotId, setSlotId] = useState<string | null>(null);
  const [request, setRequest] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [held, setHeld] = useState<Held | null>(null);
  const key = useRef<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    const { data: d } = await browserApi.GET("/api/v1/restaurants/{slug}/slots", {
      params: { path: { slug }, query: { date, party } },
    });
    setData(d ?? null);
    setLoading(false);
  }, [slug, date, party]);

  useEffect(() => {
    setSlotId(null);
    key.current = null;
    load();
  }, [load]);

  const slot = data?.slots.find((s) => s.id === slotId) ?? null;
  const deposit = data?.deposit ?? null;
  const feeGst = deposit ? Math.round((deposit.fee_paise * FEE_GST_BPS) / 10000) : 0;

  async function reserve() {
    if (!slot) return;
    setError(null);
    setBusy(true);
    key.current ??= newIdempotencyKey();
    const { data: out, error: err, response } = await browserApi.POST("/api/v1/restaurant-slots/{slotId}/reservations", {
      params: { path: { slotId: slot.id }, header: { "Idempotency-Key": key.current } },
      body: { party_size: party, special_request: request.trim() || undefined },
    });
    setBusy(false);
    if (response.status === 401) {
      router.push(`/login?next=${encodeURIComponent(`/restaurants/${slug}?party=${party}`)}`);
      return;
    }
    key.current = null;
    if (!out) {
      setError(apiErrorMessage(err));
      load();
      return;
    }
    if (!out.checkout) {
      router.push(`/bookings/${out.booking.id}`);
      return;
    }
    setHeld({ booking: out.booking, checkout: out.checkout });
  }

  async function release() {
    if (!held) return;
    await browserApi.POST("/api/v1/bookings/{bookingId}/release", { params: { path: { bookingId: held.booking.id } } });
    setHeld(null);
    load();
  }

  if (held) {
    return <CheckoutPanel held={held} onRelease={release} onDone={(id) => router.push(`/bookings/${id}`)} changeLabel="Change table" />;
  }

  const chip = (active: boolean) =>
    `rounded-full border px-3 py-1.5 text-sm transition ${active ? "border-ink bg-ink text-surface" : "border-line bg-surface text-ink hover:border-ink"}`;

  return (
    <div className="space-y-5 rounded-card border border-line bg-surface p-5 shadow-card">
      <h2 className="text-lg font-semibold">Book a table</h2>

      <div className="flex flex-wrap gap-2" role="group" aria-label="Date">
        {days.map((d, i) => (
          <button key={d} type="button" onClick={() => setDate(d)} aria-pressed={date === d} className={chip(date === d)}>
            {dayChip(d, i)}
          </button>
        ))}
      </div>

      <label className="flex items-center gap-3 text-sm">
        <span className="text-muted">Guests</span>
        <select
          value={party}
          onChange={(e) => setParty(Number(e.target.value))}
          className="rounded-btn border border-line bg-surface px-3 py-1.5"
        >
          {Array.from({ length: maxParty }, (_, i) => i + 1).map((n) => (
            <option key={n} value={n}>{n}</option>
          ))}
        </select>
      </label>

      <div>
        <p className="text-sm text-muted">Pick a time</p>
        {loading && !data ? (
          <p className="mt-2 text-sm text-muted">Loading times…</p>
        ) : !data || data.slots.length === 0 ? (
          <p className="mt-2 text-sm text-muted">No tables left to book on this day. Try another date.</p>
        ) : (
          <div className="mt-2 flex flex-wrap gap-2" role="group" aria-label="Time">
            {data.slots.map((s) => (
              <button
                key={s.id}
                type="button"
                disabled={!s.available}
                onClick={() => setSlotId(s.id)}
                aria-pressed={slotId === s.id}
                title={s.available ? s.offer_text ?? undefined : "No room for your party"}
                className={`${chip(slotId === s.id)} disabled:cursor-not-allowed disabled:opacity-40`}
              >
                {formatShowTime(s.starts_at)}
                {s.offer_text && s.available && <span className="ml-1 text-accent">•</span>}
              </button>
            ))}
          </div>
        )}
        {slot?.offer_text && <p className="mt-2 text-sm font-medium text-accent">Offer: {slot.offer_text}</p>}
      </div>

      <label className="block text-sm">
        <span className="text-muted">Special request (optional)</span>
        <input
          value={request}
          onChange={(e) => setRequest(e.target.value)}
          maxLength={200}
          placeholder="Birthday, high chair, window seat…"
          className="mt-1 w-full rounded-btn border border-line bg-surface px-3 py-2"
        />
      </label>

      {mode === "deposit" && deposit ? (
        <div className="rounded-btn bg-bg p-3 text-sm">
          <p>
            Deposit <span className="font-medium">{formatPaise(deposit.amount_paise)}</span> for {party}{" "}
            {party === 1 ? "guest" : "guests"} (GST included), deducted from your bill at the restaurant.
          </p>
          <p className="text-xs text-muted">
            Plus convenience fee {formatPaise(deposit.fee_paise)} + GST {formatPaise(feeGst)}. Refunds follow the cancellation policy below.
          </p>
        </div>
      ) : (
        <p className="rounded-btn bg-bg p-3 text-sm">
          Free reservation: no payment. Cancel free up to {minutesLabel(freeCancelMinutes)} before.
          Please cancel if your plans change: three no-shows in 90 days pauses free reservations.
        </p>
      )}

      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      <button
        type="button"
        onClick={reserve}
        disabled={!slot || busy}
        className="w-full rounded-btn bg-primary py-3 font-medium text-primary-fg hover:bg-primary-hover disabled:opacity-50"
      >
        {busy
          ? "Reserving…"
          : !slot
            ? "Pick a time"
            : mode === "deposit" && deposit
              ? `Reserve at ${formatShowTime(slot.starts_at)} · pay ${formatPaise(deposit.amount_paise + deposit.fee_paise + feeGst)}`
              : `Reserve at ${formatShowTime(slot.starts_at)}`}
      </button>
    </div>
  );
}
