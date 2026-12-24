"use client";

import { useRef, useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import {
  apiErrorMessage,
  formatPaise,
  gstRateLabel,
  type EventCategory,
  type EventContent,
  type GSTRate,
  type LayoutCategory,
  type PolicyTier,
  type Screen,
  type TicketType,
  type Venue,
} from "@bookmyseat/types";
import { browserApi, newIdempotencyKey } from "@bookmyseat/web-core/client";
import { btnCls, cardCls, CategoryEditor, input, netErrBody } from "@/components/InventoryForms";

/** "2026-12-31T19:30" (IST wall clock, from datetime-local) → RFC 3339. */
const istToISO = (v: string) => `${v}:00+05:30`;

/** RFC 3339 → "2026-12-31T19:30" in IST for a datetime-local input. */
export function isoToIST(iso: string) {
  const d = new Date(Date.parse(iso) + 330 * 60_000);
  return d.toISOString().slice(0, 16);
}

// ---------- layout categories ----------

export function LayoutCategoriesForm({
  partnerId,
  screenId,
  initial,
  usedIds,
}: {
  partnerId: string;
  screenId: string;
  initial: LayoutCategory[];
  usedIds: string[];
}) {
  const router = useRouter();
  const [cats, setCats] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);

  async function save() {
    setBusy(true);
    setMsg(null);
    const { data, error } = await browserApi
      .PUT("/api/v1/partner/{partnerId}/screens/{screenId}/categories", {
        params: { path: { partnerId, screenId } },
        body: { categories: cats.map((c, i) => ({ ...c, sort: i })) },
      })
      .catch(() => ({ data: undefined, error: netErrBody }));
    setBusy(false);
    if (!data) return setMsg({ ok: false, text: apiErrorMessage(error) });
    setCats(data.categories);
    setMsg({ ok: true, text: "Saved. Seat maps show the new names and colours." });
    router.refresh();
  }

  return (
    <div className={cardCls}>
      <h3 className="font-semibold">Seat categories</h3>
      <p className="text-xs text-muted">Rename or recolour any category, or add new ones (up to 8). Categories that seats use can&apos;t be removed.</p>
      <CategoryEditor value={cats} onChange={setCats} lockedIds={usedIds} />
      {msg && <p className={`text-sm ${msg.ok ? "text-success" : "text-danger"}`}>{msg.text}</p>}
      <button type="button" disabled={busy} onClick={save} className={btnCls}>{busy ? "Saving…" : "Save categories"}</button>
    </div>
  );
}

// ---------- event content ----------

function lineupToText(l: EventContent["lineup"]) {
  return (l ?? []).map((x) => (x.role ? `${x.name} - ${x.role}` : x.name)).join("\n");
}
function textToLineup(t: string) {
  return t
    .split("\n")
    .map((line) => line.trim())
    .filter(Boolean)
    .slice(0, 30)
    .map((line) => {
      const [name = "", ...rest] = line.split(" - ");
      return { name: name.trim().slice(0, 80), role: rest.join(" - ").trim().slice(0, 60) };
    });
}

