"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { apiErrorMessage, formatPaise, type TravelFeeSetting } from "@bookmyseat/types";
import { browserApi } from "@bookmyseat/web-core/client";

const input = "w-full rounded-btn border border-line bg-surface px-3 py-2 text-sm outline-none focus:border-primary";
const netErr = { error: { code: "network", message: "Network error. Try again." } };
const okBtn = "rounded-btn bg-success px-3 py-1.5 text-sm font-medium text-white disabled:opacity-50";
const noBtn = "rounded-btn border border-danger px-3 py-1.5 text-sm font-medium text-danger disabled:opacity-50";
const primaryBtn = "rounded-btn bg-primary px-3 py-1.5 text-sm font-medium text-primary-fg disabled:opacity-50";

function useAction() {
  const router = useRouter();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function run(fn: () => Promise<{ data?: unknown; error?: unknown; response?: Response }>) {
    setBusy(true);
    setError(null);
    const res = await fn().catch(() => ({ data: undefined, error: netErr, response: undefined }));
    setBusy(false);
    if (!(res.data !== undefined || (res.response?.ok ?? false))) {
      setError(apiErrorMessage(res.error));
      return false;
    }
    router.refresh();
    return true;
  }
  return { busy, error, run };
}

/** Rupees typed by a person → integer paise (null when not a valid amount). */
function toPaise(s: string): number | null {
  if (!/^\d+(\.\d{1,2})?$/.test(s.trim())) return null;
  return Math.round(Number(s.trim()) * 100);
}

/**
 * Settle an order waiting for a ticket: confirm it with the supplier's ticket
 * number (checked at the supplier first) or refund the customer in full. A note is required.
 */
export function ResolveOrder({ orderId }: { orderId: string }) {
  const { busy, error, run } = useAction();
  const [ticketRef, setTicketRef] = useState("");
  const [pnr, setPnr] = useState("");
  const [note, setNote] = useState("");
  const resolve = (action: "confirm" | "refund") =>
    run(() =>
      browserApi.POST("/api/v1/admin/travel/orders/{orderId}/resolve", {
        params: { path: { orderId } },
        body: { action, note: note.trim(), ...(action === "confirm" ? { ticket_ref: ticketRef.trim(), pnr: pnr.trim() || undefined } : {}) },
      }),
    );
  const noteOk = note.trim().length >= 3;
  return (
    <div className="space-y-3 rounded-card border border-warning/40 bg-warning/5 p-4">
      <h2 className="font-medium">Resolve</h2>
      <p className="text-xs text-muted">
        Check the supplier&apos;s portal first. Confirm only with the supplier&apos;s ticket number; refund returns everything, including the convenience fee.
      </p>
      <div className="grid gap-2 sm:grid-cols-2">
        <input placeholder="Supplier ticket number (to confirm)" value={ticketRef} onChange={(e) => setTicketRef(e.target.value)} className={input} />
        <input placeholder="Operator / airline PNR (optional)" value={pnr} onChange={(e) => setPnr(e.target.value)} className={input} />
      </div>
      <textarea placeholder="Note for the audit log (required)" value={note} onChange={(e) => setNote(e.target.value)} maxLength={500} rows={2} className={input} />
      <div className="flex flex-wrap gap-2">
        <button disabled={busy || !noteOk || !ticketRef.trim()} onClick={() => resolve("confirm")} className={okBtn}>Confirm ticket</button>
        <button disabled={busy || !noteOk} onClick={() => resolve("refund")} className={noBtn}>Refund in full</button>
      </div>
      {error && <p className="text-sm text-danger">{error}</p>}
    </div>
  );
}

/** Ask the supplier for the order's status now; a definite answer settles it. */
export function RecheckOrder({ orderId }: { orderId: string }) {
  const { busy, error, run } = useAction();
  return (
    <span className="flex items-center gap-2">
      <button disabled={busy} onClick={() => run(() => browserApi.POST("/api/v1/admin/travel/orders/{orderId}/recheck", { params: { path: { orderId } } }))} className={primaryBtn}>
        {busy ? "Asking the supplier…" : "Recheck with supplier"}
      </button>
      {error && <span className="text-sm text-danger">{error}</span>}
    </span>
  );
}

