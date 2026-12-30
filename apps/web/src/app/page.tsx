import Link from "next/link";
import { brand } from "@bookmyseat/brand";
import { publicApi } from "@bookmyseat/web-core/server";
import { getFeatures } from "@/lib/features";

// Rendered per request so a newly added city shows up without a rebuild.
export const dynamic = "force-dynamic";

export default async function Home() {
  const [{ data }, features] = await Promise.all([publicApi().GET("/api/v1/cities"), getFeatures()]);
  const cities = data?.cities ?? [];
  return (
    <div className="space-y-10">
      <section className="rounded-card bg-gradient-to-br from-primary to-[#8a5cff] px-6 py-12 text-primary-fg sm:px-10">
        <h1 className="max-w-xl text-3xl font-bold leading-tight sm:text-4xl">{brand.tagline}</h1>
        <p className="mt-3 max-w-lg text-primary-fg/80">
          Pick your city to see what&apos;s on: movies, events and restaurant tables.{" "}
          {features.bus && features.flights
            ? "Intercity buses and domestic flights too."
            : features.bus
              ? "Intercity buses too. Flights are coming soon."
              : features.flights
                ? "Domestic flights too. Buses are coming soon."
                : "Bus and flights are coming soon."}
        </p>
        {(features.bus || features.flights) && (
          <div className="mt-5 flex flex-wrap gap-3">
            {features.bus && (
              <Link href="/bus" className="rounded-btn bg-surface px-5 py-2.5 font-medium text-ink hover:bg-surface/90">
                Book a bus
              </Link>
            )}
            {features.flights && (
              <Link href="/flights" className="rounded-btn bg-surface px-5 py-2.5 font-medium text-ink hover:bg-surface/90">
                Book a flight
              </Link>
            )}
          </div>
        )}
      </section>

      <section>
        <h2 className="text-lg font-semibold">Choose your city</h2>
        {cities.length === 0 ? (
          <p className="mt-3 text-sm text-muted">No cities yet. Run the seed script (see README).</p>
        ) : (
          <ul className="mt-4 flex flex-wrap gap-3">
            {cities.map((c) => (
              <li key={c.id}>
                <Link
                  href={`/${c.slug}`}
                  className="block rounded-card border border-line bg-surface px-5 py-3 shadow-card transition hover:border-primary"
                >
                  <span className="font-medium">{c.name}</span>
                  <span className="block text-xs text-muted">{c.state}</span>
                </Link>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