export function EventContentForm({
  partnerId,
  eventId,
  initial,
  categories,
  live,
}: {
  partnerId: string;
  eventId?: string;
  initial?: EventContent;
  categories: EventCategory[];
  /** Published: edits go to review and the public page keeps the approved version. */
  live?: boolean;
}) {
  const router = useRouter();
  const [title, setTitle] = useState(initial?.title ?? "");
  const [category, setCategory] = useState(initial?.category ?? categories[0]?.slug ?? "");
  const [description, setDescription] = useState(initial?.description ?? "");
  const [lineup, setLineup] = useState(lineupToText(initial?.lineup));
  const [language, setLanguage] = useState(initial?.language ?? "");
  const [age, setAge] = useState(String(initial?.age_limit ?? 0));
  const [duration, setDuration] = useState(String(initial?.duration_min ?? 120));
  const [terms, setTerms] = useState(initial?.terms ?? "");
  const [poster, setPoster] = useState(initial?.poster_url ?? "");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setMsg(null);
    const body: EventContent = {
      title,
      category,
      description,
      lineup: textToLineup(lineup),
      language,
      age_limit: Number(age) || 0,
      duration_min: Number(duration) || 120,
      terms,
      poster_url: poster.trim() || null,
      banner_url: initial?.banner_url ?? null,
    };
    if (!eventId) {
      const { data, error } = await browserApi
        .POST("/api/v1/partner/{partnerId}/events", { params: { path: { partnerId } }, body })
        .catch(() => ({ data: undefined, error: netErrBody }));
      setBusy(false);
      if (!data) return setMsg({ ok: false, text: apiErrorMessage(error) });
      router.push(`/p/${partnerId}/events/${data.event.id}`);
      return;
    }
    const { data, error, response } = await browserApi
      .PUT("/api/v1/partner/{partnerId}/events/{eventId}", { params: { path: { partnerId, eventId } }, body })
      .catch(() => ({ data: undefined, error: netErrBody, response: undefined }));
    setBusy(false);
    if (!data) return setMsg({ ok: false, text: apiErrorMessage(error) });
    setMsg({
      ok: true,
      text:
        response?.status === 202
          ? "Sent for review. Customers keep seeing the approved version until our team approves this change."
          : "Saved.",
    });
    router.refresh();
  }

  return (
    <form onSubmit={submit} className={cardCls}>
      <h3 className="font-semibold">{eventId ? "Event details" : "Create an event"}</h3>
      {live && (
        <p className="rounded-btn bg-primary/5 px-3 py-2 text-xs text-primary">
          This event is live. Changes to the text, lineup, terms or poster are reviewed before they go public. New sessions and ticket types go live straight away.
        </p>
      )}
      <label className="block text-sm font-medium">
        Title
        <input required minLength={2} maxLength={140} value={title} onChange={(e) => setTitle(e.target.value)} className={input} />
      </label>
      <div className="grid grid-cols-2 gap-3">
        <label className="block text-sm font-medium">
          Category
          <select value={category} onChange={(e) => setCategory(e.target.value)} className={input}>
            {categories.map((c) => (
              <option key={c.slug} value={c.slug}>{c.name}</option>
            ))}
          </select>
        </label>
        <label className="block text-sm font-medium">
          Language
          <input maxLength={40} value={language} onChange={(e) => setLanguage(e.target.value)} className={input} />
        </label>
        <label className="block text-sm font-medium">
          Duration (min)
          <input type="number" required min={15} max={1440} value={duration} onChange={(e) => setDuration(e.target.value)} className={input} />
        </label>
        <label className="block text-sm font-medium">
          Minimum age
          <input type="number" min={0} max={21} value={age} onChange={(e) => setAge(e.target.value)} className={input} />
        </label>
      </div>
      <label className="block text-sm font-medium">
        Description
        <textarea rows={4} maxLength={5000} value={description} onChange={(e) => setDescription(e.target.value)} className={input} />
      </label>
      <label className="block text-sm font-medium">
        Lineup <span className="font-normal text-muted">(one per line: Name - role)</span>
        <textarea rows={3} value={lineup} onChange={(e) => setLineup(e.target.value)} className={input} />
      </label>
      <label className="block text-sm font-medium">
        Terms &amp; conditions
        <textarea rows={3} maxLength={5000} value={terms} onChange={(e) => setTerms(e.target.value)} className={input} />
      </label>
      <label className="block text-sm font-medium">
        Poster URL <span className="font-normal text-muted">(https, optional)</span>
        <input type="url" pattern="https://.*" value={poster} onChange={(e) => setPoster(e.target.value)} className={input} />
      </label>
      {msg && <p role="status" className={`text-sm ${msg.ok ? "text-success" : "text-danger"}`}>{msg.text}</p>}
      <button disabled={busy} className={btnCls}>{busy ? "Saving…" : eventId ? (live ? "Submit changes for review" : "Save") : "Create draft"}</button>
    </form>
  );
}