/** Record a top-up already paid to the supplier (this does not move money). */
export function TopUpForm({ vertical }: { vertical: "bus" | "flight" }) {
  const { busy, error, run } = useAction();
  const [amount, setAmount] = useState("");
  const [note, setNote] = useState("");
  const paise = toPaise(amount);
  return (
    <div className="space-y-2 rounded-card border border-line bg-surface p-4 shadow-card">
      <h2 className="font-medium">Record a top-up</h2>
      <p className="text-xs text-muted">Record money you&apos;ve already sent to the supplier&apos;s wallet. This page doesn&apos;t move any money.</p>
      <div className="flex flex-wrap gap-2">
        <input placeholder="Amount in ₹" value={amount} onChange={(e) => setAmount(e.target.value)} inputMode="decimal" className={`${input} max-w-[10rem]`} />
        <input placeholder="Note (bank reference etc.)" value={note} onChange={(e) => setNote(e.target.value)} maxLength={200} className={`${input} max-w-sm`} />
        <button
          disabled={busy || paise === null || paise < 100 || note.trim().length < 3}
          onClick={async () => {
            if (paise === null) return;
            if (await run(() => browserApi.POST("/api/v1/admin/travel/wallet/topups", { body: { vertical, amount_paise: paise, note: note.trim() } }))) {
              setAmount("");
              setNote("");
            }
          }}
          className={primaryBtn}
        >
          Record {paise ? formatPaise(paise) : ""}
        </button>
      </div>
      {error && <p className="text-sm text-danger">{error}</p>}
    </div>
  );
}

/** One vertical's convenience fee: per booking or per traveller, 18% GST added on top. */
export function FeeForm({ fee, gstBps }: { fee: TravelFeeSetting; gstBps: number }) {
  const { busy, error, run } = useAction();
  const [mode, setMode] = useState(fee.fee_mode);
  const [amount, setAmount] = useState(String(fee.amount_paise / 100));
  const paise = toPaise(amount);
  const changed = mode !== fee.fee_mode || paise !== fee.amount_paise;
  return (
    <div className="space-y-3 rounded-card border border-line bg-surface p-4 shadow-card">
      <h2 className="font-medium capitalize">{fee.vertical}</h2>
      <div className="flex flex-wrap items-center gap-3 text-sm">
        <label className="flex items-center gap-1">
          <input type="radio" checked={mode === "per_booking"} onChange={() => setMode("per_booking")} /> Per booking
        </label>
        <label className="flex items-center gap-1">
          <input type="radio" checked={mode === "per_pax"} onChange={() => setMode("per_pax")} /> Per traveller
        </label>
        <input value={amount} onChange={(e) => setAmount(e.target.value)} inputMode="decimal" className={`${input} max-w-[8rem]`} aria-label="Fee in rupees" />
        <span className="text-muted">
          ₹ + {gstBps / 100}% GST
          {paise !== null && ` = ${formatPaise(paise + Math.floor((paise * gstBps + 5000) / 10000))}${mode === "per_pax" ? " per traveller" : " per booking"}`}
        </span>
      </div>
      <div className="flex items-center gap-3">
        <button
          disabled={busy || !changed || paise === null || paise > 100000}
          onClick={() => paise !== null && run(() => browserApi.PUT("/api/v1/admin/travel/fees/{vertical}", { params: { path: { vertical: fee.vertical } }, body: { fee_mode: mode, amount_paise: paise } }))}
          className={primaryBtn}
        >
          Save
        </button>
        {paise !== null && paise > 100000 && <span className="text-sm text-danger">At most ₹1,000</span>}
        {error && <span className="text-sm text-danger">{error}</span>}
      </div>
      <p className="text-xs text-muted">New bookings use the new fee straight away; existing bookings keep theirs.</p>
    </div>
  );
}

/** Run reconciliation now (the worker also runs it hourly). */
export function ReconcileButton() {
  const { busy, error, run } = useAction();
  return (
    <span className="flex items-center gap-2">
      <button disabled={busy} onClick={() => run(() => browserApi.POST("/api/v1/admin/travel/reconcile"))} className={primaryBtn}>
        {busy ? "Reconciling…" : "Run now"}
      </button>
      {error && <span className="text-sm text-danger">{error}</span>}
    </span>
  );
}
