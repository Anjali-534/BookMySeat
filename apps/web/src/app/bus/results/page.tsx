import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { apiErrorMessage, formatDateOnly, istToday } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { BusResults } from "@/components/BusResults";
import { BusSearchForm } from "@/components/BusSearchForm";
import { getFeatures } from "@/lib/features";

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Buses", robots: { index: false } };

type Props = { searchParams: Promise<{ from?: string; to?: string; date?: string }> };

export default async function BusResultsPage({ searchParams }: Props) {
  if (!(await getFeatures()).bus) notFound();
  const sp = await searchParams;
  const from = sp.from ?? "";
  const to = sp.to ?? "";
  const date = sp.date ?? istToday(1);
  const api = publicApi();
  const [{ data: cd }, res] = await Promise.all([
    api.GET("/api/v1/bus/cities"),
    from && to ? api.GET("/api/v1/bus/search", { params: { query: { from, to, date } } }) : Promise.resolve(null),
  ]);
  const cities = cd?.cities ?? [];
  const name = (id: string) => cities.find((c) => c.id === id)?.name ?? id;
  const trips = res?.data?.trips ?? null;
  const error = res && !res.data ? apiErrorMessage(res.error, "Bus search isn't available right now. Try again in a few minutes.") : null;

  return (
    <div className="space-y-6">
      <Link href="/bus" className="text-sm text-primary">← Bus tickets</Link>
      <BusSearchForm cities={cities} from={from} to={to} date={date} compact />
      {from && to && (
        <h1 className="text-xl font-semibold">
          {name(from)} → {name(to)} <span className="text-base font-normal text-muted">· {formatDateOnly(date)}</span>
        </h1>
      )}
      {error ? (
        <p role="alert" className="rounded-card bg-warning/10 p-4 text-sm text-warning">{error}</p>
      ) : trips === null ? null : trips.length === 0 ? (
        <p className="rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">
          No buses left on this day. Try another date.
        </p>
      ) : (
        <BusResults trips={trips} />
      )}
    </div>
  );
}