export function SubmitEventButton({ partnerId, eventId }: { partnerId: string; eventId: string }) {
  const router = useRouter();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function submit() {
    setBusy(true);
    setError(null);
    const { data, error: err } = await browserApi
      .POST("/api/v1/partner/{partnerId}/events/{eventId}/submit", { params: { path: { partnerId, eventId } } })
      .catch(() => ({ data: undefined, error: netErrBody }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    router.refresh();
  }
  return (
    <div className="space-y-1">
      <button type="button" disabled={busy} onClick={submit} className={btnCls}>{busy ? "Submitting…" : "Submit for review"}</button>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
    </div>
  );
}

// ---------- sessions ----------

export function SessionForm({ partnerId, eventId, venues, screens }: { partnerId: string; eventId: string; venues: Venue[]; screens: Screen[] }) {
  const router = useRouter();
  const [venueId, setVenueId] = useState(venues[0]?.id ?? "");
  const [mode, setMode] = useState<"ga" | "seated">("ga");
  const venueScreens = screens.filter((s) => s.venue_id === venueId);
  const [screenId, setScreenId] = useState("");
  const [start, setStart] = useState("");
  const [end, setEnd] = useState("");
  const [tiers, setTiers] = useState<PolicyTier[]>([{ hours_before: 24, refund_bps: 10000 }]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (!start) return setError("Pick a start time");
    if (mode === "seated" && !(screenId || venueScreens[0]?.id)) return setError("This venue has no seat layout. Add one under Venues & layouts.");
    setBusy(true);
    const { data, error: err } = await browserApi
      .POST("/api/v1/partner/{partnerId}/events/{eventId}/sessions", {
        params: { path: { partnerId, eventId } },
        body: {
          venue_id: venueId,
          seating_mode: mode,
          ...(mode === "seated" ? { screen_id: screenId || venueScreens[0]?.id } : {}),
          starts_at: istToISO(start),
          ...(end ? { ends_at: istToISO(end) } : {}),
          cancellation_policy: { tiers },
        },
      })
      .catch(() => ({ data: undefined, error: netErrBody }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    router.push(`/p/${partnerId}/sessions/${data.session.id}`);
  }

  if (venues.length === 0) return <p className={`${cardCls} text-sm text-muted`}>Add a venue under Venues &amp; layouts first.</p>;
  return (
    <form onSubmit={submit} className={cardCls}>
      <h3 className="font-semibold">Add a session</h3>
      <label className="block text-sm font-medium">
        Venue
        <select value={venueId} onChange={(e) => setVenueId(e.target.value)} className={input}>
          {venues.map((v) => (
            <option key={v.id} value={v.id}>{v.name}{v.capacity ? ` (capacity ${v.capacity})` : ""}</option>
          ))}
        </select>
      </label>
      <fieldset className="flex gap-4 text-sm">
        <legend className="mb-1 text-sm font-medium">Seating</legend>
        <label className="flex items-center gap-1.5">
          <input type="radio" checked={mode === "ga"} onChange={() => setMode("ga")} /> General admission
        </label>
        <label className="flex items-center gap-1.5">
          <input type="radio" checked={mode === "seated"} onChange={() => setMode("seated")} /> Reserved seats
        </label>
      </fieldset>
      {mode === "seated" && (
        <label className="block text-sm font-medium">
          Seat layout
          <select value={screenId} onChange={(e) => setScreenId(e.target.value)} className={input}>
            {venueScreens.map((s) => (
              <option key={s.id} value={s.id}>{s.name} ({s.seat_count} seats)</option>
            ))}
          </select>
        </label>
      )}
      <div className="grid grid-cols-2 gap-3">
        <label className="block text-sm font-medium">
          Starts (IST)
          <input type="datetime-local" required value={start} onChange={(e) => setStart(e.target.value)} className={input} />
        </label>
        <label className="block text-sm font-medium">
          Ends <span className="font-normal text-muted">(optional)</span>
          <input type="datetime-local" value={end} onChange={(e) => setEnd(e.target.value)} className={input} />
        </label>
      </div>
      <fieldset>
        <legend className="text-sm font-medium">Customer cancellation</legend>
        <p className="text-xs text-muted">Refund of the ticket price when cancelled at least this long before the start. No rows = no cancellation.</p>
        {tiers.map((t, i) => (
          <div key={i} className="mt-1.5 flex items-center gap-2 text-sm">
            <input
              aria-label="Refund percent"
              type="number"
              min={1}
              max={100}
              value={t.refund_bps / 100}
              onChange={(e) => setTiers((ts) => ts.map((x, j) => (j === i ? { ...x, refund_bps: Math.round(Number(e.target.value) * 100) } : x)))}
              className="w-16 rounded-btn border border-line px-2 py-1"
            />
            % refund up to
            <input
              aria-label="Hours before"
              type="number"
              min={1}
              max={720}
              value={t.hours_before}
              onChange={(e) => setTiers((ts) => ts.map((x, j) => (j === i ? { ...x, hours_before: Number(e.target.value) } : x)))}
              className="w-16 rounded-btn border border-line px-2 py-1"
            />
            hours before
            <button type="button" aria-label="Remove tier" onClick={() => setTiers((ts) => ts.filter((_, j) => j !== i))} className="text-muted hover:text-danger">×</button>
          </div>
        ))}
        {tiers.length < 5 && (
          <button type="button" onClick={() => setTiers((ts) => [...ts, { hours_before: 2, refund_bps: 5000 }])} className="mt-1.5 text-sm text-primary">
            + Add a tier
          </button>
        )}
      </fieldset>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      <button disabled={busy} className={btnCls}>{busy ? "Adding…" : "Add session"}</button>
    </form>
  );
}

export function CancelSessionButton({ partnerId, sessionId }: { partnerId: string; sessionId: string }) {
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const key = useRef<string | null>(null);

  async function submit() {
    setBusy(true);
    setError(null);
    key.current ??= newIdempotencyKey();
    const { data, error: err } = await browserApi
      .POST("/api/v1/partner/{partnerId}/sessions/{sessionId}/cancel", {
        params: { path: { partnerId, sessionId }, header: { "Idempotency-Key": key.current } },
        body: { reason },
      })
      .catch(() => ({ data: undefined, error: netErrBody }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    key.current = null;
    setOpen(false);
    router.refresh();
  }

  if (!open) {
    return (
      <button type="button" onClick={() => setOpen(true)} className="text-sm text-danger hover:underline">
        Cancel session
      </button>
    );
  }
  return (
    <div className="space-y-2 rounded-btn bg-danger/5 p-3 text-sm">
      <p>Cancel this session? Every customer is refunded in full, including the convenience fee.</p>
      <input placeholder="Reason (shown to customers)" value={reason} onChange={(e) => setReason(e.target.value)} className={input} />
      {error && <p className="text-danger">{error}</p>}
      <div className="flex gap-2">
        <button type="button" disabled={busy || reason.trim().length < 3} onClick={submit} className="rounded-btn bg-danger px-3 py-1.5 font-medium text-white disabled:opacity-50">
          {busy ? "Cancelling…" : "Cancel session"}
        </button>
        <button type="button" onClick={() => setOpen(false)} className="px-3 py-1.5 text-muted">Keep</button>
      </div>
    </div>
  );
}

// ---------- ticket types ----------

export function TicketTypeForm({
  partnerId,
  sessionId,
  seated,
  categories,
  gstRates,
  defaultGst,
  existing,
  onDone,
}: {
  partnerId: string;
  sessionId: string;
  seated: boolean;
  categories: LayoutCategory[];
  gstRates: GSTRate[];
  defaultGst: number;
  existing?: TicketType;
  onDone?: () => void;
}) {
  const router = useRouter();
  const [name, setName] = useState(existing?.name ?? "");
  const [description, setDescription] = useState(existing?.description ?? "");
  const [cat, setCat] = useState(existing?.seat_category ?? categories[0]?.id ?? "");
  const [price, setPrice] = useState(existing ? String(existing.price_paise / 100) : "");
  const [gst, setGst] = useState(existing?.gst_rate_bps ?? defaultGst);
  const [quota, setQuota] = useState(existing ? String(existing.quota) : "100");
  const [perOrder, setPerOrder] = useState(String(existing?.per_order_max ?? 10));
  const [saleStart, setSaleStart] = useState(existing ? isoToIST(existing.sale_starts_at) : "");
  const [saleEnd, setSaleEnd] = useState(existing ? isoToIST(existing.sale_ends_at) : "");
  const [hidden, setHidden] = useState(existing?.status === "hidden");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const rates = gstRates.filter((r) => r.active || r.rate_bps === existing?.gst_rate_bps);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const body = {
      name,
      description,
      price_paise: Math.round(Number(price) * 100),
      gst_rate_bps: gst,
      per_order_max: Number(perOrder) || 10,
      status: hidden ? ("hidden" as const) : ("active" as const),
      ...(seated ? { seat_category: cat } : { quota: Number(quota) }),
      ...(saleStart ? { sale_starts_at: istToISO(saleStart) } : {}),
      ...(saleEnd ? { sale_ends_at: istToISO(saleEnd) } : {}),
    };
    const res = existing
      ? await browserApi
          .PUT("/api/v1/partner/{partnerId}/ticket-types/{ticketTypeId}", { params: { path: { partnerId, ticketTypeId: existing.id } }, body })
          .catch(() => ({ data: undefined, error: netErrBody }))
      : await browserApi
          .POST("/api/v1/partner/{partnerId}/sessions/{sessionId}/ticket-types", { params: { path: { partnerId, sessionId } }, body })
          .catch(() => ({ data: undefined, error: netErrBody }));
    setBusy(false);
    if (!res.data) return setError(apiErrorMessage(res.error));
    if (!existing) {
      setName("");
      setDescription("");
      setPrice("");
    }
    onDone?.();
    router.refresh();
  }

  const paise = Math.round(Number(price) * 100);
  const taxable = paise > 0 ? Math.round((paise * 10000) / (10000 + gst)) : 0;
  return (
    <form onSubmit={submit} className={existing ? "space-y-3" : cardCls}>
      {!existing && <h3 className="font-semibold">Add a ticket type</h3>}
      <div className="grid grid-cols-2 gap-3">
        <label className="block text-sm font-medium">
          Name
          <input required maxLength={60} value={name} onChange={(e) => setName(e.target.value)} placeholder={seated ? "Gold" : "Early Bird"} className={input} />
        </label>
        {seated ? (
          <label className="block text-sm font-medium">
            Seat category
            <select value={cat} onChange={(e) => setCat(e.target.value)} disabled={!!existing} className={input}>
              {categories.map((c) => (
                <option key={c.id} value={c.id}>{c.name}</option>
              ))}
            </select>
          </label>
        ) : (
          <label className="block text-sm font-medium">
            Tickets for sale
            <input type="number" required min={1} value={quota} onChange={(e) => setQuota(e.target.value)} className={input} />
          </label>
        )}
        <label className="block text-sm font-medium">
          Price ₹ (incl. GST)
          <input type="number" required min={1} step="0.01" value={price} onChange={(e) => setPrice(e.target.value)} className={input} />
          {taxable > 0 && (
            <span className="mt-1 block text-[11px] font-normal text-muted">
              {formatPaise(taxable)} + {formatPaise(paise - taxable)} GST
            </span>
          )}
        </label>
        <label className="block text-sm font-medium">
          GST rate
          <select value={gst} onChange={(e) => setGst(Number(e.target.value))} className={input}>
            {rates.map((r) => (
              <option key={r.rate_bps} value={r.rate_bps}>{r.label || gstRateLabel(r.rate_bps)}</option>
            ))}
          </select>
        </label>
        <label className="block text-sm font-medium">
          Max per order
          <input type="number" min={1} max={10} value={perOrder} onChange={(e) => setPerOrder(e.target.value)} className={input} />
        </label>
        <label className="flex items-end gap-2 pb-2 text-sm">
          <input type="checkbox" checked={hidden} onChange={(e) => setHidden(e.target.checked)} /> Hidden (not on sale)
        </label>
        <label className="block text-sm font-medium">
          Sale opens (IST)
          <input type="datetime-local" value={saleStart} onChange={(e) => setSaleStart(e.target.value)} className={input} />
        </label>
        <label className="block text-sm font-medium">
          Sale closes (IST)
          <input type="datetime-local" value={saleEnd} onChange={(e) => setSaleEnd(e.target.value)} className={input} />
        </label>
      </div>
      <label className="block text-sm font-medium">
        Description <span className="font-normal text-muted">(optional)</span>
        <input maxLength={300} value={description} onChange={(e) => setDescription(e.target.value)} className={input} />
      </label>
      {existing && <p className="text-xs text-muted">Price and GST changes apply to new bookings only. Tickets already held or sold keep their price.</p>}
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      <button disabled={busy} className={btnCls}>{busy ? "Saving…" : existing ? "Save changes" : "Add ticket type"}</button>
    </form>
  );
}

/** A ticket type row with sales and an inline edit form. */
export function TicketTypeRow(props: {
  partnerId: string;
  sessionId: string;
  seated: boolean;
  categories: LayoutCategory[];
  gstRates: GSTRate[];
  ticketType: TicketType;
  editable: boolean;
}) {
  const t = props.ticketType;
  const [editing, setEditing] = useState(false);
  const cat = props.categories.find((c) => c.id === t.seat_category);
  return (
    <li className="p-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <p className="font-medium">
            {t.name}
            {cat && <span className="ml-2 rounded px-1.5 py-0.5 text-xs" style={{ border: `2px solid ${cat.colour}` }}>{cat.name}</span>}
            {t.status === "hidden" && <span className="ml-2 text-xs text-muted">hidden</span>}
          </p>
          <p className="text-xs text-muted">
            {formatPaise(t.price_paise)} incl. GST {gstRateLabel(t.gst_rate_bps)} · max {t.per_order_max}/order
          </p>
        </div>
        <div className="text-right text-sm">
          <p>
            <span className="font-semibold">{t.tickets_sold ?? t.sold}</span>
            <span className="text-muted"> / {t.quota} sold</span>
            {!props.seated && t.reserved > 0 && <span className="text-muted"> · {t.reserved} held</span>}
          </p>
          <p className="text-xs text-muted">{formatPaise(t.revenue_paise ?? 0)}</p>
        </div>
        {props.editable && (
          <button type="button" onClick={() => setEditing((v) => !v)} className="text-sm text-primary">{editing ? "Close" : "Edit"}</button>
        )}
      </div>
      {editing && (
        <div className="mt-3">
          <TicketTypeForm
            partnerId={props.partnerId}
            sessionId={props.sessionId}
            seated={props.seated}
            categories={props.categories}
            gstRates={props.gstRates}
            defaultGst={t.gst_rate_bps}
            existing={t}
            onDone={() => setEditing(false)}
          />
        </div>
      )}
    </li>
  );
}
