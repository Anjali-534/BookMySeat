import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { istToday } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { BusSearchForm } from "@/components/BusSearchForm";
import { getFeatures } from "@/lib/features";

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Bus tickets" };

const ROUTES: [string, string][] = [
  ["bengaluru", "chennai"],
  ["mumbai", "pune"],
  ["hyderabad", "bengaluru"],
  ["mumbai", "goa"],
  ["delhi", "jaipur"],
  ["bengaluru", "mysuru"],
];

export default async function BusHome() {
  if (!(await getFeatures()).bus) notFound();
  const { data } = await publicApi().GET("/api/v1/bus/cities");
  const cities = data?.cities ?? [];
  const name = (id: string) => cities.find((c) => c.id === id)?.name;
  const tomorrow = istToday(1);
  return (
    <div className="space-y-8">
      <div>
        <h1 className="text-2xl font-semibold">Bus tickets</h1>
        <p className="mt-1 text-sm text-muted">
          Intercity buses from partner operators. Fares are the operator&apos;s own; our convenience fee is shown separately before you pay.
        </p>
      </div>
      {cities.length === 0 ? (
        <p className="rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">
          Bus search isn&apos;t available right now. Try again in a few minutes.
        </p>
      ) : (
        <BusSearchForm cities={cities} />
      )}
      <section>
        <h2 className="font-semibold">Popular routes</h2>
        <ul className="mt-3 flex flex-wrap gap-2">
          {ROUTES.filter(([f, t]) => name(f) && name(t)).map(([f, t]) => (
            <li key={`${f}-${t}`}>
              <Link
                href={`/bus/results?${new URLSearchParams({ from: f, to: t, date: tomorrow })}`}
                className="block rounded-full border border-line bg-surface px-4 py-1.5 text-sm hover:border-primary"
              >
                {name(f)} → {name(t)}
              </Link>
            </li>
          ))}
        </ul>
      </section>
    </div>
  );
}
