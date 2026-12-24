"use client";

import { useEffect, useRef, useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import {
  apiErrorMessage,
  categoryName,
  DEFAULT_CATEGORY_COLOURS,
  formatShowDate,
  formatShowTime,
  MAX_LAYOUT_CATEGORIES,
  SEAT_CATEGORY_LABELS,
  type City,
  type LayoutCategory,
  type Movie,
  type RowSpec,
  type Screen,
  type Venue,
  formatPaise,
  splitSeatPrice,
} from "@bookmyseat/types";
import { browserApi, newIdempotencyKey } from "@bookmyseat/web-core/client";

export const netErrBody = { error: { code: "network", message: "Network error. Try again." } };
export const cardCls = "space-y-4 rounded-card border border-line bg-surface p-5 shadow-card";
export const btnCls = "rounded-btn bg-primary px-4 py-2 font-medium text-primary-fg hover:bg-primary-hover disabled:opacity-60";

export const input =
  "mt-1.5 w-full rounded-btn border border-line bg-surface px-3 py-2 text-ink outline-none focus:border-primary focus:ring-2 focus:ring-primary/20";
const card = "space-y-4 rounded-card border border-line bg-surface p-5 shadow-card";
const btn = "rounded-btn bg-primary px-4 py-2 font-medium text-primary-fg hover:bg-primary-hover disabled:opacity-60";

const netErr = { error: { code: "network", message: "Network error. Try again." } };

// ---------- venue ----------

export function VenueForm({ partnerId, cities }: { partnerId: string; cities: City[] }) {
  const router = useRouter();
  const [cityId, setCityId] = useState(cities[0]?.id ?? "");
  const [name, setName] = useState("");
  const [address, setAddress] = useState("");
  const [venueType, setVenueType] = useState<"cinema" | "event_venue" | "restaurant" | "other">("cinema");
  const [capacity, setCapacity] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const cap = Number(capacity);
    const { data, error: err } = await browserApi
      .POST("/api/v1/partner/{partnerId}/venues", {
        params: { path: { partnerId } },
        body: { city_id: cityId, name, address, venue_type: venueType, ...(cap > 0 ? { capacity: cap } : {}) },
      })
      .catch(() => ({ data: undefined, error: netErr }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    setName("");
    setAddress("");
    setCapacity("");
    router.refresh();
  }

  return (
    <form onSubmit={submit} className={card}>
      <h2 className="font-semibold">Add a venue</h2>
      <label className="block text-sm font-medium">
        City
        <select value={cityId} onChange={(e) => setCityId(e.target.value)} className={input}>
          {cities.map((c) => (
            <option key={c.id} value={c.id}>{c.name}</option>
          ))}
        </select>
      </label>
      <label className="block text-sm font-medium">
        Name
        <input required minLength={2} maxLength={120} value={name} onChange={(e) => setName(e.target.value)} className={input} />
      </label>
      <label className="block text-sm font-medium">
        Address
        <input maxLength={300} value={address} onChange={(e) => setAddress(e.target.value)} className={input} />
      </label>
      <div className="grid grid-cols-2 gap-3">
        <label className="block text-sm font-medium">
          Type
          <select value={venueType} onChange={(e) => setVenueType(e.target.value as typeof venueType)} className={input}>
            <option value="cinema">Cinema</option>
            <option value="event_venue">Event venue</option>
            <option value="restaurant">Restaurant</option>
            <option value="other">Other</option>
          </select>
        </label>
        <label className="block text-sm font-medium">
          Capacity
          <input type="number" min={1} placeholder="Optional" value={capacity} onChange={(e) => setCapacity(e.target.value)} className={input} />
        </label>
      </div>
      <p className="text-xs text-muted">Capacity caps the general-admission tickets of an event session here.</p>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      <button disabled={busy} className={btn}>{busy ? "Saving…" : "Add venue"}</button>
    </form>
  );
}

// ---------- screen ----------

type RowDraft = { label: string; seats: number; category: string; aisles: string };

export const DEFAULT_LAYOUT_CATEGORIES: LayoutCategory[] = (["classic", "premium", "recliner"] as const).map((id, i) => ({
  id,
  name: SEAT_CATEGORY_LABELS[id] ?? id,
  colour: DEFAULT_CATEGORY_COLOURS[id] ?? "#6b7280",
  sort: i,
}));

function slugId(name: string) {
  return name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 24) || "cat";
}

/**
 * Add, rename and recolour a layout's seat categories (max 8). Ids are fixed
 * once created; the API refuses to remove a category that seats still use.
 */
export function CategoryEditor({ value, onChange, lockedIds = [] }: { value: LayoutCategory[]; onChange: (v: LayoutCategory[]) => void; lockedIds?: string[] }) {
  const [draft, setDraft] = useState("");
  function add() {
    const name = draft.trim();
    if (!name || value.length >= MAX_LAYOUT_CATEGORIES) return;
    let id = slugId(name);
    while (value.some((c) => c.id === id)) id = `${id.slice(0, 21)}-${Math.floor(Math.random() * 90 + 10)}`;
    onChange([...value, { id, name, colour: "#7c3aed", sort: value.length }]);
    setDraft("");
  }
  return (
    <div className="space-y-1.5">
      {value.map((c, i) => (
        <div key={c.id} className="flex items-center gap-2">
          <input
            aria-label={`${c.name} colour`}
            type="color"
            value={c.colour}
            onChange={(e) => onChange(value.map((x, j) => (j === i ? { ...x, colour: e.target.value.toLowerCase() } : x)))}
            className="h-8 w-9 rounded border border-line"
          />
          <input
            aria-label={`Name for ${c.id}`}
            value={c.name}
            maxLength={40}
            onChange={(e) => onChange(value.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)))}
            className="flex-1 rounded-btn border border-line px-2 py-1 text-sm"
          />
          <code className="w-24 truncate text-xs text-muted" title="Category id (fixed)">{c.id}</code>
          <button
            type="button"
            aria-label={`Remove ${c.name}`}
            disabled={lockedIds.includes(c.id) || value.length === 1}
            title={lockedIds.includes(c.id) ? "Seats use this category" : undefined}
            onClick={() => onChange(value.filter((_, j) => j !== i).map((x, j) => ({ ...x, sort: j })))}
            className="text-muted hover:text-danger disabled:opacity-30"
          >
            ×
          </button>
        </div>
      ))}
      {value.length < MAX_LAYOUT_CATEGORIES && (
        <div className="flex gap-2">
          <input
            placeholder="New category, e.g. Gold"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                add();
              }
            }}
            className="flex-1 rounded-btn border border-line px-2 py-1 text-sm"
          />
          <button type="button" onClick={add} className="text-sm text-primary">+ Add</button>
        </div>
      )}
      <p className="text-xs text-muted">{value.length}/{MAX_LAYOUT_CATEGORIES} categories</p>
    </div>
  );
}

