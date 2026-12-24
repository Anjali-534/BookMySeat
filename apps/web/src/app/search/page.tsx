import type { Metadata } from "next";
import Link from "next/link";
import { publicApi } from "@bookmyseat/web-core/server";
import { SearchBox } from "@/components/SearchBox";

type Props = { searchParams: Promise<{ city?: string; q?: string }> };

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Search", robots: { index: false } };

export default async function SearchPage({ searchParams }: Props) {
  const sp = await searchParams;
  const { data } = await publicApi().GET("/api/v1/cities");
  const cities = data?.cities ?? [];
  const city = cities.find((c) => c.slug === sp.city);

  if (!city) {
    return (
      <div className="mx-auto max-w-2xl space-y-4">
        <h1 className="text-2xl font-semibold">Search</h1>
        <p className="text-sm text-muted">Pick a city to search in.</p>
        <ul className="flex flex-wrap gap-3">
          {cities.map((c) => (
            <li key={c.id}>
              <Link href={`/search?city=${c.slug}`} className="block rounded-card border border-line bg-surface px-5 py-3 shadow-card hover:border-primary">
                {c.name}
              </Link>
            </li>
          ))}
        </ul>
      </div>
    );
  }

  return (
    <div className="mx-auto max-w-2xl space-y-4">
      <div className="flex items-center justify-between">
        <Link href={`/${city.slug}`} className="text-sm text-primary">← {city.name}</Link>
        <Link href="/search" className="text-sm text-muted">Change city</Link>
      </div>
      <SearchBox city={city.slug} cityName={city.name} initialQuery={(sp.q ?? "").slice(0, 64)} />
    </div>
  );
}
