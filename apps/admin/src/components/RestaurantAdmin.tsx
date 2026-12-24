"use client";

import { useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import { apiErrorMessage, type Cuisine } from "@bookmyseat/types";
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

/** Approve/reject a submitted restaurant (kind "restaurant") or a pending content edit ("revision"). */
export function RestaurantReviewActions({ kind, id }: { kind: "restaurant" | "revision"; id: string }) {
  const { busy, error, run } = useAction();
  const [reason, setReason] = useState("");
  const review = (action: "approve" | "reject") =>
    run(() => {
      const body = { action, ...(action === "reject" ? { reason } : {}) };
      return kind === "restaurant"
        ? browserApi.POST("/api/v1/admin/restaurants/{restaurantId}/review", { params: { path: { restaurantId: id } }, body })
        : browserApi.POST("/api/v1/admin/restaurant-revisions/{revisionId}/review", { params: { path: { revisionId: id } }, body });
    });
  return (
    <div className="flex flex-wrap items-center gap-2">
      <input placeholder="Reason the partner will see (to reject)" value={reason} onChange={(e) => setReason(e.target.value)} className={`${input} max-w-sm`} />
      <button disabled={busy} onClick={() => review("approve")} className={okBtn}>{kind === "restaurant" ? "Approve & publish" : "Approve change"}</button>
      <button disabled={busy || !reason.trim()} onClick={() => review("reject")} className={noBtn}>Reject</button>
      {error && <span className="text-sm text-danger">{error}</span>}
    </div>
  );
}

/** Suspend hides the restaurant and stops new reservations (existing ones stay); unsuspend publishes it again. */
export function SuspendRestaurant({ id, suspended }: { id: string; suspended: boolean }) {
  const { busy, error, run } = useAction();
  const [reason, setReason] = useState("");
  return (
    <span className="flex flex-wrap items-center gap-2 text-sm">
      {!suspended && <input placeholder="Reason (shown to the partner)" value={reason} onChange={(e) => setReason(e.target.value)} className={`${input} max-w-xs py-1`} />}
      <button
        disabled={busy}
        onClick={() =>
          run(() =>
            browserApi.POST("/api/v1/admin/restaurants/{restaurantId}/suspend", {
              params: { path: { restaurantId: id } },
              body: suspended ? { suspend: false } : { suspend: true, ...(reason.trim() ? { reason: reason.trim() } : {}) },
            }),
          )
        }
        className={suspended ? primaryBtn : noBtn}
      >
        {suspended ? "Unsuspend" : "Suspend"}
      </button>
      {error && <span className="text-danger">{error}</span>}
    </span>
  );
}

export function CuisineForm({ cuisine }: { cuisine?: Cuisine }) {
  const { busy, error, run } = useAction();
  const [slug, setSlug] = useState(cuisine?.slug ?? "");
  const [name, setName] = useState(cuisine?.name ?? "");
  const [sort, setSort] = useState(String(cuisine?.sort ?? 100));
  const [active, setActive] = useState(cuisine?.active ?? true);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const ok = await run(() =>
      browserApi.PUT("/api/v1/admin/cuisines/{slug}", { params: { path: { slug: slug.trim() } }, body: { name: name.trim(), sort: Number(sort) || 0, active } }),
    );
    if (ok && !cuisine) {
      setSlug("");
      setName("");
    }
  }
  return (
    <form onSubmit={submit} className="flex flex-wrap items-center gap-2 text-sm">
      <input aria-label="Slug" required pattern="[a-z0-9-]+" disabled={!!cuisine} placeholder="slug" value={slug} onChange={(e) => setSlug(e.target.value)} className={`${input} w-36 py-1`} />
      <input aria-label="Name" required minLength={2} maxLength={40} placeholder="Name" value={name} onChange={(e) => setName(e.target.value)} className={`${input} w-40 py-1`} />
      <input aria-label="Sort" type="number" min={0} max={1000} value={sort} onChange={(e) => setSort(e.target.value)} className={`${input} w-20 py-1`} />
      <label className="flex items-center gap-1">
        <input type="checkbox" checked={active} onChange={(e) => setActive(e.target.checked)} /> Active
      </label>
      <button disabled={busy} className="text-primary">{cuisine ? "Save" : "Add cuisine"}</button>
      {error && <span className="text-danger">{error}</span>}
    </form>
  );
}
