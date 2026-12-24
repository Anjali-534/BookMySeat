import Link from "next/link";
import { HOME_VERTICALS } from "@bookmyseat/types";

type Active = "movies" | "events" | "restaurants";

const HREF: Record<Active, (city: string) => string> = {
  movies: (c) => `/${c}`,
  events: (c) => `/${c}/events`,
  restaurants: (c) => `/${c}/restaurants`,
};

/** Movies | Events | Restaurants for a city; Bus and Flights are shown as "Coming soon". Plus a search link. */
export function VerticalTabs({ city, active }: { city: string; active: Active }) {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <nav aria-label="Browse" className="inline-flex flex-wrap gap-1 rounded-full border border-line bg-surface p-1">
        {HOME_VERTICALS.map((v) =>
          v.ready ? (
            <Link
              key={v.key}
              href={HREF[v.key as Active](city)}
              aria-current={active === v.key ? "page" : undefined}
              className={`rounded-full px-4 py-1.5 text-sm font-medium transition ${
                active === v.key ? "bg-ink text-surface" : "bg-surface text-muted hover:text-ink"
              }`}
            >
              {v.label}
            </Link>
          ) : (
            <span
              key={v.key}
              aria-disabled="true"
              title="Coming soon"
              className="cursor-not-allowed rounded-full px-4 py-1.5 text-sm text-muted/60"
            >
              {v.label} <span className="text-[10px] uppercase tracking-wide">Coming soon</span>
            </span>
          ),
        )}
      </nav>
      <Link
        href={`/search?city=${city}`}
        className="rounded-full border border-line bg-surface px-4 py-1.5 text-sm text-muted hover:text-ink"
      >
        Search
      </Link>
    </div>
  );
}
