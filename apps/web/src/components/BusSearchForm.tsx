"use client";

import { useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import { BUS_MAX_ADVANCE_DAYS, istToday, type BusCity } from "@bookmyseat/types";

type Props = { cities: BusCity[]; from?: string; to?: string; date?: string; compact?: boolean };

/** From / To / date. Dates are IST days, today to 60 days ahead (the API's window). */
export function BusSearchForm({ cities, from: f0 = "", to: t0 = "", date: d0, compact }: Props) {
  const router = useRouter();
  const today = istToday();
  const [from, setFrom] = useState(f0);
  const [to, setTo] = useState(t0);
  const [date, setDate] = useState(d0 ?? istToday(1));
  const [error, setError] = useState<string | null>(null);
  const popular = cities.filter((c) => c.popular);
  const others = cities.filter((c) => !c.popular);

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!from || !to) return setError("Pick where you're leaving from and going to");
    if (from === to) return setError("Pick two different cities");
    setError(null);
    router.push(`/bus/results?${new URLSearchParams({ from, to, date })}`);
  }

  const select = (label: string, value: string, set: (v: string) => void) => (
    <label className="flex-1 text-sm">
      <span className="text-xs text-muted">{label}</span>
      <select
        value={value}
        onChange={(e) => set(e.target.value)}
        required
        className="mt-1 w-full rounded-btn border border-line bg-surface px-3 py-2 outline-none focus:border-primary"
      >
        <option value="">Choose a city</option>
        <optgroup label="Popular">
          {popular.map((c) => (
            <option key={c.id} value={c.id}>{c.name}</option>
          ))}
        </optgroup>
        <optgroup label="All cities">
          {others.map((c) => (
            <option key={c.id} value={c.id}>{c.name}, {c.state}</option>
          ))}
        </optgroup>
      </select>
    </label>
  );

  return (
    <form
      onSubmit={submit}
      className={`flex flex-col gap-3 rounded-card border border-line bg-surface shadow-card sm:flex-row sm:items-end ${compact ? "p-3" : "p-5"}`}
    >
      {select("From", from, setFrom)}
      <button
        type="button"
        onClick={() => { setFrom(to); setTo(from); }}
        aria-label="Swap from and to"
        className="self-center rounded-full border border-line px-3 py-2 text-sm text-muted hover:text-ink sm:self-end"
      >
        ⇄
      </button>
      {select("To", to, setTo)}
      <label className="text-sm">
        <span className="text-xs text-muted">Date of travel</span>
        <input
          type="date"
          value={date}
          min={today}
          max={istToday(BUS_MAX_ADVANCE_DAYS)}
          onChange={(e) => setDate(e.target.value)}
          required
          className="mt-1 block w-full rounded-btn border border-line bg-surface px-3 py-2 outline-none focus:border-primary"
        />
      </label>
      <button type="submit" className="rounded-btn bg-primary px-5 py-2.5 font-medium text-primary-fg hover:bg-primary-hover">
        Search buses
      </button>
      {error && <p role="alert" className="text-sm text-danger sm:basis-full">{error}</p>}
    </form>
  );
}
