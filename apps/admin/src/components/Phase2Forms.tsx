"use client";

import { useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import { apiErrorMessage, gstRateLabel, type Banner, type City, type EventCategory, type GSTRate } from "@bookmyseat/types";
import { browserApi } from "@bookmyseat/web-core/client";

const input = "w-full rounded-btn border border-line bg-surface px-3 py-2 text-sm outline-none focus:border-primary";
const netErr = { error: { code: "network", message: "Network error. Try again." } };
const okBtn = "rounded-btn bg-success px-3 py-1.5 text-sm font-medium text-white disabled:opacity-50";
const noBtn = "rounded-btn border border-danger px-3 py-1.5 text-sm font-medium text-danger disabled:opacity-50";
const primaryBtn = "rounded-btn bg-primary px-3 py-1.5 text-sm font-medium text-primary-fg disabled:opacity-50";

/** Runs an API call, then refreshes the server-rendered page. */
function useAction() {
  const router = useRouter();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function run(fn: () => Promise<{ data?: unknown; error?: unknown; response?: Response }>) {
    setBusy(true);
    setError(null);
    const res = await fn().catch(() => ({ data: undefined, error: netErr, response: undefined }));
    setBusy(false);
    const ok = res.data !== undefined || (res.response?.ok ?? false);
    if (!ok) {
      setError(apiErrorMessage(res.error));
      return false;
    }
    router.refresh();
    return true;
  }
  return { busy, error, run };
}

// ---------- KYC & bank ----------

export function KycReview({ partnerId }: { partnerId: string }) {
  const { busy, error, run } = useAction();
  const [reason, setReason] = useState("");
  const review = (action: "approve" | "reject") =>
    run(() =>
      browserApi.POST("/api/v1/admin/partners/{id}/kyc", {
        params: { path: { id: partnerId } },
        body: { action, ...(action === "reject" ? { reason } : {}) },
      }),
    );
  return (
    <div className="flex flex-wrap items-center gap-2">
      <input placeholder="Reason the partner will see (to reject)" value={reason} onChange={(e) => setReason(e.target.value)} className={`${input} max-w-xs`} />
      <button disabled={busy} onClick={() => review("approve")} className={okBtn}>Approve KYC</button>
      <button disabled={busy || !reason.trim()} onClick={() => review("reject")} className={noBtn}>Reject</button>
      {error && <span className="text-sm text-danger">{error}</span>}
    </div>
  );
}

export function VerifyBankButton({ partnerId }: { partnerId: string }) {
  const { busy, error, run } = useAction();
  return (
    <span className="flex items-center gap-2">
      <button disabled={busy} onClick={() => run(() => browserApi.POST("/api/v1/admin/partners/{id}/bank/verify", { params: { path: { id: partnerId } } }))} className={okBtn}>
        {busy ? "Verifying…" : "Bank details verified: resume payouts"}
      </button>
      {error && <span className="text-sm text-danger">{error}</span>}
    </span>
  );
}

// ---------- event review ----------

export function EventReviewActions({ kind, id }: { kind: "event" | "revision"; id: string }) {
  const { busy, error, run } = useAction();
  const [reason, setReason] = useState("");
  const review = (action: "approve" | "reject") =>
    run(() => {
      const body = { action, ...(action === "reject" ? { reason } : {}) };
      return kind === "event"
        ? browserApi.POST("/api/v1/admin/events/{eventId}/review", { params: { path: { eventId: id } }, body })
        : browserApi.POST("/api/v1/admin/revisions/{revisionId}/review", { params: { path: { revisionId: id } }, body });
    });
  return (
    <div className="flex flex-wrap items-center gap-2">
      <input placeholder="Reason the partner will see (to reject)" value={reason} onChange={(e) => setReason(e.target.value)} className={`${input} max-w-sm`} />
      <button disabled={busy} onClick={() => review("approve")} className={okBtn}>{kind === "event" ? "Approve & publish" : "Approve change"}</button>
      <button disabled={busy || !reason.trim()} onClick={() => review("reject")} className={noBtn}>Reject</button>
      {error && <span className="text-sm text-danger">{error}</span>}
    </div>
  );
}

export function FeaturedForm({ eventId, rank }: { eventId: string; rank: number | null }) {
  const { busy, error, run } = useAction();
  const [value, setValue] = useState(rank ? String(rank) : "");
  return (
    <span className="flex items-center gap-2 text-sm">
      <input
        aria-label="Featured rank"
        type="number"
        min={1}
        max={100}
        placeholder="—"
        value={value}
        onChange={(e) => setValue(e.target.value)}
        className="w-16 rounded-btn border border-line px-2 py-1"
      />
      <button
        disabled={busy}
        onClick={() =>
          run(() =>
            browserApi.PUT("/api/v1/admin/events/{eventId}/featured", {
              params: { path: { eventId } },
              body: { rank: value ? Number(value) : null },
            }),
          )
        }
        className="text-primary"
      >
        {value ? "Feature" : "Unfeature"}
      </button>
      {error && <span className="text-danger">{error}</span>}
    </span>
  );
}

// ---------- categories & GST ----------

export function CategoryForm({ category, rates }: { category?: EventCategory; rates: GSTRate[] }) {
  const { busy, error, run } = useAction();
  const [slug, setSlug] = useState(category?.slug ?? "");
  const [name, setName] = useState(category?.name ?? "");
  const [gst, setGst] = useState(category?.default_gst_rate_bps ?? 1800);
  const [sort, setSort] = useState(String(category?.sort ?? 10));
  const [active, setActive] = useState(category?.active ?? true);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const ok = await run(() =>
      browserApi.PUT("/api/v1/admin/event-categories/{slug}", {
        params: { path: { slug: slug.trim().toLowerCase() } },
        body: { name, default_gst_rate_bps: gst, sort: Number(sort) || 0, active },
      }),
    );
    if (ok && !category) {
      setSlug("");
      setName("");
    }
  }
  return (
    <form onSubmit={submit} className="flex flex-wrap items-center gap-2 text-sm">
      {category ? (
        <code className="w-24 text-xs text-muted">{category.slug}</code>
      ) : (
        <input required placeholder="slug" pattern="[a-z0-9-]+" value={slug} onChange={(e) => setSlug(e.target.value)} className="w-28 rounded-btn border border-line px-2 py-1" />
      )}
      <input required aria-label="Name" placeholder="Name" value={name} onChange={(e) => setName(e.target.value)} className="w-36 rounded-btn border border-line px-2 py-1" />
      <label className="flex items-center gap-1">
        Default GST
        <select value={gst} onChange={(e) => setGst(Number(e.target.value))} className="rounded-btn border border-line px-1 py-1">
          {rates.map((r) => (
            <option key={r.rate_bps} value={r.rate_bps} disabled={!r.active && r.rate_bps !== category?.default_gst_rate_bps}>
              {r.label || gstRateLabel(r.rate_bps)}
            </option>
          ))}
        </select>
      </label>
      <input aria-label="Sort" type="number" min={0} value={sort} onChange={(e) => setSort(e.target.value)} className="w-14 rounded-btn border border-line px-2 py-1" />
      <label className="flex items-center gap-1">
        <input type="checkbox" checked={active} onChange={(e) => setActive(e.target.checked)} /> Active
      </label>
      <button disabled={busy} className="text-primary">{category ? "Save" : "Add category"}</button>
      {error && <span className="text-danger">{error}</span>}
    </form>
  );
}

