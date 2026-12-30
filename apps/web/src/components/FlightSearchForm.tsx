"use client";

import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import { CABIN_LABELS, FLIGHT_MAX_ADVANCE_DAYS, istToday, partyError, type Airport, type FlightCabin } from "@bookmyseat/types";
import { browserApi } from "@bookmyseat/web-core/client";

type Props = {
  popular: Airport[];
  from?: Airport | null;
  to?: Airport | null;
  date?: string;
  adults?: number;
  childCount?: number;
  infants?: number;
  cabin?: FlightCabin;
  compact?: boolean;
};

const field = "mt-1 block w-full rounded-btn border border-line bg-surface px-3 py-2 outline-none focus:border-primary";

/** From / To airports, date (today to 11 months ahead, IST), travellers and cabin. One way. */
export function FlightSearchForm({ popular, from: f0 = null, to: t0 = null, date: d0, adults: a0 = 1, childCount: c0 = 0, infants: i0 = 0, cabin: k0 = "economy", compact }: Props) {
  const router = useRouter();
  const [from, setFrom] = useState<Airport | null>(f0);
  const [to, setTo] = useState<Airport | null>(t0);
  const [date, setDate] = useState(d0 ?? istToday(1));
  const [adults, setAdults] = useState(a0);
  const [children, setChildren] = useState(c0);
  const [infants, setInfants] = useState(i0);
  const [cabin, setCabin] = useState<FlightCabin>(k0);
  const [error, setError] = useState<string | null>(null);

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!from || !to) return setError("Pick where you're flying from and to");
    if (from.code === to.code) return setError("Pick two different airports");
    const party = partyError(adults, children, infants);
    if (party) return setError(party);
    setError(null);
    const q = new URLSearchParams({ from: from.code, to: to.code, date, adults: String(adults), children: String(children), infants: String(infants), cabin });
    router.push(`/flights/results?${q}`);
  }

  const count = (label: string, hint: string, value: number, set: (n: number) => void, min: number) => (
    <label className="text-sm">
      <span className="text-xs text-muted">{label} <span className="whitespace-nowrap">({hint})</span></span>
      <select value={value} onChange={(e) => set(Number(e.target.value))} className={field}>
        {Array.from({ length: 10 - min }, (_, i) => i + min).map((n) => (
          <option key={n} value={n}>{n}</option>
        ))}
      </select>
    </label>
  );

  return (
    <form onSubmit={submit} className={`space-y-3 rounded-card border border-line bg-surface shadow-card ${compact ? "p-3" : "p-5"}`}>
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end">
        <AirportInput label="From" value={from} onChange={setFrom} popular={popular} />
        <button
          type="button"
          onClick={() => { setFrom(to); setTo(from); }}
          aria-label="Swap from and to"
          className="self-center rounded-full border border-line px-3 py-2 text-sm text-muted hover:text-ink sm:self-end"
        >
          ⇄
        </button>
        <AirportInput label="To" value={to} onChange={setTo} popular={popular} />
        <label className="text-sm">
          <span className="text-xs text-muted">Date of travel</span>
          <input type="date" value={date} min={istToday()} max={istToday(FLIGHT_MAX_ADVANCE_DAYS)} onChange={(e) => setDate(e.target.value)} required className={field} />
        </label>
      </div>
      <div className="grid grid-cols-2 items-end gap-3 sm:grid-cols-5">
        {count("Adults", "12+", adults, setAdults, 1)}
        {count("Children", "2-11", children, setChildren, 0)}
        {count("Infants", "under 2", infants, setInfants, 0)}
        <label className="text-sm">
          <span className="text-xs text-muted">Cabin</span>
          <select value={cabin} onChange={(e) => setCabin(e.target.value as FlightCabin)} className={field}>
            {(Object.keys(CABIN_LABELS) as FlightCabin[]).map((c) => (
              <option key={c} value={c}>{CABIN_LABELS[c]}</option>
            ))}
          </select>
        </label>
        <button type="submit" className="col-span-2 rounded-btn bg-primary px-5 py-2.5 font-medium text-primary-fg hover:bg-primary-hover sm:col-span-1">
          Search flights
        </button>
      </div>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
    </form>
  );
}