function nextLabel(rows: RowDraft[]) {
  const last = rows[rows.length - 1]?.label ?? "@";
  const c = String.fromCharCode(last.charCodeAt(0) + 1);
  return c === "I" || c === "O" ? String.fromCharCode(c.charCodeAt(0) + 1) : c; // skip I and O, like most cinemas
}

export function ScreenForm({ partnerId, venues }: { partnerId: string; venues: Venue[] }) {
  const router = useRouter();
  const [venueId, setVenueId] = useState(venues[0]?.id ?? "");
  const [name, setName] = useState("Audi 1");
  const [cats, setCats] = useState<LayoutCategory[]>(DEFAULT_LAYOUT_CATEGORIES);
  const [rows, setRows] = useState<RowDraft[]>([
    { label: "A", seats: 12, category: "classic", aisles: "3, 9" },
    { label: "B", seats: 12, category: "classic", aisles: "3, 9" },
    { label: "C", seats: 12, category: "premium", aisles: "3, 9" },
  ]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const total = rows.reduce((a, r) => a + (r.seats || 0), 0);

  function update(i: number, patch: Partial<RowDraft>) {
    setRows((rs) => rs.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const known = new Set(cats.map((c) => c.id));
    const bad = rows.find((r) => !known.has(r.category));
    if (bad) {
      setBusy(false);
      return setError(`Row ${bad.label} uses a category that's no longer in the list`);
    }
    const spec: RowSpec[] = rows.map((r) => ({
      label: r.label.trim().toUpperCase(),
      seats: r.seats,
      category: r.category,
      aisles_after: r.aisles.split(",").map((x) => Number(x.trim())).filter((n) => Number.isInteger(n) && n > 0),
    }));
    const { data, error: err } = await browserApi
      .POST("/api/v1/partner/{partnerId}/venues/{venueId}/screens", {
        params: { path: { partnerId, venueId } },
        body: { name, rows: spec, categories: cats },
      })
      .catch(() => ({ data: undefined, error: netErr }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    router.refresh();
  }

  return (
    <form onSubmit={submit} className={card}>
      <h2 className="font-semibold">Add a screen or seat layout</h2>
      <label className="block text-sm font-medium">
        Venue
        <select value={venueId} onChange={(e) => setVenueId(e.target.value)} className={input}>
          {venues.map((v) => (
            <option key={v.id} value={v.id}>{v.name}</option>
          ))}
        </select>
      </label>
      <label className="block text-sm font-medium">
        Screen / hall name
        <input required maxLength={60} value={name} onChange={(e) => setName(e.target.value)} className={input} />
      </label>
      <div>
        <p className="text-sm font-medium">Seat categories</p>
        <CategoryEditor value={cats} onChange={setCats} />
      </div>
      <div>
        <p className="text-sm font-medium">Rows (front row first)</p>
        <div className="mt-2 grid grid-cols-[2.5rem_3.5rem_1fr_4.5rem_1.5rem] gap-1.5 text-xs text-muted">
          <span>Row</span><span>Seats</span><span>Category</span><span>Aisle after</span><span />
        </div>
        {rows.map((r, i) => (
          <div key={i} className="mt-1.5 grid grid-cols-[2.5rem_3.5rem_1fr_4.5rem_1.5rem] gap-1.5">
            <input aria-label="Row label" value={r.label} maxLength={2} onChange={(e) => update(i, { label: e.target.value })} className="rounded-btn border border-line px-2 py-1 text-sm" />
            <input aria-label="Seats" type="number" min={1} max={40} value={r.seats} onChange={(e) => update(i, { seats: Number(e.target.value) })} className="rounded-btn border border-line px-2 py-1 text-sm" />
            <select aria-label="Category" value={r.category} onChange={(e) => update(i, { category: e.target.value })} className="rounded-btn border border-line px-1 py-1 text-sm">
              {cats.map((c) => (
                <option key={c.id} value={c.id}>{c.name}</option>
              ))}
            </select>
            <input aria-label="Aisles after seat numbers" placeholder="3, 9" value={r.aisles} onChange={(e) => update(i, { aisles: e.target.value })} className="rounded-btn border border-line px-2 py-1 text-sm" />
            <button type="button" aria-label={`Remove row ${r.label}`} onClick={() => setRows((rs) => rs.filter((_, j) => j !== i))} className="text-muted hover:text-danger">×</button>
          </div>
        ))}
        <button
          type="button"
          onClick={() => setRows((rs) => [...rs, { ...(rs[rs.length - 1] ?? { seats: 12, category: "classic", aisles: "" }), label: nextLabel(rs) }])}
          className="mt-2 text-sm text-primary"
        >
          + Add row
        </button>
        <p className="mt-1 text-xs text-muted">{total} seats</p>
      </div>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      <button disabled={busy || rows.length === 0} className={btn}>{busy ? "Saving…" : "Create screen"}</button>
    </form>
  );
}

// ---------- show ----------

export function ShowForm({ partnerId, screens, movies }: { partnerId: string; screens: Screen[]; movies: Movie[] }) {
  const router = useRouter();
  const [screenId, setScreenId] = useState(screens[0]?.id ?? "");
  const [movieId, setMovieId] = useState(movies[0]?.id ?? "");
  const [when, setWhen] = useState("");
  const [language, setLanguage] = useState("");
  const [format, setFormat] = useState("2D");
  const [cats, setCats] = useState<string[]>([]);
  const [layoutCats, setLayoutCats] = useState<LayoutCategory[]>([]);
  const [prices, setPrices] = useState<Record<string, string>>({ classic: "236", premium: "354", recliner: "708" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const movie = movies.find((m) => m.id === movieId);

  useEffect(() => {
    if (movie && !movie.languages.includes(language)) setLanguage(movie.languages[0] ?? "");
  }, [movie, language]);

  useEffect(() => {
    if (!screenId) return;
    browserApi.GET("/api/v1/partner/{partnerId}/screens/{screenId}", { params: { path: { partnerId, screenId } } }).then(({ data }) => {
      if (data) {
        setCats([...new Set(data.seats.map((s) => s.category))]);
        setLayoutCats(data.categories);
      }
    });
  }, [partnerId, screenId]);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (!when) return setError("Pick a start time");
    const body = {
      screen_id: screenId,
      movie_id: movieId,
      starts_at: `${when}:00+05:30`, // the input is IST wall-clock time
      language,
      format: format as "2D",
      prices: Object.fromEntries(cats.map((c) => [c, Math.round(Number(prices[c] ?? 0) * 100)])),
    };
    setBusy(true);
    const { data, error: err } = await browserApi
      .POST("/api/v1/partner/{partnerId}/shows", { params: { path: { partnerId } }, body })
      .catch(() => ({ data: undefined, error: netErr }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    router.refresh();
  }

  if (screens.length === 0) return <p className={card + " text-sm text-muted"}>Add a venue and a screen first.</p>;
  return (
    <form onSubmit={submit} className={card}>
      <h2 className="font-semibold">Schedule a show</h2>
      <label className="block text-sm font-medium">
        Screen
        <select value={screenId} onChange={(e) => setScreenId(e.target.value)} className={input}>
          {screens.map((s) => (
            <option key={s.id} value={s.id}>{s.venue_name}: {s.name}</option>
          ))}
        </select>
      </label>
      <label className="block text-sm font-medium">
        Movie
        <select value={movieId} onChange={(e) => setMovieId(e.target.value)} className={input}>
          {movies.map((m) => (
            <option key={m.id} value={m.id}>{m.title} ({m.duration_min} min)</option>
          ))}
        </select>
      </label>
      <label className="block text-sm font-medium">
        Starts (IST)
        <input type="datetime-local" required value={when} onChange={(e) => setWhen(e.target.value)} className={input} />
      </label>
      <div className="grid grid-cols-2 gap-3">
        <label className="block text-sm font-medium">
          Language
          <select value={language} onChange={(e) => setLanguage(e.target.value)} className={input}>
            {movie?.languages.map((l) => <option key={l}>{l}</option>)}
          </select>
        </label>
        <label className="block text-sm font-medium">
          Format
          <select value={format} onChange={(e) => setFormat(e.target.value)} className={input}>
            {["2D", "3D", "IMAX 2D", "IMAX 3D", "4DX"].map((f) => <option key={f}>{f}</option>)}
          </select>
        </label>
      </div>
      <fieldset>
        <legend className="text-sm font-medium">Ticket price per seat, ₹ including GST</legend>
        <p className="text-xs text-muted">Enter what the customer pays. GST (5% up to ₹100 before GST, 18% above) is included and split out on the ticket.</p>
        <div className="mt-1.5 grid grid-cols-3 gap-2">
          {cats.map((c) => (
            <label key={c} className="text-xs text-muted">
              {categoryName(c, layoutCats)}
              <input
                type="number" min={1} step="0.01" required value={prices[c] ?? ""}
                onChange={(e) => setPrices((p) => ({ ...p, [c]: e.target.value }))}
                className={input}
              />
              <PriceSplitHint rupees={prices[c]} />
            </label>
          ))}
        </div>
      </fieldset>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      <button disabled={busy || !movieId} className={btn}>{busy ? "Scheduling…" : "Schedule show"}</button>
    </form>
  );
}

export function CancelShowButton({ partnerId, showId, label }: { partnerId: string; showId: string; label: string }) {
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
      .POST("/api/v1/partner/{partnerId}/shows/{showId}/cancel", {
        params: { path: { partnerId, showId }, header: { "Idempotency-Key": key.current } },
        body: { reason },
      })
      .catch(() => ({ data: undefined, error: netErr }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    key.current = null;
    setOpen(false);
    router.refresh();
  }

  if (!open) {
    return (
      <button type="button" onClick={() => setOpen(true)} className="text-xs text-danger hover:underline">
        Cancel show
      </button>
    );
  }
  return (
    <div className="mt-2 w-full space-y-2 rounded-btn bg-danger/5 p-3 text-sm">
      <p>
        Cancel <span className="font-medium">{label}</span>? Every customer is refunded in full, including the convenience fee.
      </p>
      <input placeholder="Reason (shown to customers)" value={reason} onChange={(e) => setReason(e.target.value)} className={input} />
      {error && <p className="text-danger">{error}</p>}
      <div className="flex gap-2">
        <button type="button" disabled={busy || reason.trim().length < 3} onClick={submit} className="rounded-btn bg-danger px-3 py-1.5 font-medium text-white disabled:opacity-50">
          {busy ? "Cancelling…" : "Cancel show"}
        </button>
        <button type="button" onClick={() => setOpen(false)} className="px-3 py-1.5 text-muted">Keep</button>
      </div>
    </div>
  );
}

export function showLabel(movie: string, startsAt: string) {
  return `${movie}, ${formatShowDate(startsAt)} ${formatShowTime(startsAt)}`;
}

/** "₹200 + ₹36 GST (18%)" under a GST-inclusive price input. */
function PriceSplitHint({ rupees }: { rupees?: string }) {
  const paise = Math.round(Number(rupees ?? 0) * 100);
  if (!Number.isFinite(paise) || paise < 100) return null;
  const s = splitSeatPrice(paise);
  return (
    <span className="mt-1 block text-[11px] text-muted">
      {formatPaise(s.taxable)} + {formatPaise(s.gst)} GST ({s.rateBps / 100}%)
    </span>
  );
}