export function GstRateToggle({ rate }: { rate: GSTRate }) {
  const { busy, error, run } = useAction();
  return (
    <span className="flex items-center gap-2">
      <button
        disabled={busy}
        onClick={() => run(() => browserApi.PUT("/api/v1/admin/gst-rates/{rateBps}", { params: { path: { rateBps: rate.rate_bps } }, body: { active: !rate.active } }))}
        className="text-sm text-primary"
      >
        {rate.active ? "Deactivate" : "Activate"}
      </button>
      {error && <span className="text-sm text-danger">{error}</span>}
    </span>
  );
}

export function AddGstRateForm() {
  const { busy, error, run } = useAction();
  const [pct, setPct] = useState("");
  const [label, setLabel] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    const ok = await run(() => browserApi.POST("/api/v1/admin/gst-rates", { body: { rate_bps: Math.round(Number(pct) * 100), label } }));
    if (ok) {
      setPct("");
      setLabel("");
    }
  }
  return (
    <form onSubmit={submit} className="flex flex-wrap items-center gap-2 text-sm">
      <input required type="number" min={0} max={100} step="0.01" placeholder="%" value={pct} onChange={(e) => setPct(e.target.value)} className="w-20 rounded-btn border border-line px-2 py-1" />
      <input required placeholder="Label, e.g. 28%" value={label} onChange={(e) => setLabel(e.target.value)} className="w-36 rounded-btn border border-line px-2 py-1" />
      <button disabled={busy} className="text-primary">Add rate</button>
      {error && <span className="text-danger">{error}</span>}
    </form>
  );
}

