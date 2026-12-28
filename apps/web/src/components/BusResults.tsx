"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import { DEPARTURE_WINDOWS, formatPaise, formatShowDate, formatShowTime, istHour, tripDuration, type BusTrip } from "@bookmyseat/types";

type Sort = "departure" | "price" | "duration" | "rating";
type Toggle = "ac" | "non_ac" | "sleeper" | "seater";

const TOGGLES: { key: Toggle; label: string }[] = [
  { key: "ac", label: "AC" },
  { key: "non_ac", label: "Non-AC" },
  { key: "sleeper", label: "Sleeper" },
  { key: "seater", label: "Seater" },
];

const minutes = (t: BusTrip) => Date.parse(t.arrives_at) - Date.parse(t.departs_at);

/** Filters (AC, sleeper/seater, departure time) and sorting over one day's buses. */
export function BusResults({ trips }: { trips: BusTrip[] }) {
  const [toggles, setToggles] = useState<Set<Toggle>>(new Set());
  const [windows, setWindows] = useState<Set<string>>(new Set());
  const [sort, setSort] = useState<Sort>("departure");

  const flip = <T,>(set: Set<T>, v: T) => {
    const n = new Set(set);
    if (n.has(v)) n.delete(v);
    else n.add(v);
    return n;
  };

  const shown = useMemo(() => {
    const has = (k: Toggle) => toggles.has(k);
    const out = trips.filter((t) => {
      // Within a pair (AC / Non-AC), picking both or neither means "any".
      if (has("ac") !== has("non_ac") && t.ac !== has("ac")) return false;
      if (has("sleeper") !== has("seater") && t.sleeper !== has("sleeper")) return false;
      if (windows.size > 0) {
        const h = istHour(t.departs_at);
        if (!DEPARTURE_WINDOWS.some((w) => windows.has(w.key) && h >= w.from && h < w.to)) return false;
      }
      return true;
    });
    const by: Record<Sort, (a: BusTrip, b: BusTrip) => number> = {
      departure: (a, b) => Date.parse(a.departs_at) - Date.parse(b.departs_at),
      price: (a, b) => a.fare_from_paise - b.fare_from_paise,
      duration: (a, b) => minutes(a) - minutes(b),
      rating: (a, b) => b.rating - a.rating,
    };
    return out.sort(by[sort]);
  }, [trips, toggles, windows, sort]);

  const chip = (on: boolean) =>
    `rounded-full border px-3 py-1 text-sm transition ${on ? "border-ink bg-ink text-surface" : "border-line bg-surface hover:border-ink"}`;

  return (
    <div className="grid gap-6 lg:grid-cols-[220px_1fr]">
      <aside className="space-y-4 text-sm">
        <div>
          <h2 className="text-xs font-medium uppercase tracking-wide text-muted">Bus type</h2>
          <div className="mt-2 flex flex-wrap gap-2">
            {TOGGLES.map((t) => (
              <button key={t.key} type="button" aria-pressed={toggles.has(t.key)} onClick={() => setToggles((s) => flip(s, t.key))} className={chip(toggles.has(t.key))}>
                {t.label}
              </button>
            ))}
          </div>
        </div>
        <div>
          <h2 className="text-xs font-medium uppercase tracking-wide text-muted">Departure</h2>
          <div className="mt-2 flex flex-wrap gap-2">
            {DEPARTURE_WINDOWS.map((w) => (
              <button key={w.key} type="button" aria-pressed={windows.has(w.key)} onClick={() => setWindows((s) => flip(s, w.key))} className={chip(windows.has(w.key))}>
                {w.label}
              </button>
            ))}
          </div>
        </div>
        <label className="block">
          <span className="text-xs font-medium uppercase tracking-wide text-muted">Sort by</span>
          <select value={sort} onChange={(e) => setSort(e.target.value as Sort)} className="mt-2 w-full rounded-btn border border-line bg-surface px-3 py-2">
            <option value="departure">Departure (earliest)</option>
            <option value="price">Price (lowest)</option>
            <option value="duration">Duration (shortest)</option>
            <option value="rating">Rating (highest)</option>
          </select>
        </label>
      </aside>

      <div className="space-y-3">
        <p className="text-sm text-muted">
          {shown.length} of {trips.length} buses
        </p>
        {shown.length === 0 && (
          <p className="rounded-card border border-dashed border-line bg-surface p-6 text-center text-sm text-muted">No buses match these filters.</p>
        )}
        <ul className="space-y-3">
          {shown.map((t) => {
            const soldOut = t.seats_available === 0;
            return (
              <li key={t.id} className="rounded-card border border-line bg-surface p-4 shadow-card">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div>
                    <p className="font-semibold">{t.operator}</p>
                    <p className="text-xs text-muted">{t.bus_type}</p>
                  </div>
                  <span className="rounded-full bg-success/10 px-2 py-0.5 text-xs font-medium text-success">★ {t.rating.toFixed(1)}</span>
                </div>
                <div className="mt-3 flex flex-wrap items-center gap-x-6 gap-y-2">
                  <div>
                    <p className="text-lg font-semibold">{formatShowTime(t.departs_at)}</p>
                    <p className="text-xs text-muted">{t.origin}</p>
                  </div>
                  <p className="text-xs text-muted">{tripDuration(t.departs_at, t.arrives_at)} →</p>
                  <div>
                    <p className="text-lg font-semibold">
                      {formatShowTime(t.arrives_at)}
                      {formatShowDate(t.arrives_at) !== formatShowDate(t.departs_at) && (
                        <span className="ml-1 text-xs font-normal text-muted">{formatShowDate(t.arrives_at)}</span>
                      )}
                    </p>
                    <p className="text-xs text-muted">{t.destination}</p>
                  </div>
                  <div className="ml-auto text-right">
                    <p className="text-xs text-muted">From</p>
                    <p className="text-lg font-semibold">{formatPaise(t.fare_from_paise)}</p>
                    <p className={`text-xs ${t.seats_available < 6 ? "text-danger" : "text-muted"}`}>
                      {soldOut ? "Sold out" : `${t.seats_available} seats left`}
                    </p>
                  </div>
                </div>
                <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-line pt-3">
                  <p className="text-xs text-muted">{t.amenities.join(" · ")}</p>
                  {soldOut ? (
                    <span className="rounded-btn bg-bg px-4 py-2 text-sm text-muted">Sold out</span>
                  ) : (
                    <Link href={`/bus/trip/${encodeURIComponent(t.id)}`} className="rounded-btn bg-primary px-4 py-2 text-sm font-medium text-primary-fg hover:bg-primary-hover">
                      View seats
                    </Link>
                  )}
                </div>
              </li>
            );
          })}
        </ul>
      </div>
    </div>
  );
}
