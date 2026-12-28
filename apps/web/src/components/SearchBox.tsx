"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { apiErrorMessage, formatDateOnly, formatPaise, formatShowDate, type SearchResults } from "@bookmyseat/types";
import { browserApi } from "@bookmyseat/web-core/client";

const RECENT_KEY = "bookmyseat.recent-searches";
const RECENT_MAX = 8;
const DEBOUNCE_MS = 250;

/** Recent searches stay on this device only (localStorage); nothing is sent anywhere. */
function readRecent(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(RECENT_KEY) ?? "[]");
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string").slice(0, RECENT_MAX) : [];
  } catch {
    return [];
  }
}

function writeRecent(list: string[]) {
  try {
    localStorage.setItem(RECENT_KEY, JSON.stringify(list.slice(0, RECENT_MAX)));
  } catch {
    // private mode / quota: recents are a nicety
  }
}

/** Search across movies, events and restaurants in one city, grouped by vertical. */
export function SearchBox({ city, cityName, initialQuery }: { city: string; cityName: string; initialQuery: string }) {
  const router = useRouter();
  const [q, setQ] = useState(initialQuery);
  const [res, setRes] = useState<SearchResults | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [recent, setRecent] = useState<string[]>([]);
  const seq = useRef(0);

  useEffect(() => setRecent(readRecent()), []);

  useEffect(() => {
    const term = q.trim();
    if (term.length < 2) {
      setRes(null);
      setError(null);
      return;
    }
    const n = ++seq.current;
    const t = setTimeout(async () => {
      setLoading(true);
      const { data, error: err } = await browserApi.GET("/api/v1/search", { params: { query: { city, q: term, limit: 8 } } });
      if (n !== seq.current) return; // a newer query is in flight
      setLoading(false);
      setRes(data ?? null);
      setError(data ? null : apiErrorMessage(err, "Search failed"));
      router.replace(`/search?city=${city}&q=${encodeURIComponent(term)}`, { scroll: false });
    }, DEBOUNCE_MS);
    return () => clearTimeout(t);
  }, [q, city, router]);

  function remember() {
    const term = q.trim();
    if (term.length < 2) return;
    const next = [term, ...recent.filter((r) => r.toLowerCase() !== term.toLowerCase())];
    setRecent(next.slice(0, RECENT_MAX));
    writeRecent(next);
  }

  function clearRecent() {
    setRecent([]);
    writeRecent([]);
  }

  const item = "flex items-center gap-3 rounded-btn p-2 hover:bg-bg";
  return (
    <div className="space-y-6">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          remember();
        }}
      >
        <label htmlFor="search" className="sr-only">Search in {cityName}</label>
        <input
          id="search"
          type="search"
          autoFocus
          value={q}
          onChange={(e) => setQ(e.target.value)}
          maxLength={64}
          placeholder={`Movies, events, restaurants in ${cityName}`}
          className="w-full rounded-card border border-line bg-surface px-4 py-3 text-lg shadow-card"
        />
      </form>

      {q.trim().length < 2 ? (
        recent.length > 0 && (
          <section>
            <div className="flex items-center justify-between">
              <h2 className="text-sm font-medium text-muted">Recent searches</h2>
              <button type="button" onClick={clearRecent} className="text-xs text-primary">Clear</button>
            </div>
            <ul className="mt-2 flex flex-wrap gap-2">
              {recent.map((r) => (
                <li key={r}>
                  <button type="button" onClick={() => setQ(r)} className="rounded-full border border-line bg-surface px-3 py-1 text-sm">
                    {r}
                  </button>
                </li>
              ))}
            </ul>
          </section>
        )
      ) : error ? (
        <p role="alert" className="text-sm text-danger">{error}</p>
      ) : !res ? (
        <p className="text-sm text-muted">{loading ? "Searching…" : ""}</p>
      ) : res.total === 0 ? (
        <p className="rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">
          Nothing in {cityName} matches &ldquo;{q.trim()}&rdquo;.
        </p>
      ) : (
        <div className="space-y-6" onClick={remember}>
          {res.movies.length > 0 && (
            <Group title="Movies">
              {res.movies.map((m) => (
                <li key={m.id}>
                  <Link href={`/movies/${m.slug}?city=${city}`} className={item}>
                    <span className="flex items-center gap-2">
                      <span className="font-medium">{m.title}</span>
                      {m.coming_soon && (
                        <span className="rounded-full bg-bg px-2 py-0.5 text-[11px] font-medium text-muted">Coming soon</span>
                      )}
                    </span>
                    <span className="text-xs text-muted">
                      {[m.coming_soon ? `Releases ${formatDateOnly(m.release_date)}` : null, m.certificate, m.languages.join(", "), m.genres.join(", ")]
                        .filter(Boolean)
                        .join(" · ")}
                    </span>
                  </Link>
                </li>
              ))}
            </Group>
          )}
          {res.events.length > 0 && (
            <Group title="Events">
              {res.events.map((e) => (
                <li key={e.id}>
                  <Link href={`/events/${e.slug}?city=${city}`} className={item}>
                    <span className="font-medium">{e.title}</span>
                    <span className="text-xs text-muted">
                      {[e.category, e.next_session_at ? formatShowDate(e.next_session_at) : null].filter(Boolean).join(" · ")}
                    </span>
                  </Link>
                </li>
              ))}
            </Group>
          )}
          {res.restaurants.length > 0 && (
            <Group title="Restaurants">
              {res.restaurants.map((r) => (
                <li key={r.id}>
                  <Link href={`/restaurants/${r.slug}`} className={item}>
                    <span className="font-medium">{r.title}</span>
                    <span className="text-xs text-muted">
                      {r.venue_name} · {formatPaise(r.cost_for_two_paise)} for two{r.veg_only ? " · Pure veg" : ""}
                    </span>
                  </Link>
                </li>
              ))}
            </Group>
          )}
        </div>
      )}
    </div>
  );
}

function Group({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section>
      <h2 className="text-sm font-medium uppercase tracking-wide text-muted">{title}</h2>
      <ul className="mt-2 divide-y divide-line rounded-card border border-line bg-surface p-1 shadow-card">{children}</ul>
    </section>
  );
}
