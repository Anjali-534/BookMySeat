"use client";

import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import type { IScannerControls } from "@zxing/browser";
import {
  apiErrorMessage,
  formatShowDate,
  formatShowTime,
  RESERVATION_STATUS_LABELS,
  tableLabel,
  type AdmissionCount,
  type ReservationStatus,
  type ScanResult,
} from "@bookmyseat/types";
import { browserApi } from "@bookmyseat/web-core/client";

type Venue = { id: string; name: string };
type Shown = {
  result: ScanResult | "error";
  message: string;
  detail?: string;
  // Typed code, step 1: the seats a Confirm will admit.
  pending?: { code: string; ticketIds: string[] };
  // Restaurant tables: the party and its Arrived / Seated / No-show status.
  reservation?: { bookingId: string; party: number; status: ReservationStatus; request: string };
};

const STYLE: Record<Shown["result"], { box: string; icon: string; title: string }> = {
  valid: { box: "bg-success text-white", icon: "✓", title: "Valid" },
  already_used: { box: "bg-warning text-white", icon: "!", title: "Already used" },
  invalid: { box: "bg-danger text-white", icon: "✗", title: "Invalid ticket" },
  wrong_venue: { box: "bg-danger text-white", icon: "✗", title: "Wrong venue" },
  wrong_show_date: { box: "bg-danger text-white", icon: "✗", title: "Wrong show date" },
  confirm: { box: "bg-primary text-primary-fg", icon: "?", title: "Confirm admission" },
  error: { box: "bg-ink text-white", icon: "?", title: "Couldn't check" },
};

/**
 * Gate check-in: camera QR scanning (@zxing/browser) with manual code entry
 * as a fallback. A QR is one seat and is admitted in one tap: the server
 * verifies its Ed25519 signature and admits it with an atomic update, so two
 * gates can't admit the same seat. A typed booking code first shows the seats
 * it would admit ("Admit 3 · A1, A2, A3"); only Confirm admits them.
 */
