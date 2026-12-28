import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { formatShowDate, formatShowTime, tripDuration } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { BusBooker } from "@/components/BusBooker";
import { getFeatures } from "@/lib/features";

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Choose seats", robots: { index: false } };

type Props = { params: Promise<{ tripId: string }> };

export default async function BusTripPage({ params }: Props) {
  if (!(await getFeatures()).bus) notFound();
  const tripId = decodeURIComponent((await params).tripId);
  const { data, response } = await publicApi().GET("/api/v1/bus/trips/{tripId}", { params: { path: { tripId } } });
  if (response.status === 404) notFound();
  if (!data) {
    return (
      <div className="mx-auto max-w-xl space-y-4">
        <Link href="/bus" className="text-sm text-primary">← Bus tickets</Link>
        <p className="rounded-card bg-warning/10 p-4 text-sm text-warning">
          We can&apos;t reach the operator right now. Please try again in a few minutes.
        </p>
      </div>
    );
  }
  const t = data.layout.trip;
  return (
    <div className="space-y-6">
      <Link href="/bus" className="text-sm text-primary">← Bus tickets</Link>
      <div className="rounded-card border border-line bg-surface p-5 shadow-card">
        <p className="text-xs uppercase tracking-wide text-muted">{t.bus_type}</p>
        <h1 className="text-xl font-semibold">{t.operator}</h1>
        <p className="mt-2 text-sm">
          <span className="font-medium">{t.origin}</span> {formatShowDate(t.departs_at)}, {formatShowTime(t.departs_at)}
          <span className="mx-2 text-muted">→ {tripDuration(t.departs_at, t.arrives_at)} →</span>
          <span className="font-medium">{t.destination}</span> {formatShowDate(t.arrives_at)}, {formatShowTime(t.arrives_at)}
        </p>
      </div>
      <BusBooker initial={data} />
    </div>
  );
}
