"use client";

import { useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import {
  apiErrorMessage,
  clockLabel,
  formatDateOnly,
  gstRateLabel,
  istToday,
  parseClock,
  WEEKDAY_KEYS,
  WEEKDAY_NAMES,
  type Cuisine,
  type GSTRate,
  type OpeningHours,
  type OpeningPeriod,
  type PartnerRestaurant,
  type PolicyTier,
  type RestaurantInput,
  type SlotOverride,
  type SlotRule,
  type Venue,
} from "@bookmyseat/types";
import { browserApi } from "@bookmyseat/web-core/client";
import { btnCls, cardCls, input, netErrBody } from "@/components/InventoryForms";

type Msg = { ok: boolean; text: string } | null;

// Display order Monday first; the API's weekday numbers are 0 = Sunday.
const DAY_ORDER = [1, 2, 3, 4, 5, 6, 0];
const dayKey = (wd: number): string => WEEKDAY_KEYS[wd] ?? "sun";
const dayName = (wd: number): string => WEEKDAY_NAMES[wd] ?? "";
type Interval = SlotRule["interval_min"];

/** <input type="time"> can't show 24:00: midnight closing is "00:00" there. */
const toTimeInput = (min: number) => clockLabel(min % 1440);
const fromTimeInput = (v: string, isClose: boolean) => {
  const m = parseClock(v);
  if (m === null) return null;
  return isClose && m === 0 ? 1440 : m;
};

const rupeesToPaise = (v: string) => Math.round(Number(v || "0") * 100);
const paiseToRupees = (p: number | undefined) => (p ? String(p / 100) : "");

// ---------- opening hours ----------

function HoursEditor({ value, onChange }: { value: OpeningHours; onChange: (h: OpeningHours) => void }) {
  const set = (key: string, periods: OpeningPeriod[]) => onChange({ ...value, [key]: periods });
  return (
    <fieldset className="space-y-2">
      <legend className="text-sm font-medium">Opening hours (IST)</legend>
      <p className="text-xs text-muted">Up to 3 periods a day. Slot rules must sit inside these hours. A day with no period is closed.</p>
      {DAY_ORDER.map((wd) => {
        const key = dayKey(wd);
        const periods = value[key] ?? [];
        return (
          <div key={key} className="flex flex-wrap items-center gap-2 text-sm">
            <span className="w-24 font-medium">{dayName(wd)}</span>
            {periods.length === 0 && <span className="text-muted">Closed</span>}
            {periods.map((p, i) => (
              <span key={i} className="flex items-center gap-1">
                <input
                  type="time"
                  aria-label={`${dayName(wd)} opens`}
                  value={toTimeInput(p.open)}
                  onChange={(e) => {
                    const v = fromTimeInput(e.target.value, false);
                    if (v !== null) set(key, periods.map((x, j) => (j === i ? { ...x, open: v } : x)));
                  }}
                  className="rounded-btn border border-line px-2 py-1"
                />
                –
                <input
                  type="time"
                  aria-label={`${dayName(wd)} closes`}
                  value={toTimeInput(p.close)}
                  onChange={(e) => {
                    const v = fromTimeInput(e.target.value, true);
                    if (v !== null) set(key, periods.map((x, j) => (j === i ? { ...x, close: v } : x)));
                  }}
                  className="rounded-btn border border-line px-2 py-1"
                />
                <button type="button" aria-label="Remove period" onClick={() => set(key, periods.filter((_, j) => j !== i))} className="px-1 text-muted hover:text-danger">
                  ×
                </button>
              </span>
            ))}
            {periods.length < 3 && (
              <button type="button" onClick={() => set(key, [...periods, { open: 19 * 60, close: 23 * 60 }])} className="text-primary">
                + period
              </button>
            )}
          </div>
        );
      })}
      <button
        type="button"
        onClick={() => onChange(Object.fromEntries(WEEKDAY_KEYS.map((k) => [k, value.mon ?? []])))}
        className="text-sm text-primary"
      >
        Copy Monday to every day
      </button>
    </fieldset>
  );
}

function PolicyEditor({ tiers, onChange }: { tiers: PolicyTier[]; onChange: (t: PolicyTier[]) => void }) {
  return (
    <fieldset>
      <legend className="text-sm font-medium">Deposit refunds when the guest cancels</legend>
      <p className="text-xs text-muted">Share of the deposit refunded when cancelled at least this long before the slot. Later cancellations get nothing back.</p>
      {tiers.map((t, i) => (
        <div key={i} className="mt-1.5 flex items-center gap-2 text-sm">
          <input
            aria-label="Refund percent"
            type="number"
            min={1}
            max={100}
            value={t.refund_bps / 100}
            onChange={(e) => onChange(tiers.map((x, j) => (j === i ? { ...x, refund_bps: Math.round(Number(e.target.value) * 100) } : x)))}
            className="w-16 rounded-btn border border-line px-2 py-1"
          />
          % refund up to
          <input
            aria-label="Hours before"
            type="number"
            min={1}
            max={720}
            value={t.hours_before}
            onChange={(e) => onChange(tiers.map((x, j) => (j === i ? { ...x, hours_before: Number(e.target.value) } : x)))}
            className="w-16 rounded-btn border border-line px-2 py-1"
          />
          hours before
          <button type="button" aria-label="Remove tier" onClick={() => onChange(tiers.filter((_, j) => j !== i))} className="text-muted hover:text-danger">
            ×
          </button>
        </div>
      ))}
      {tiers.length < 5 && (
        <button type="button" onClick={() => onChange([...tiers, { hours_before: 4, refund_bps: 5000 }])} className="mt-1.5 text-sm text-primary">
          + Add a tier
        </button>
      )}
    </fieldset>
  );
}

// ---------- create / edit ----------

const DEFAULT_HOURS: OpeningHours = Object.fromEntries(
  WEEKDAY_KEYS.map((k) => [k, [{ open: 12 * 60, close: 15 * 60 + 30 }, { open: 19 * 60, close: 23 * 60 + 30 }]]),
);

export function RestaurantForm({
  partnerId,
  restaurant,
  venues,
  cuisines,
  gstRates,
}: {
  partnerId: string;
  /** Edit mode; the content shown is the pending revision's when there is one. */
  restaurant?: PartnerRestaurant;
  /** Create mode: the partner's restaurant venues without a restaurant yet. */
  venues?: Venue[];
  cuisines: Cuisine[];
  gstRates: GSTRate[];
}) {
  const router = useRouter();
  const r = restaurant;
  const live = r?.status === "published";
  const [venueId, setVenueId] = useState(venues?.[0]?.id ?? "");
  const [name, setName] = useState(r?.name ?? "");
  const [description, setDescription] = useState(r?.description ?? "");
  const [picked, setPicked] = useState<string[]>(r?.cuisines ?? []);
  const [photos, setPhotos] = useState((r?.photos ?? []).join("\n"));
  const [cost, setCost] = useState(paiseToRupees(r?.cost_for_two_paise) || "1200");
  const [veg, setVeg] = useState(r?.veg_only ?? false);
  const [amenities, setAmenities] = useState((r?.amenities ?? []).join(", "));
  const [hours, setHours] = useState<OpeningHours>(r?.opening_hours ?? DEFAULT_HOURS);
  const [mode, setMode] = useState<"free" | "deposit">(r?.reservation_mode ?? "free");
  const [deposit, setDeposit] = useState(paiseToRupees(r?.deposit_per_cover_paise) || "300");
  const [gst, setGst] = useState(String(r?.deposit_gst_rate_bps ?? 0));
  const [tiers, setTiers] = useState<PolicyTier[]>(r?.cancellation_policy.tiers ?? [{ hours_before: 24, refund_bps: 10000 }]);
  const [maxParty, setMaxParty] = useState(String(r?.max_party_size ?? 20));
  const [lead, setLead] = useState(String(r?.booking_lead_min ?? 30));
  const [dining, setDining] = useState(String(r?.dining_duration_min ?? 90));
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<Msg>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setMsg(null);
    const photoList = photos.split("\n").map((p) => p.trim()).filter(Boolean);
    if (photoList.length > 8) return setMsg({ ok: false, text: "At most 8 photos" });
    if (photoList.some((p) => !p.startsWith("https://"))) return setMsg({ ok: false, text: "Photo links must start with https://" });
    const body: RestaurantInput = {
      ...(r ? {} : { venue_id: venueId }),
      name,
      description,
      cuisines: picked,
      photos: photoList,
      cost_for_two_paise: rupeesToPaise(cost),
      veg_only: veg,
      amenities: amenities.split(",").map((a) => a.trim()).filter(Boolean),
      opening_hours: hours,
      reservation_mode: mode,
      deposit_per_cover_paise: mode === "deposit" ? rupeesToPaise(deposit) : 0,
      deposit_gst_rate_bps: Number(gst),
      cancellation_policy: { tiers: mode === "deposit" ? tiers : [] },
      max_party_size: Number(maxParty) || 20,
      booking_lead_min: Number(lead),
      dining_duration_min: Number(dining) || 90,
    };
    setBusy(true);
    if (!r) {
      const { data, error } = await browserApi
        .POST("/api/v1/partner/{partnerId}/restaurants", { params: { path: { partnerId } }, body })
        .catch(() => ({ data: undefined, error: netErrBody }));
      setBusy(false);
      if (!data) return setMsg({ ok: false, text: apiErrorMessage(error) });
      router.push(`/p/${partnerId}/restaurants/${data.restaurant.id}`);
      return;
    }
    const { data, error, response } = await browserApi
      .PUT("/api/v1/partner/{partnerId}/restaurants/{restaurantId}", { params: { path: { partnerId, restaurantId: r.id } }, body })
      .catch(() => ({ data: undefined, error: netErrBody, response: undefined }));
    setBusy(false);
    if (!data) return setMsg({ ok: false, text: apiErrorMessage(error) });
    setMsg({
      ok: true,
      text:
        response?.status === 202
          ? "Settings saved. The name, description, cuisines or photos change was sent for review: customers see the approved version until then."
          : "Saved.",
    });
    router.refresh();
  }

  if (!r && (venues ?? []).length === 0) {
    return (
      <p className={`${cardCls} text-sm text-muted`}>
        Add a venue of type <strong>Restaurant</strong> under Venues &amp; layouts first (one restaurant per venue).
      </p>
    );
  }
  return (
    <form onSubmit={submit} className={cardCls}>
      <h3 className="font-semibold">{r ? "Restaurant details" : "Add a restaurant"}</h3>
      {live && (
        <p className="rounded-btn bg-primary/5 px-3 py-2 text-xs text-primary">
          This restaurant is live. Changes to the name, description, cuisines or photos are reviewed before they go public. Hours, prices and
          booking settings apply at once.
        </p>
      )}
      {!r && (
        <label className="block text-sm font-medium">
          Venue
          <select value={venueId} onChange={(e) => setVenueId(e.target.value)} className={input}>
            {(venues ?? []).map((v) => (
              <option key={v.id} value={v.id}>
                {v.name} ({v.city_name})
              </option>
            ))}
          </select>
        </label>
      )}
      <label className="block text-sm font-medium">
        Name
        <input required minLength={2} maxLength={120} value={name} onChange={(e) => setName(e.target.value)} className={input} />
      </label>
      <label className="block text-sm font-medium">
        Description
        <textarea rows={3} maxLength={3000} value={description} onChange={(e) => setDescription(e.target.value)} className={input} />
      </label>
      <fieldset>
        <legend className="text-sm font-medium">Cuisines <span className="font-normal text-muted">(up to 8)</span></legend>
        <div className="mt-1.5 flex flex-wrap gap-1.5">
          {cuisines.map((c) => {
            const on = picked.includes(c.slug);
            return (
              <button
                key={c.slug}
                type="button"
                aria-pressed={on}
                disabled={!on && picked.length >= 8}
                onClick={() => setPicked((p) => (on ? p.filter((x) => x !== c.slug) : [...p, c.slug]))}
                className={`rounded-full border px-2.5 py-1 text-xs ${on ? "border-primary bg-primary/10 text-primary" : "border-line text-muted"} disabled:opacity-40`}
              >
                {c.name}
              </button>
            );
          })}
        </div>
      </fieldset>
      <label className="block text-sm font-medium">
        Photo links <span className="font-normal text-muted">(https, one per line, up to 8)</span>
        <textarea rows={2} value={photos} onChange={(e) => setPhotos(e.target.value)} className={input} />
      </label>
      <div className="grid grid-cols-2 gap-3">
        <label className="block text-sm font-medium">
          Cost for two (₹)
          <input type="number" required min={100} max={100000} value={cost} onChange={(e) => setCost(e.target.value)} className={input} />
        </label>
        <label className="mt-6 flex items-center gap-2 text-sm font-medium">
          <input type="checkbox" checked={veg} onChange={(e) => setVeg(e.target.checked)} /> Pure veg
        </label>
      </div>
      <label className="block text-sm font-medium">
        Amenities <span className="font-normal text-muted">(comma separated)</span>
        <input value={amenities} onChange={(e) => setAmenities(e.target.value)} className={input} />
      </label>
      <HoursEditor value={hours} onChange={setHours} />
      <fieldset className="space-y-2">
        <legend className="text-sm font-medium">Reservations</legend>
        <label className="flex items-center gap-2 text-sm">
          <input type="radio" checked={mode === "free"} onChange={() => setMode("free")} /> Free: confirmed at once, guests can cancel until 30 minutes before
        </label>
        <label className="flex items-center gap-2 text-sm">
          <input type="radio" checked={mode === "deposit"} onChange={() => setMode("deposit")} /> Deposit per person, paid online and deducted from the bill
        </label>
      </fieldset>
      {mode === "deposit" && (
        <>
          <div className="grid grid-cols-2 gap-3">
            <label className="block text-sm font-medium">
              Deposit per person (₹)
              <input type="number" required min={1} max={10000} value={deposit} onChange={(e) => setDeposit(e.target.value)} className={input} />
            </label>
            <label className="block text-sm font-medium">
              GST on the deposit
              <select value={gst} onChange={(e) => setGst(e.target.value)} className={input}>
                {gstRates.map((g) => (
                  <option key={g.rate_bps} value={g.rate_bps}>
                    {g.label || gstRateLabel(g.rate_bps)}
                  </option>
                ))}
              </select>
            </label>
          </div>
          <p className="text-xs text-muted">
            BookMySeat collects the deposit on your behalf and pays it out after the slot, minus commission. The guest pays the rest of the bill at the restaurant.
          </p>
          <PolicyEditor tiers={tiers} onChange={setTiers} />
        </>
      )}
      <div className="grid grid-cols-3 gap-3">
        <label className="block text-sm font-medium">
          Max party
          <input type="number" min={1} max={20} value={maxParty} onChange={(e) => setMaxParty(e.target.value)} className={input} />
        </label>
        <label className="block text-sm font-medium">
          Book until (min before)
          <input type="number" min={0} max={1440} value={lead} onChange={(e) => setLead(e.target.value)} className={input} />
        </label>
        <label className="block text-sm font-medium">
          Table time (min)
          <input type="number" min={15} max={480} value={dining} onChange={(e) => setDining(e.target.value)} className={input} />
        </label>
      </div>
      {msg && <p role="status" className={`text-sm ${msg.ok ? "text-success" : "text-danger"}`}>{msg.text}</p>}
      <button disabled={busy} className={btnCls}>{busy ? "Saving…" : r ? "Save" : "Create draft"}</button>
    </form>
  );
}

