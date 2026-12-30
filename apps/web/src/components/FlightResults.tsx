"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import {
  DEPARTURE_WINDOWS,
  flightTrip,
  formatPaise,
  formatShowDate,
  formatShowTime,
  groupFlightOffers,
  istHour,
  tripDuration,
  type FlightOffer,
} from "@bookmyseat/types";

type Sort = "price" | "departure" | "duration";

/** One day's flights: filters (stops, airline, time, refundable), sorting, and every fare of each flight. */
export function FlightResults({ offers, travellers }: { offers: FlightOffer[]; travellers: number }) {
  const [nonStop, setNonStop] = useState(false);
  const [refundable, setRefundable] = useState(false);
  const [carriers, setCarriers] = useState<Set<string>>(new Set());
  const [windows, setWindows] = useState<Set<string>>(new Set());
  const [sort, setSort] = useState<Sort>("price");

  const airlines = useMemo(() => [...new Map(offers.map((o) => [o.carrier_code, o.carrier]))].sort((a, b) => a[1].localeCompare(b[1])), [offers]);
  const total = useMemo(() => groupFlightOffers(offers).length, [offers]);
  const groups = useMemo(() => {
    const out = groupFlightOffers(
      offers.filter((o) => {
        if (nonStop && o.segments.length > 1) return false;
        if (refundable && !o.rules.refundable) return false;
        if (carriers.size > 0 && !carriers.has(o.carrier_code)) return false;
        if (windows.size > 0) {
          const h = istHour(o.segments[0]!.departs_at);
          if (!DEPARTURE_WINDOWS.some((w) => windows.has(w.key) && h >= w.from && h < w.to)) return false;
        }
        return true;
      }),
    ).map((g) => ({ ...g, trip: flightTrip(g.offers[0]!.segments), from: g.offers[0]!.total_paise }));
    const dep = (g: (typeof out)[number]) => Date.parse(g.trip.departsAt);
    const len = (g: (typeof out)[number]) => Date.parse(g.trip.arrivesAt) - dep(g);
    const by: Record<Sort, (a: (typeof out)[number], b: (typeof out)[number]) => number> = {
      price: (a, b) => a.from - b.from || dep(a) - dep(b),
      departure: (a, b) => dep(a) - dep(b),
      duration: (a, b) => len(a) - len(b) || a.from - b.from,
    };
    return out.sort(by[sort]);
  }, [offers, nonStop, refundable, carriers, windows, sort]);

  const flip = (set: Set<string>, v: string) => {
    const n = new Set(set);
    if (!n.delete(v)) n.add(v);
    return n;
  };
  const chip = (on: boolean) =>
    `rounded-full border px-3 py-1 text-sm transition ${on ? "border-ink bg-ink text-surface" : "border-line bg-surface hover:border-ink"}`;
  const heading = "text-xs font-medium uppercase tracking-wide text-muted";

  return (
    <div className="grid gap-6 lg:grid-cols-[220px_1fr]">
      <aside className="space-y-4 text-sm">
        <div>
          <h2 className={heading}>Show only</h2>
          <div className="mt-2 flex flex-wrap gap-2">
            <button type="button" aria-pressed={nonStop} onClick={() => setNonStop(!nonStop)} className={chip(nonStop)}>Non-stop</button>
            <button type="button" aria-pressed={refundable} onClick={() => setRefundable(!refundable)} className={chip(refundable)}>Refundable</button>
          </div>
        </div>
        <div>
          <h2 className={heading}>Departure</h2>
          <div className="mt-2 flex flex-wrap gap-2">
            {DEPARTURE_WINDOWS.map((w) => (
              <button key={w.key} type="button" aria-pressed={windows.has(w.key)} onClick={() => setWindows((s) => flip(s, w.key))} className={chip(windows.has(w.key))}>
                {w.label}
              </button>
            ))}
          </div>
        </div>
        <div>
          <h2 className={heading}>Airline</h2>
          <div className="mt-2 flex flex-wrap gap-2">
            {airlines.map(([code, name]) => (
              <button key={code} type="button" aria-pressed={carriers.has(code)} onClick={() => setCarriers((s) => flip(s, code))} className={chip(carriers.has(code))}>
                {name}
              </button>
            ))}
          </div>
        </div>
        <label className="block">
          <span className={heading}>Sort by</span>
          <select value={sort} onChange={(e) => setSort(e.target.value as Sort)} className="mt-2 w-full rounded-btn border border-line bg-surface px-3 py-2">
            <option value="price">Price (lowest)</option>
            <option value="departure">Departure (earliest)</option>
            <option value="duration">Duration (shortest)</option>
          </select>
        </label>
      </aside>

      <div className="space-y-3">
        <p className="text-sm text-muted">
          {groups.length} of {total} flights · prices are for {travellers === 1 ? "1 traveller" : `all ${travellers} travellers`}, taxes included
        </p>
        {groups.length === 0 && (
          <p className="rounded-card border border-dashed border-line bg-surface p-6 text-center text-sm text-muted">No flights match these filters.</p>
        )}
        <ul className="space-y-3">
          {groups.map(({ key, offers: fares, trip: t }) => (
            <li key={key} className="rounded-card border border-line bg-surface p-4 shadow-card">
              <p className="font-semibold">{fares[0]!.carrier}</p>
              <p className="text-xs text-muted">{t.numbers}</p>
              <div className="mt-3 flex flex-wrap items-center gap-x-6 gap-y-2">
                <div>
                  <p className="text-lg font-semibold">{formatShowTime(t.departsAt)}</p>
                  <p className="text-xs text-muted">{t.first.from}{t.first.from_terminal && ` · Terminal ${t.first.from_terminal}`}</p>
                </div>
                <p className="text-center text-xs text-muted">
                  {tripDuration(t.departsAt, t.arrivesAt)}
                  <span className="block">{t.stopsLabel}</span>
                </p>
                <div>
                  <p className="text-lg font-semibold">
                    {formatShowTime(t.arrivesAt)}
                    {formatShowDate(t.arrivesAt) !== formatShowDate(t.departsAt) && (
                      <span className="ml-1 text-xs font-normal text-muted">{formatShowDate(t.arrivesAt)}</span>
                    )}
                  </p>
                  <p className="text-xs text-muted">{t.last.to}{t.last.to_terminal && ` · Terminal ${t.last.to_terminal}`}</p>
                </div>
              </div>
              <ul className="mt-3 divide-y divide-line border-t border-line">
                {fares.map((o) => (
                  <li key={o.id} className="flex flex-wrap items-center justify-between gap-3 py-3 last:pb-0">
                    <div className="text-sm">
                      <span className="font-medium">{o.fare_name}</span>
                      <span className="block text-xs text-muted">
                        {o.rules.refundable ? "Refundable, less the airline's charge" : "Non-refundable (airport fees come back)"} · {o.baggage.checkin_kg} kg check-in, {o.baggage.cabin_kg} kg cabin
                      </span>
                      {o.seats_left < 6 && <span className="text-xs text-danger">{o.seats_left} seats left at this fare</span>}
                    </div>
                    <div className="flex items-center gap-4">
                      <span className="text-lg font-semibold">{formatPaise(o.total_paise)}</span>
                      <Link
                        href={`/flights/book/${encodeURIComponent(o.id)}`}
                        prefetch={false}
                        aria-label={`Choose ${o.fare_name} on ${t.numbers}, ${formatPaise(o.total_paise)}`}
                        className="rounded-btn bg-primary px-4 py-2 text-sm font-medium text-primary-fg hover:bg-primary-hover"
                      >
                        Choose
                      </Link>
                    </div>
                  </li>
                ))}
              </ul>
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}