// ---------- banners ----------

export function BannerForm({ banner, cities }: { banner?: Banner; cities: City[] }) {
  const { busy, error, run } = useAction();
  const [vertical, setVertical] = useState<Banner["vertical"]>(banner?.vertical ?? "events");
  const [cityId, setCityId] = useState(banner?.city_id ?? "");
  const [title, setTitle] = useState(banner?.title ?? "");
  const [subtitle, setSubtitle] = useState(banner?.subtitle ?? "");
  const [image, setImage] = useState(banner?.image_url ?? "");
  const [link, setLink] = useState(banner?.link_url ?? "");
  const [sort, setSort] = useState(String(banner?.sort ?? 0));
  const [active, setActive] = useState(banner?.active ?? true);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const body = {
      vertical,
      city_id: cityId || null,
      title,
      subtitle,
      image_url: image.trim() || null,
      link_url: link.trim(),
      sort: Number(sort) || 0,
      active,
    };
    const ok = await run(() =>
      banner
        ? browserApi.PUT("/api/v1/admin/banners/{bannerId}", { params: { path: { bannerId: banner.id } }, body })
        : browserApi.POST("/api/v1/admin/banners", { body }),
    );
    if (ok && !banner) {
      setTitle("");
      setSubtitle("");
      setImage("");
      setLink("");
    }
  }
  return (
    <form onSubmit={submit} className="grid gap-2 text-sm sm:grid-cols-4">
      <select value={vertical} onChange={(e) => setVertical(e.target.value as Banner["vertical"])} className={input}>
        <option value="movies">Movies</option>
        <option value="events">Events</option>
        <option value="restaurants">Restaurants</option>
      </select>
      <select value={cityId} onChange={(e) => setCityId(e.target.value)} className={input}>
        <option value="">Every city</option>
        {cities.map((c) => (
          <option key={c.id} value={c.id}>{c.name}</option>
        ))}
      </select>
      <input required minLength={2} maxLength={80} placeholder="Title" value={title} onChange={(e) => setTitle(e.target.value)} className={`${input} sm:col-span-2`} />
      <input maxLength={160} placeholder="Subtitle" value={subtitle} onChange={(e) => setSubtitle(e.target.value)} className={`${input} sm:col-span-2`} />
      <input type="url" pattern="https://.*" placeholder="Image URL (https)" value={image} onChange={(e) => setImage(e.target.value)} className={input} />
      <input placeholder="Link: /noida/events or https://" value={link} onChange={(e) => setLink(e.target.value)} className={input} />
      <input aria-label="Sort" type="number" min={0} value={sort} onChange={(e) => setSort(e.target.value)} className={input} />
      <label className="flex items-center gap-1">
        <input type="checkbox" checked={active} onChange={(e) => setActive(e.target.checked)} /> Active
      </label>
      <button disabled={busy} className={primaryBtn}>{banner ? "Save" : "Add banner"}</button>
      {error && <span className="text-danger sm:col-span-4">{error}</span>}
    </form>
  );
}

export function DeleteBannerButton({ id }: { id: string }) {
  const { busy, error, run } = useAction();
  return (
    <span>
      <button
        disabled={busy}
        onClick={() => confirm("Delete this banner?") && run(() => browserApi.DELETE("/api/v1/admin/banners/{bannerId}", { params: { path: { bannerId: id } } }))}
        className="text-sm text-danger"
      >
        Delete
      </button>
      {error && <span className="ml-2 text-sm text-danger">{error}</span>}
    </span>
  );
}
