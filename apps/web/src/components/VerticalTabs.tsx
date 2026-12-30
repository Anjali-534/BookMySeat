import Link from "next/link";
import { HOME_VERTICALS, verticalReady } from "@bookmyseat/types";
import { getFeatures } from "@/lib/features";

type Active = "movies" | "events" | "restaurants" | "bus" | "flights";

const HREF: Record<string, (city: string) => string> = {
  movies: (c) => `/${c}`,
  events: (c) => `/${c}/events`,
  restaurants: (c) => `/${c}/restaurants`,
  bus: () => "/bus",
  flights: () => "/flights",
};

/**
 * Movies | Events | Restaurants for a city, plus Bus and Flights when their
 * flags are on (GET /api/v1/features), else "Coming soon". Plus a search link.
 */
export async function VerticalTabs({ city, active }: { city: string; active: Active }) {
  const features = await getFeatures();
  return (
    <div className="flex flex-wrap items-center gap-2">
      <nav aria-label="Browse" className="inline-flex flex-wrap gap-1 rounded-full border border-line bg-surface p-1">
        {HOME_VERTICALS.map((v) =>
          verticalReady(v, features) && HREF[v.key] ? (
            <Link
              key={v.key}
              href={HREF[v.key]!(city)}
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
      {city && (
        <Link
          href={`/search?city=${city}`}
          className="rounded-full border border-line bg-surface px-4 py-1.5 text-sm text-muted hover:text-ink"
        >
          Search
        </Link>
      )}
    </div>
  );
}