export function SubmitRestaurantButton({ partnerId, restaurantId }: { partnerId: string; restaurantId: string }) {
  const router = useRouter();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function submit() {
    setBusy(true);
    setError(null);
    const { data, error: err } = await browserApi
      .POST("/api/v1/partner/{partnerId}/restaurants/{restaurantId}/submit", { params: { path: { partnerId, restaurantId } } })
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

// ---------- slot rules ----------

type RuleDraft = { weekday: number; start: string; end: string; interval: Interval; covers: string; offer: string };

const toDraft = (r: SlotRule): RuleDraft => ({
  weekday: r.weekday,
  start: toTimeInput(r.start_min),
  end: toTimeInput(r.end_min),
  interval: r.interval_min,
  covers: String(r.covers_per_slot),
  offer: r.offer_text ?? "",
});

export function SlotRulesEditor({
  partnerId,
  restaurantId,
  initial,
  hours,
}: {
  partnerId: string;
  restaurantId: string;
  initial: SlotRule[];
  hours: OpeningHours;
}) {
  const router = useRouter();
  const [rows, setRows] = useState<RuleDraft[]>(initial.map(toDraft));
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<Msg>(null);
  const update = (i: number, patch: Partial<RuleDraft>) => setRows((rs) => rs.map((r, j) => (j === i ? { ...r, ...patch } : r)));

  // One rule per opening period on every open day (a quick start).
  function fillFromHours() {
    const out: RuleDraft[] = [];
    for (const wd of DAY_ORDER) {
      for (const p of hours[dayKey(wd)] ?? []) {
        const end = Math.max(p.open + 30, p.close - 30); // last seating 30 minutes before closing
        out.push({ weekday: wd, start: toTimeInput(p.open), end: toTimeInput(Math.min(end, p.close)), interval: 30, covers: "10", offer: "" });
      }
    }
    setRows(out);
  }

  async function save() {
    setMsg(null);
    const rules: SlotRule[] = [];
    for (const r of rows) {
      const start = fromTimeInput(r.start, false);
      const end = fromTimeInput(r.end, true);
      if (start === null || end === null) return setMsg({ ok: false, text: `${dayName(r.weekday)}: enter start and end times` });
      rules.push({
        weekday: r.weekday,
        start_min: start,
        end_min: end,
        interval_min: r.interval,
        covers_per_slot: Number(r.covers) || 1,
        offer_text: r.offer.trim() || null,
      });
    }
    setBusy(true);
    const { data, error } = await browserApi
      .PUT("/api/v1/partner/{partnerId}/restaurants/{restaurantId}/slot-rules", {
        params: { path: { partnerId, restaurantId } },
        body: { rules },
      })
      .catch(() => ({ data: undefined, error: netErrBody }));
    setBusy(false);
    if (!data) return setMsg({ ok: false, text: apiErrorMessage(error) });
    setRows(data.slot_rules.map(toDraft));
    setMsg({ ok: true, text: "Saved. Slots for the next 14 days were updated; slots that already have reservations are kept." });
    router.refresh();
  }

  return (
    <div className={cardCls}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-semibold">Slot rules</h3>
        <button type="button" onClick={fillFromHours} className="text-sm text-primary">Fill from opening hours</button>
      </div>
      <p className="text-xs text-muted">
        A slot starts every interval from the start time until before the end time, with this many covers (guests). Each rule must sit inside one
        opening period of its day.
      </p>
      {rows.length === 0 && <p className="text-sm text-muted">No rules yet: guests can&apos;t book until you add one.</p>}
      <div className="space-y-2">
        {rows.map((r, i) => (
          <div key={i} className="flex flex-wrap items-center gap-2 text-sm">
            <select aria-label="Day" value={r.weekday} onChange={(e) => update(i, { weekday: Number(e.target.value) })} className="rounded-btn border border-line px-2 py-1">
              {DAY_ORDER.map((wd) => (
                <option key={wd} value={wd}>{dayName(wd)}</option>
              ))}
            </select>
            <input type="time" aria-label="First slot" value={r.start} onChange={(e) => update(i, { start: e.target.value })} className="rounded-btn border border-line px-2 py-1" />
            –
            <input type="time" aria-label="Until" value={r.end} onChange={(e) => update(i, { end: e.target.value })} className="rounded-btn border border-line px-2 py-1" />
            every
            <select aria-label="Interval" value={r.interval} onChange={(e) => update(i, { interval: Number(e.target.value) as Interval })} className="rounded-btn border border-line px-2 py-1">
              {[15, 30, 45, 60, 90, 120].map((m) => (
                <option key={m} value={m}>{m} min</option>
              ))}
            </select>
            <input type="number" aria-label="Covers per slot" min={1} max={500} value={r.covers} onChange={(e) => update(i, { covers: e.target.value })} className="w-16 rounded-btn border border-line px-2 py-1" />
            covers
            <input aria-label="Offer" maxLength={80} placeholder="Offer (optional)" value={r.offer} onChange={(e) => update(i, { offer: e.target.value })} className="min-w-40 flex-1 rounded-btn border border-line px-2 py-1" />
            <button type="button" aria-label="Remove rule" onClick={() => setRows((rs) => rs.filter((_, j) => j !== i))} className="px-1 text-muted hover:text-danger">×</button>
          </div>
        ))}
      </div>
      <button
        type="button"
        onClick={() => setRows((rs) => [...rs, { weekday: 1, start: "19:00", end: "22:30", interval: 30, covers: "10", offer: "" }])}
        className="text-sm text-primary"
      >
        + Add a rule
      </button>
      {msg && <p role="status" className={`text-sm ${msg.ok ? "text-success" : "text-danger"}`}>{msg.text}</p>}
      <button type="button" disabled={busy} onClick={save} className={btnCls}>{busy ? "Saving…" : "Save rules"}</button>
    </div>
  );
}

// ---------- date overrides ----------

export function OverridesForm({ partnerId, restaurantId, overrides }: { partnerId: string; restaurantId: string; overrides: SlotOverride[] }) {
  const router = useRouter();
  const [date, setDate] = useState(istToday(1));
  const [closed, setClosed] = useState(true);
  const [covers, setCovers] = useState("6");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<Msg>(null);

  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setMsg(null);
    const { data, error } = await browserApi
      .PUT("/api/v1/partner/{partnerId}/restaurants/{restaurantId}/overrides/{date}", {
        params: { path: { partnerId, restaurantId, date } },
        body: closed ? { closed: true, note } : { closed: false, covers_per_slot: Number(covers), note },
      })
      .catch(() => ({ data: undefined, error: netErrBody }));
    setBusy(false);
    if (!data) return setMsg({ ok: false, text: apiErrorMessage(error) });
    setMsg({ ok: true, text: "Saved. Slots that already have reservations are kept." });
    setNote("");
    router.refresh();
  }

  async function remove(d: string) {
    setBusy(true);
    await browserApi
      .DELETE("/api/v1/partner/{partnerId}/restaurants/{restaurantId}/overrides/{date}", { params: { path: { partnerId, restaurantId, date: d } } })
      .catch(() => undefined);
    setBusy(false);
    router.refresh();
  }

  return (
    <form onSubmit={save} className={cardCls}>
      <h3 className="font-semibold">Holidays &amp; capacity changes</h3>
      <p className="text-xs text-muted">Close a whole day, or change every slot&apos;s covers on one date. This can&apos;t add slots outside your opening hours.</p>
      {overrides.length > 0 && (
        <ul className="divide-y divide-line rounded-btn border border-line text-sm">
          {overrides.map((o) => (
            <li key={o.date} className="flex items-center justify-between gap-2 px-3 py-2">
              <span>
                {formatDateOnly(o.date)}: {o.closed ? "Closed" : `${o.covers_per_slot} covers per slot`}
                {o.note && <span className="text-muted"> · {o.note}</span>}
              </span>
              <button type="button" disabled={busy} onClick={() => remove(o.date)} className="text-xs text-danger">Remove</button>
            </li>
          ))}
        </ul>
      )}
      <div className="grid grid-cols-2 gap-3">
        <label className="block text-sm font-medium">
          Date
          <input type="date" required min={istToday()} value={date} onChange={(e) => setDate(e.target.value)} className={input} />
        </label>
        <label className="block text-sm font-medium">
          Note
          <input maxLength={120} placeholder="e.g. Diwali" value={note} onChange={(e) => setNote(e.target.value)} className={input} />
        </label>
      </div>
      <div className="flex flex-wrap items-center gap-4 text-sm">
        <label className="flex items-center gap-1.5">
          <input type="radio" checked={closed} onChange={() => setClosed(true)} /> Closed all day
        </label>
        <label className="flex items-center gap-1.5">
          <input type="radio" checked={!closed} onChange={() => setClosed(false)} /> Covers per slot
          <input type="number" min={0} max={500} disabled={closed} value={covers} onChange={(e) => setCovers(e.target.value)} className="w-16 rounded-btn border border-line px-2 py-1" />
        </label>
      </div>
      {msg && <p role="status" className={`text-sm ${msg.ok ? "text-success" : "text-danger"}`}>{msg.text}</p>}
      <button disabled={busy} className={btnCls}>{busy ? "Saving…" : "Save date"}</button>
    </form>
  );
}

export const RESTAURANT_STATUS: Record<PartnerRestaurant["status"], { label: string; cls: string }> = {
  draft: { label: "Draft", cls: "bg-bg text-muted" },
  pending_review: { label: "In review", cls: "bg-warning/10 text-warning" },
  published: { label: "Live", cls: "bg-success/10 text-success" },
  rejected: { label: "Not approved", cls: "bg-danger/10 text-danger" },
  suspended: { label: "Suspended", cls: "bg-danger/10 text-danger" },
};