export function CheckinForm({ partnerId, venues }: { partnerId: string; venues: Venue[] }) {
  const [venueId, setVenueId] = useState<string>("");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [shown, setShown] = useState<Shown | null>(null);
  const [camera, setCamera] = useState<"off" | "starting" | "on" | "error">("off");
  const [cameraError, setCameraError] = useState<string | null>(null);
  const videoRef = useRef<HTMLVideoElement>(null);
  const controls = useRef<IScannerControls | null>(null);
  const last = useRef<{ text: string; at: number }>({ text: "", at: 0 });
  const inFlight = useRef(false);
  const inputRef = useRef<HTMLInputElement>(null);
  const storageKey = `gate-venue:${partnerId}`;

  // Remember this device's gate venue.
  useEffect(() => {
    try {
      const v = localStorage.getItem(storageKey);
      if (v && venues.some((x) => x.id === v)) setVenueId(v);
    } catch {
      /* storage unavailable */
    }
  }, [storageKey, venues]);

  function chooseVenue(v: string) {
    setVenueId(v);
    try {
      if (v) localStorage.setItem(storageKey, v);
      else localStorage.removeItem(storageKey);
    } catch {
      /* ignore */
    }
  }

  // Gate counter: admitted / total for today's shows and sessions at this venue.
  const [stats, setStats] = useState<AdmissionCount[] | null>(null);
  const loadStats = useCallback(async () => {
    if (!venueId) return setStats(null);
    const { data } = await browserApi
      .GET("/api/v1/partner/{partnerId}/checkin/stats", { params: { path: { partnerId }, query: { venue_id: venueId } } })
      .catch(() => ({ data: undefined }));
    if (data) setStats(data.sessions);
  }, [partnerId, venueId]);
  useEffect(() => {
    loadStats();
    const t = setInterval(loadStats, 15_000);
    return () => clearInterval(t);
  }, [loadStats]);

  const check = useCallback(
    async (value: string, ticketIds?: string[]) => {
      if (!value.trim() || inFlight.current) return;
      inFlight.current = true;
      setBusy(true);
      const { data, error } = await browserApi
        .POST("/api/v1/partner/{partnerId}/checkin", {
          params: { path: { partnerId } },
          body: { code: value.trim(), venue_id: venueId || undefined, ticket_ids: ticketIds },
        })
        .catch(() => ({ data: undefined, error: { error: { code: "network", message: "Network error. Try again." } } }));
      inFlight.current = false;
      setBusy(false);
      if (!data) {
        setShown({ result: "error", message: apiErrorMessage(error) });
        return;
      }
      const b = data.booking;
      const detail = b
        ? [b.title ?? b.movie_title, b.screen_name, b.seats ? (b.vertical === "movie" ? `Seats ${b.seats}` : b.seats) : "", b.starts_at ? `${formatShowDate(b.starts_at)} ${formatShowTime(b.starts_at)}` : ""]
            .filter(Boolean)
            .join(" · ")
        : undefined;
      const pending =
        data.result === "confirm" && data.tickets?.length
          ? { code: value.trim(), ticketIds: data.tickets.map((t) => t.ticket_id) }
          : undefined;
      const res = b?.reservation;
      const reservation = res
        ? { bookingId: res.booking_id, party: res.party_size, status: res.status, request: res.special_request }
        : undefined;
      setShown({ result: data.result, message: data.message, detail, pending, reservation });
      if (data.result === "valid") loadStats();
      if (data.result !== "confirm" && typeof navigator !== "undefined" && "vibrate" in navigator)
        navigator.vibrate(data.result === "valid" ? 80 : [60, 60, 60]);
    },
    [partnerId, venueId, loadStats],
  );
  // The camera callback is created once per start; read the latest check()
  // through a ref so a venue change while scanning takes effect immediately.
  const checkRef = useRef(check);
  useEffect(() => {
    checkRef.current = check;
  }, [check]);

  // ---------- camera ----------

  const stopCamera = useCallback(() => {
    controls.current?.stop();
    controls.current = null;
    setCamera("off");
  }, []);

  async function startCamera() {
    setCameraError(null);
    setCamera("starting");
    try {
      const { BrowserQRCodeReader } = await import("@zxing/browser");
      const reader = new BrowserQRCodeReader(undefined, { delayBetweenScanAttempts: 150, delayBetweenScanSuccess: 600 });
      controls.current = await reader.decodeFromConstraints(
        { video: { facingMode: { ideal: "environment" } }, audio: false },
        videoRef.current ?? undefined,
        (result) => {
          if (!result) return;
          const text = result.getText();
          const now = Date.now();
          // The same QR stays in front of the camera: check it once per 4 s.
          if (text === last.current.text && now - last.current.at < 4000) return;
          last.current = { text, at: now };
          void checkRef.current(text);
        },
      );
      setCamera("on");
    } catch (e) {
      setCamera("error");
      const name = (e as { name?: string })?.name;
      setCameraError(
        name === "NotAllowedError"
          ? "Camera permission was denied. Allow it in the browser's site settings, or type the code below."
          : name === "NotFoundError"
            ? "No camera found on this device. Type the code below."
            : "Couldn't start the camera (it needs https or localhost). Type the code below.",
      );
    }
  }

  useEffect(() => () => controls.current?.stop(), []);

  async function submit(e: FormEvent) {
    e.preventDefault();
    await check(code);
    setCode("");
    inputRef.current?.focus();
  }

  // Tables: seat the party (or mark a no-show) right from the scan result.
  const [resBusy, setResBusy] = useState(false);
  const [resError, setResError] = useState<string | null>(null);
  async function setReservation(status: "seated" | "no_show") {
    const r = shown?.reservation;
    if (!r) return;
    setResBusy(true);
    setResError(null);
    const { data, error } = await browserApi
      .POST("/api/v1/partner/{partnerId}/reservations/{bookingId}/status", {
        params: { path: { partnerId, bookingId: r.bookingId } },
        body: { status },
      })
      .catch(() => ({ data: undefined, error: { error: { code: "network", message: "Network error. Try again." } } }));
    setResBusy(false);
    if (!data) return setResError(apiErrorMessage(error));
    setShown((sh) => (sh?.reservation ? { ...sh, reservation: { ...sh.reservation, status } } : sh));
    loadStats();
  }

  const s = shown ? STYLE[shown.result] : null;
  return (
    <div className="grid max-w-4xl gap-6 md:grid-cols-2">
      <div className="space-y-4">
        <label className="block text-sm font-medium">
          This gate is at
          <select value={venueId} onChange={(e) => chooseVenue(e.target.value)} className="mt-1.5 w-full rounded-btn border border-line bg-surface px-3 py-2">
            <option value="">Any of my venues</option>
            {venues.map((v) => (
              <option key={v.id} value={v.id}>{v.name}</option>
            ))}
          </select>
          <span className="mt-1 block text-xs font-normal text-muted">Tickets for your other venues will show “Wrong venue”.</span>
        </label>
        {stats && (
          <div className="rounded-card border border-line bg-surface p-3 shadow-card" aria-live="polite">
            <p className="text-xs font-medium uppercase tracking-wide text-muted">Admitted today</p>
            {stats.length === 0 ? (
              <p className="mt-1 text-sm text-muted">Nothing scheduled here today.</p>
            ) : (
              <ul className="mt-1 space-y-1">
                {stats.map((x) => (
                  <li key={x.target_id} className="flex items-center justify-between gap-2 text-sm">
                    <span className="truncate">
                      {formatShowTime(x.starts_at)} · {x.title}
                      {x.hall_name ? ` · ${x.hall_name}` : ""}
                    </span>
                    <span className="font-semibold tabular-nums">
                      {x.admitted}/{x.total}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}

        <div className="overflow-hidden rounded-card border border-line bg-ink">
          <video ref={videoRef} muted playsInline className={`aspect-square w-full object-cover ${camera === "on" ? "" : "hidden"}`} />
          {camera !== "on" && (
            <div className="flex aspect-square items-center justify-center p-6 text-center text-sm text-white/80">
              {camera === "starting" ? "Starting camera…" : cameraError ?? "Camera is off"}
            </div>
          )}
        </div>
        {camera === "on" ? (
          <button type="button" onClick={stopCamera} className="w-full rounded-btn border border-line bg-surface py-2.5 font-medium">
            Stop camera
          </button>
        ) : (
          <button type="button" onClick={startCamera} disabled={camera === "starting"} className="w-full rounded-btn bg-primary py-2.5 font-medium text-primary-fg disabled:opacity-60">
            Scan QR with camera
          </button>
        )}

        <form onSubmit={submit} className="space-y-2 rounded-card border border-line bg-surface p-4 shadow-card">
          <label className="block text-sm font-medium">
            Or type the booking code
            <input
              ref={inputRef}
              autoComplete="off"
              value={code}
              onChange={(e) => setCode(e.target.value.toUpperCase())}
              placeholder="BKS…"
              className="mt-1.5 w-full rounded-btn border border-line px-3 py-2.5 font-mono text-lg tracking-widest outline-none focus:border-primary"
            />
          </label>
          <button disabled={busy || !code.trim()} className="w-full rounded-btn border border-primary py-2 font-medium text-primary disabled:opacity-50">
            {busy ? "Checking…" : "Check in"}
          </button>
        </form>
      </div>

      <div aria-live="assertive">
        {shown && s ? (
          <div role="status" className={`flex min-h-64 flex-col items-center justify-center rounded-card p-8 text-center ${s.box}`}>
            <span className="text-6xl font-bold leading-none" aria-hidden>{s.icon}</span>
            <p className="mt-3 text-2xl font-bold">{s.title}</p>
            <p className="mt-1 text-lg">{shown.message}</p>
            {shown.detail && <p className="mt-3 text-sm opacity-90">{shown.detail}</p>}
            {shown.reservation && !shown.pending && (
              <div className="mt-4 w-full max-w-xs space-y-2">
                <p className="text-sm font-medium">
                  {tableLabel(shown.reservation.party)} · {RESERVATION_STATUS_LABELS[shown.reservation.status]}
                  {shown.reservation.request ? ` · “${shown.reservation.request}”` : ""}
                </p>
                <div className="flex gap-3">
                  {shown.reservation.status !== "seated" && (
                    <button type="button" disabled={resBusy} onClick={() => setReservation("seated")} className="flex-1 rounded-btn bg-white py-2.5 font-semibold text-ink disabled:opacity-60">
                      Seated
                    </button>
                  )}
                  {shown.reservation.status === "booked" && (
                    <button type="button" disabled={resBusy} onClick={() => setReservation("no_show")} className="flex-1 rounded-btn border border-white/60 py-2.5 font-medium disabled:opacity-60">
                      No-show
                    </button>
                  )}
                </div>
                {resError && <p role="alert" className="text-sm">{resError}</p>}
              </div>
            )}
            {shown.pending && (
              <div className="mt-5 flex w-full max-w-xs gap-3">
                <button
                  type="button"
                  onClick={() => setShown(null)}
                  disabled={busy}
                  className="flex-1 rounded-btn border border-white/60 py-2.5 font-medium disabled:opacity-60"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  autoFocus
                  onClick={() => shown.pending && check(shown.pending.code, shown.pending.ticketIds)}
                  disabled={busy}
                  className="flex-1 rounded-btn bg-white py-2.5 font-semibold text-ink disabled:opacity-60"
                >
                  {busy ? "Admitting…" : "Confirm"}
                </button>
              </div>
            )}
          </div>
        ) : (
          <div className="flex min-h-64 items-center justify-center rounded-card border border-dashed border-line p-8 text-center text-sm text-muted">
            Scan a ticket QR or type a code. The result shows here.
          </div>
        )}
      </div>
    </div>
  );
}
