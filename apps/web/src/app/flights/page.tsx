import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { istToday } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { FlightSearchForm } from "@/components/FlightSearchForm";
import { getFeatures } from "@/lib/features";

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Flight tickets" };

const ROUTES: [string, string][] = [
  ["DEL", "BOM"],
  ["BLR", "DEL"],
  ["BOM", "GOI"],
  ["HYD", "BLR"],
  ["MAA", "CCU"],
];

export default async function FlightsHome() {
  if (!(await getFeatures()).flights) notFound();
  const { data } = await publicApi().GET("/api/v1/flights/airports");
  const airports = data?.airports ?? [];
  const city = (code: string) => airports.find((a) => a.code === code)?.city;
  return (
    <div className="space-y-8">
      <div>
        <h1 className="text-2xl font-semibold">Flight tickets</h1>
        <p className="mt-1 text-sm text-muted">
          One-way domestic flights. Fares are the airline&apos;s own, taxes included; our convenience fee is shown separately before you pay.
        </p>
      </div>
      {airports.length === 0 ? (
        <p className="rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">
          Flight search isn&apos;t available right now. Try again in a few minutes.
        </p>
      ) : (
        <FlightSearchForm popular={airports} />
      )}
      <section>
        <h2 className="font-semibold">Popular routes</h2>
        <ul className="mt-3 flex flex-wrap gap-2">
          {ROUTES.filter(([f, t]) => city(f) && city(t)).map(([f, t]) => (
            <li key={`${f}-${t}`}>
              <Link
                href={`/flights/results?${new URLSearchParams({ from: f, to: t, date: istToday(7) })}`}
                className="block rounded-full border border-line bg-surface px-4 py-1.5 text-sm hover:border-primary"
              >
                {city(f)} → {city(t)}
              </Link>
            </li>
          ))}
        </ul>
      </section>
    </div>
  );
}
