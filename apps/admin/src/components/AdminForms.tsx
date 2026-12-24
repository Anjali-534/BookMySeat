"use client";

import { useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import { apiErrorMessage } from "@bookmyseat/types";
import { browserApi } from "@bookmyseat/web-core/client";

const input = "w-full rounded-btn border border-line bg-surface px-3 py-2 text-sm outline-none focus:border-primary";
const netErr = { error: { code: "network", message: "Network error. Try again." } };

export function PartnerReview({ partnerId }: { partnerId: string }) {
  const router = useRouter();
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function set(status: "approved" | "rejected" | "suspended") {
    setBusy(true);
    setError(null);
    const { data, error: err } = await browserApi
      .POST("/api/v1/admin/partners/{id}/status", { params: { path: { id: partnerId } }, body: { status, reason: reason || undefined } })
      .catch(() => ({ data: undefined, error: netErr }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    router.refresh();
  }

  return (
    <div className="flex flex-wrap items-center gap-2">
      <input placeholder="Reason (needed to reject)" value={reason} onChange={(e) => setReason(e.target.value)} className={`${input} max-w-xs`} />
      <button disabled={busy} onClick={() => set("approved")} className="rounded-btn bg-success px-3 py-1.5 text-sm font-medium text-white disabled:opacity-50">
        Approve
      </button>
      <button disabled={busy} onClick={() => set("rejected")} className="rounded-btn border border-danger px-3 py-1.5 text-sm font-medium text-danger disabled:opacity-50">
        Reject
      </button>
      {error && <span className="text-sm text-danger">{error}</span>}
    </div>
  );
}

export function PartnerStatusSelect({ partnerId, status }: { partnerId: string; status: string }) {
  const router = useRouter();
  const [error, setError] = useState<string | null>(null);
  async function change(next: string) {
    if (next === status) return;
    let reason: string | undefined;
    if (next !== "approved") {
      reason = window.prompt(`Reason for marking this partner ${next}:`) ?? undefined;
      if (!reason) return;
    }
    const { data, error: err } = await browserApi.POST("/api/v1/admin/partners/{id}/status", {
      params: { path: { id: partnerId } },
      body: { status: next as "approved", reason },
    });
    if (!data) return setError(apiErrorMessage(err));
    router.refresh();
  }
  return (
    <span className="inline-flex items-center gap-2">
      <select aria-label="Partner status" value={status} onChange={(e) => change(e.target.value)} className="rounded-btn border border-line px-2 py-1 text-sm">
        {status === "pending" && <option value="pending">pending</option>}
        <option value="approved">approved</option>
        <option value="rejected">rejected</option>
        <option value="suspended">suspended</option>
      </select>
      {error && <span className="text-xs text-danger">{error}</span>}
    </span>
  );
}

export function PayoutAccountForm({ partnerId }: { partnerId: string }) {
  const [value, setValue] = useState("");
  const [msg, setMsg] = useState<string | null>(null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const { error, response } = await browserApi.PUT("/api/v1/admin/partners/{id}/payout", {
      params: { path: { id: partnerId } },
      body: { razorpay_account_id: value.trim() || null },
    });
    setMsg(response.status === 204 ? (value.trim() ? "Saved" : "Cleared") : apiErrorMessage(error));
  }
  return (
    <form onSubmit={submit} className="flex items-center gap-2">
      <input placeholder="acc_… (Route linked account)" value={value} onChange={(e) => setValue(e.target.value)} className={`${input} max-w-[15rem] font-mono`} />
      <button className="rounded-btn border border-line px-3 py-1.5 text-sm">Save</button>
      {msg && <span className="text-xs text-muted">{msg}</span>}
    </form>
  );
}

const CERTS = ["U", "UA", "UA7+", "UA13+", "UA16+", "A", "S"] as const;

export function MovieForm() {
  const router = useRouter();
  const [f, setF] = useState({ title: "", slug: "", synopsis: "", duration: "120", certificate: "UA", languages: "Hindi", genres: "", release: "", poster: "" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF((s) => ({ ...s, [k]: e.target.value }));
  const autoSlug = f.title.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const list = (s: string) => s.split(",").map((x) => x.trim()).filter(Boolean);
    const { data, error: err } = await browserApi
      .POST("/api/v1/admin/movies", {
        body: {
          title: f.title, slug: f.slug || autoSlug, synopsis: f.synopsis, duration_min: Number(f.duration),
          certificate: f.certificate as (typeof CERTS)[number], languages: list(f.languages), genres: list(f.genres),
          release_date: f.release, poster_url: f.poster || undefined,
        },
      })
      .catch(() => ({ data: undefined, error: netErr }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    setF({ title: "", slug: "", synopsis: "", duration: "120", certificate: "UA", languages: "Hindi", genres: "", release: "", poster: "" });
    router.refresh();
  }

  const lbl = "block text-sm font-medium";
  return (
    <form onSubmit={submit} className="space-y-3 rounded-card border border-line bg-surface p-5 shadow-card">
      <h2 className="font-semibold">Add a movie</h2>
      <label className={lbl}>Title<input required value={f.title} onChange={set("title")} className={`${input} mt-1`} /></label>
      <label className={lbl}>Slug<input value={f.slug} placeholder={autoSlug} onChange={set("slug")} className={`${input} mt-1 font-mono`} /></label>
      <label className={lbl}>Synopsis<textarea rows={3} value={f.synopsis} onChange={set("synopsis")} className={`${input} mt-1`} /></label>
      <div className="grid grid-cols-2 gap-3">
        <label className={lbl}>Minutes<input type="number" min={30} max={400} required value={f.duration} onChange={set("duration")} className={`${input} mt-1`} /></label>
        <label className={lbl}>
          Certificate
          <select value={f.certificate} onChange={set("certificate")} className={`${input} mt-1`}>
            {CERTS.map((c) => <option key={c}>{c}</option>)}
          </select>
        </label>
      </div>
      <label className={lbl}>Languages (comma-separated)<input required value={f.languages} onChange={set("languages")} className={`${input} mt-1`} /></label>
      <label className={lbl}>Genres<input value={f.genres} onChange={set("genres")} className={`${input} mt-1`} /></label>
      <label className={lbl}>Release date<input type="date" required value={f.release} onChange={set("release")} className={`${input} mt-1`} /></label>
      <label className={lbl}>
        Poster URL (https, optional)
        <input type="url" value={f.poster} onChange={set("poster")} placeholder="Leave empty for a placeholder" className={`${input} mt-1`} />
        <span className="mt-1 block text-xs font-normal text-muted">Only use artwork you have the rights to.</span>
      </label>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      <button disabled={busy} className="rounded-btn bg-primary px-4 py-2 font-medium text-primary-fg disabled:opacity-60">{busy ? "Saving…" : "Add movie"}</button>
    </form>
  );
}

export function MovieStatusToggle({ id, status }: { id: string; status: string }) {
  const router = useRouter();
  async function toggle() {
    await browserApi.POST("/api/v1/admin/movies/{movieId}/status", {
      params: { path: { movieId: id } },
      body: { status: status === "active" ? "archived" : "active" },
    });
    router.refresh();
  }
  return (
    <button onClick={toggle} className="text-xs text-primary hover:underline">
      {status === "active" ? "Archive" : "Activate"}
    </button>
  );
}

/** Commission % and per-ticket convenience fee for one partner (applies to new bookings). */
export function TermsForm({ partnerId, commissionBps, feePaise }: { partnerId: string; commissionBps?: number; feePaise?: number }) {
  const router = useRouter();
  const [pct, setPct] = useState(commissionBps != null ? String(commissionBps / 100) : "");
  const [fee, setFee] = useState(feePaise != null ? String(feePaise / 100) : "");
  const [msg, setMsg] = useState<string | null>(null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const { data, error } = await browserApi.PUT("/api/v1/admin/partners/{id}/terms", {
      params: { path: { id: partnerId } },
      body: {
        commission_bps: pct.trim() ? Math.round(Number(pct) * 100) : undefined,
        convenience_fee_paise: fee.trim() ? Math.round(Number(fee) * 100) : undefined,
      },
    });
    setMsg(data ? "Saved" : apiErrorMessage(error));
    if (data) router.refresh();
  }
  return (
    <form onSubmit={submit} className="flex items-center gap-1.5 text-xs">
      <label className="flex items-center gap-1">
        <input aria-label="Commission %" type="number" min={0} max={30} step="0.01" value={pct} onChange={(e) => setPct(e.target.value)} className="w-16 rounded-btn border border-line px-2 py-1 text-sm" />%
      </label>
      <label className="flex items-center gap-1">
        fee ₹<input aria-label="Convenience fee per ticket, rupees" type="number" min={0} max={200} step="0.01" value={fee} onChange={(e) => setFee(e.target.value)} className="w-16 rounded-btn border border-line px-2 py-1 text-sm" />
      </label>
      <button className="rounded-btn border border-line px-2 py-1">Save</button>
      {msg && <span className="text-muted">{msg}</span>}
    </form>
  );
}
