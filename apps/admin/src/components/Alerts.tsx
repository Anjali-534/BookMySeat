"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { apiErrorMessage } from "@bookmyseat/types";
import { browserApi } from "@bookmyseat/web-core/client";

/** Nav link with the number of open alerts (refreshed every 30 s and on navigation). */
export function AlertsNavLink() {
  const pathname = usePathname();
  const [open, setOpen] = useState(0);
  useEffect(() => {
    let live = true;
    const load = () =>
      browserApi
        .GET("/api/v1/admin/alerts/count")
        .then((r) => {
          if (live && r.data) setOpen(r.data.open);
        })
        .catch(() => {}); // keep the last count; the next poll retries
    void load();
    const t = setInterval(load, 30_000);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [pathname]);
  return (
    <Link href="/dashboard/alerts" className="flex items-center justify-between gap-2 whitespace-nowrap rounded-btn px-3 py-2 text-primary-fg/80 hover:bg-white/10 hover:text-primary-fg">
      Alerts
      {open > 0 && (
        <span className="rounded-full bg-danger px-2 py-0.5 text-xs font-semibold text-white" aria-label={`${open} open alerts`}>
          {open > 99 ? "99+" : open}
        </span>
      )}
    </Link>
  );
}

/** Close a mismatch once it has been dealt with at the supplier. */
export function ResolveAlert({ alertId }: { alertId: string }) {
  const router = useRouter();
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function resolve() {
    setBusy(true);
    setError(null);
    const res = await browserApi
      .POST("/api/v1/admin/alerts/{alertId}/resolve", { params: { path: { alertId } }, body: { note: note.trim() } })
      .catch(() => ({ data: undefined, error: { error: { code: "network", message: "Network error. Try again." } } }));
    setBusy(false);
    if (!res.data) {
      setError(apiErrorMessage(res.error));
      return;
    }
    router.refresh();
  }
  return (
    <div className="mt-3 flex flex-wrap items-center gap-2">
      <input
        aria-label="What you did about it"
        placeholder="What you did about it (required)"
        value={note}
        onChange={(e) => setNote(e.target.value)}
        maxLength={500}
        className="min-w-60 flex-1 rounded-btn border border-line bg-surface px-3 py-1.5 text-sm outline-none focus:border-primary"
      />
      <button disabled={busy || note.trim().length < 3} onClick={resolve} className="rounded-btn bg-primary px-3 py-1.5 text-sm font-medium text-primary-fg disabled:opacity-50">
        Mark resolved
      </button>
      {error && <p className="w-full text-sm text-danger">{error}</p>}
    </div>
  );
}