const airportText = (a: Airport | null) => (a ? `${a.city} (${a.code})` : "");

/** Type a city, airport or code; the list comes from the API (popular airports before typing). */
function AirportInput({ label, value, onChange, popular }: { label: string; value: Airport | null; onChange: (a: Airport | null) => void; popular: Airport[] }) {
  const id = useId();
  const [text, setText] = useState(airportText(value));
  const [open, setOpen] = useState(false);
  const [options, setOptions] = useState(popular);
  const [active, setActive] = useState(0);
  const [searching, setSearching] = useState(false);
  const typed = useRef(false);
  const enterPressed = useRef(false); // Enter before the answer arrived: pick the first match when it does

  // The value can change from outside (swap).
  useEffect(() => {
    if (!typed.current) setText(airportText(value));
  }, [value]);

  useEffect(() => {
    if (!typed.current || !text.trim()) {
      setOptions(popular);
      setSearching(false);
      return;
    }
    let stale = false;
    const t = setTimeout(async () => {
      const { data } = await browserApi.GET("/api/v1/flights/airports", { params: { query: { q: text.trim() } } }).catch(() => ({ data: undefined }));
      if (stale) return;
      setSearching(false);
      if (!data) return;
      setOptions(data.airports);
      setActive(0);
      const first = data.airports[0];
      if (enterPressed.current && first) pick(first);
      enterPressed.current = false;
    }, 200);
    return () => {
      stale = true;
      clearTimeout(t);
    };
    // pick only sets state and calls onChange (a state setter)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text, popular]);

  function pick(a: Airport) {
    typed.current = false;
    setText(airportText(a));
    onChange(a);
    setOpen(false);
  }

  return (
    <div className="relative flex-1 text-sm">
      <label htmlFor={id} className="text-xs text-muted">{label}</label>
      <input
        id={id}
        role="combobox"
        aria-expanded={open}
        aria-controls={`${id}-list`}
        aria-autocomplete="list"
        aria-activedescendant={open && options[active] ? `${id}-${options[active].code}` : undefined}
        autoComplete="off"
        placeholder="City or airport"
        value={text}
        onFocus={(e) => { e.target.select(); setOpen(true); }}
        onBlur={() => {
          setOpen(false);
          typed.current = false;
          enterPressed.current = false;
          setText(airportText(value));
        }}
        onChange={(e) => {
          typed.current = true;
          enterPressed.current = false;
          const q = e.target.value.trim().toLowerCase();
          setText(e.target.value);
          setOpen(true);
          // Never leave the old list up while the API answers: Enter would pick from it.
          setOptions(popular.filter((a) => [a.code, a.city, a.name].some((s) => s.toLowerCase().startsWith(q))));
          setActive(0);
          setSearching(q !== "");
        }}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown") { e.preventDefault(); setOpen(true); setActive((i) => Math.min(i + 1, options.length - 1)); }
          else if (e.key === "ArrowUp") { e.preventDefault(); setActive((i) => Math.max(i - 1, 0)); }
          else if (e.key === "Enter" && open && (searching || options[active])) {
            e.preventDefault();
            if (options[active]) pick(options[active]);
            else enterPressed.current = true;
          }
          else if (e.key === "Escape") setOpen(false);
        }}
        className={field}
      />
      {open && (
        <ul id={`${id}-list`} role="listbox" aria-label={label} className="absolute z-20 mt-1 max-h-72 w-full min-w-64 overflow-auto rounded-btn border border-line bg-surface shadow-card">
          {options.length === 0 && <li className="px-3 py-2 text-muted">{searching ? "Searching…" : "No airport found"}</li>}
          {options.map((a, i) => (
            <li
              key={a.code}
              id={`${id}-${a.code}`}
              role="option"
              aria-selected={i === active}
              onMouseDown={(e) => { e.preventDefault(); pick(a); }}
              onMouseEnter={() => setActive(i)}
              className={`cursor-pointer px-3 py-2 ${i === active ? "bg-bg" : ""}`}
            >
              <span className="flex justify-between gap-3">
                <span className="font-medium">{a.city}</span>
                <span className="font-mono text-xs text-muted">{a.code}</span>
              </span>
              <span className="block text-xs text-muted">{a.name}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
