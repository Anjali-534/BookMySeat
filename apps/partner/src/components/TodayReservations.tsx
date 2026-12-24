"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import {
  apiErrorMessage,
  formatShowTime,
  istToday,
  RESERVATION_STATUS_LABELS,
  tableLabel,
  type PartnerReservation,
  type ReservationDay,
  type ReservationSlot,
} from "@bookmyseat/types";
import { browserApi, newIdempotencyKey } from "@bookmyseat/web-core/client";
import { netErrBody } from "@/components/InventoryForms";

/** The view polls the API every 10 seconds (the API also says so in poll_seconds). */
const POLL_MS = 10_000;

const STATUS_CLS: Record<PartnerReservation["status"], string> = {
  booked: "bg-bg text-muted",
  arrived: "bg-primary/10 text-primary",
  seated: "bg-success/10 text-success",
  no_show: "bg-danger/10 text-danger",
};

/**
 * The partner's "Today" reservations, grouped by slot. Updates live by
 * polling every 10 seconds while the tab is visible; reservations confirmed
 * since this user last marked the list seen carry a "New" badge.
 */
export function TodayReservations({ partnerId, restaurantId, canManage }: { partnerId: string; restaurantId: string; canManage: boolean }) {
  const [date, setDate] = useState(istToday());
  const [day, setDay] = useState<ReservationDay | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [rowError, setRowError] = useState<Record<string, string>>({});
  const [busyId, setBusyId] = useState<string | null>(null);
  const [updatedAt, setUpdatedAt] = useState<Date | null>(null);
  const dateRef = useRef(date);
  useEffect(() => {
    dateRef.current = date;
  }, [date]);

  const load = useCallback(async () => {
    const d = dateRef.current;
    const { data, error: err } = await browserApi
      .GET("/api/v1/partner/{partnerId}/restaurants/{restaurantId}/reservations", {
        params: { path: { partnerId, restaurantId }, query: { date: d } },
      })
      .catch(() => ({ data: undefined, error: netErrBody }));
    if (d !== dateRef.current) return; // the date changed while loading
    if (!data) return setError(apiErrorMessage(err, "Couldn't load reservations"));
    setError(null);
    setDay(data);
    setUpdatedAt(new Date());
  }, [partnerId, restaurantId]);

  useEffect(() => {
    void load();
    const t = setInterval(() => {
      if (document.visibilityState === "visible") void load();
    }, POLL_MS);
    const onVisible = () => document.visibilityState === "visible" && void load();
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearInterval(t);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [load, date]);

  async function markSeen() {
    await browserApi
      .POST("/api/v1/partner/{partnerId}/restaurants/{restaurantId}/reservations/seen", { params: { path: { partnerId, restaurantId } } })
      .catch(() => undefined);
    void load();
  }

  async function setStatus(r: PartnerReservation, status: "arrived" | "seated" | "no_show" | "booked") {
    setBusyId(r.booking_id);
    setRowError((e) => ({ ...e, [r.booking_id]: "" }));
    const { data, error: err } = await browserApi
      .POST("/api/v1/partner/{partnerId}/reservations/{bookingId}/status", {
        params: { path: { partnerId, bookingId: r.booking_id } },
        body: { status },
      })
      .catch(() => ({ data: undefined, error: netErrBody }));
    setBusyId(null);
    if (!data) setRowError((e) => ({ ...e, [r.booking_id]: apiErrorMessage(err) }));
    void load();
  }

  async function toggleBlock(s: ReservationSlot) {
    setBusyId(s.id);
    await browserApi
      .PUT("/api/v1/partner/{partnerId}/restaurant-slots/{slotId}", { params: { path: { partnerId, slotId: s.id } }, body: { blocked: !s.blocked } })
      .catch(() => undefined);
    setBusyId(null);
    void load();
  }

  async function cancelSlot(s: ReservationSlot) {
    const reason = window.prompt(
      `Cancel the ${formatShowTime(s.starts_at)} slot? Every reservation in it is cancelled and deposits are refunded in full. Reason for guests:`,
    );
    if (!reason || reason.trim().length < 3) return;
    setBusyId(s.id);
    const { error: err, response } = await browserApi
      .POST("/api/v1/partner/{partnerId}/restaurant-slots/{slotId}/cancel", {
        params: { path: { partnerId, slotId: s.id }, header: { "Idempotency-Key": newIdempotencyKey() } },
        body: { reason: reason.trim() },
      })
      .catch(() => ({ error: netErrBody, response: undefined }));
    setBusyId(null);
    if (response?.status !== 202) setError(apiErrorMessage(err));
    void load();
  }

  const slots = day?.slots.filter((s) => s.reservations.length > 0 || s.status === "scheduled") ?? [];
  const covers = day?.covers ?? {};
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <input type="date" aria-label="Day" value={date} onChange={(e) => setDate(e.target.value)} className="rounded-btn border border-line bg-surface px-3 py-1.5 text-sm" />
        {date !== istToday() && (
          <button type="button" onClick={() => setDate(istToday())} className="text-sm text-primary">Today</button>
        )}
        {day && day.new_count > 0 && (
          <span className="flex items-center gap-2">
            <span className="rounded-full bg-primary px-2.5 py-0.5 text-xs font-semibold text-primary-fg" aria-live="polite">
              {day.new_count} new
            </span>
            <button type="button" onClick={markSeen} className="text-sm text-primary">Mark as seen</button>
          </span>
        )}
        <span className="ml-auto text-xs text-muted">
          Updates every {Math.round(POLL_MS / 1000)} s{updatedAt ? ` · last ${updatedAt.toLocaleTimeString("en-IN", { timeStyle: "medium" })}` : ""}
        </span>
      </div>
      {day && (
        <p className="text-sm text-muted">
          Covers: {covers.booked ?? 0} expected · {covers.arrived ?? 0} arrived · {covers.seated ?? 0} seated · {covers.no_show ?? 0} no-show
        </p>
      )}
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      {day && slots.length === 0 && (
        <p className="rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">No slots on this day.</p>
      )}
      <ul className="space-y-3">
        {slots.map((s) => {
          const booked = s.covers_booked + s.covers_reserved;
          return (
            <li key={s.id} className="rounded-card border border-line bg-surface shadow-card">
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-2.5">
                <span className="font-semibold">
                  {formatShowTime(s.starts_at)}
                  <span className="ml-2 text-sm font-normal text-muted">
                    {booked}/{s.covers_total} covers · {s.covers_left} left
                    {s.offer_text ? ` · ${s.offer_text}` : ""}
                  </span>
                </span>
                <span className="flex items-center gap-2 text-xs">
                  {s.status !== "scheduled" && <span className="rounded-full bg-bg px-2 py-0.5 text-muted">{s.status}</span>}
                  {s.retired && <span className="rounded-full bg-bg px-2 py-0.5 text-muted" title="No longer in your rules; kept for its reservations">Old slot</span>}
                  {s.blocked && <span className="rounded-full bg-warning/10 px-2 py-0.5 text-warning">Blocked</span>}
                  {canManage && s.status === "scheduled" && (
                    <>
                      <button type="button" disabled={busyId === s.id} onClick={() => toggleBlock(s)} className="text-primary disabled:opacity-50">
                        {s.blocked ? "Unblock" : "Block"}
                      </button>
                      <button type="button" disabled={busyId === s.id} onClick={() => cancelSlot(s)} className="text-danger disabled:opacity-50">
                        Cancel slot
                      </button>
                    </>
                  )}
                </span>
              </div>
              {s.reservations.length === 0 ? (
                <p className="px-4 py-3 text-sm text-muted">No reservations.</p>
              ) : (
                <ul className="divide-y divide-line">
                  {s.reservations.map((r) => (
                    <ReservationRow key={r.booking_id} r={r} busy={busyId === r.booking_id} error={rowError[r.booking_id]} onStatus={setStatus} />
                  ))}
                </ul>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function ReservationRow({
  r,
  busy,
  error,
  onStatus,
}: {
  r: PartnerReservation;
  busy: boolean;
  error?: string;
  onStatus: (r: PartnerReservation, s: "arrived" | "seated" | "no_show" | "booked") => void;
}) {
  const cancelled = r.booking_status === "cancelled";
  const btn = "rounded-btn border border-line px-2.5 py-1 text-xs font-medium hover:bg-bg disabled:opacity-50";
  return (
    <li className={`px-4 py-3 ${cancelled ? "opacity-60" : ""}`}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span>
          <span className="font-medium">
            {tableLabel(r.party_size)} · {r.guest_name}
          </span>
          <span className="ml-2 font-mono text-xs text-muted">{r.code}</span>
          <span className="ml-2 text-xs text-muted">phone ··{r.phone_last4}</span>
          {r.new && !cancelled && <span className="ml-2 rounded-full bg-primary px-2 py-0.5 text-[11px] font-semibold text-primary-fg">New</span>}
        </span>
        <span className="flex flex-wrap items-center gap-1.5">
          {cancelled ? (
            <span className="rounded-full bg-bg px-2 py-0.5 text-xs text-muted">Cancelled</span>
          ) : (
            <>
              <span className={`rounded-full px-2 py-0.5 text-xs font-medium ${STATUS_CLS[r.status]}`}>{RESERVATION_STATUS_LABELS[r.status]}</span>
              {(r.status === "booked" || r.status === "no_show") && (
                <button type="button" disabled={busy} onClick={() => onStatus(r, "arrived")} className={btn}>Arrived</button>
              )}
              {r.status !== "seated" && (
                <button type="button" disabled={busy} onClick={() => onStatus(r, "seated")} className={btn}>Seated</button>
              )}
              {r.status === "booked" && (
                <button type="button" disabled={busy} onClick={() => onStatus(r, "no_show")} className={`${btn} text-danger`}>No-show</button>
              )}
              {r.status === "no_show" && (
                <button type="button" disabled={busy} onClick={() => onStatus(r, "booked")} className={btn}>Undo no-show</button>
              )}
            </>
          )}
        </span>
      </div>
      {r.special_request && <p className="mt-1 text-sm">Request: {r.special_request}</p>}
      {r.mode === "deposit" && !cancelled && <p className="mt-1 text-sm font-medium text-ink">{r.money_note}</p>}
      {cancelled && r.cancel_reason && <p className="mt-1 text-xs text-muted">Reason: {r.cancel_reason.replaceAll("_", " ")}</p>}
      {error && <p role="alert" className="mt-1 text-xs text-danger">{error}</p>}
    </li>
  );
}
