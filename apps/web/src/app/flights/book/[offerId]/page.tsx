import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { apiErrorMessage, CABIN_LABELS } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { FlightBooker } from "@/components/FlightBooker";
import { FlightLegs } from "@/components/FlightTicket";
import { getFeatures } from "@/lib/features";

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Book your flight", robots: { index: false } };

type Props = { params: Promise<{ offerId: string }> };

export default async function FlightBookPage({ params }: Props) {
  if (!(await getFeatures()).flights) notFound();
  const offerId = decodeURIComponent((await params).offerId);
  const { data, error } = await publicApi().GET("/api/v1/flights/offers/{offerId}", { params: { path: { offerId } } });
  if (!data) {
    return (
      <div className="mx-auto max-w-xl space-y-4">
        <Link href="/flights" className="text-sm text-primary">← Search flights again</Link>
        <p className="rounded-card bg-warning/10 p-4 text-sm text-warning">
          {apiErrorMessage(error, "We can't reach the airline right now. Please try again in a few minutes.")}
        </p>
      </div>
    );
  }
  const o = data.offer;
  return (
    <div className="space-y-6">
      <Link href="/flights" className="text-sm text-primary">← Flight tickets</Link>
      <div className="rounded-card border border-line bg-surface p-5 shadow-card">
        <p className="text-xs uppercase tracking-wide text-muted">{CABIN_LABELS[o.cabin]} · {o.fare_name}</p>
        <h1 className="mb-4 text-xl font-semibold">{o.segments[0]!.from_city} → {o.segments[o.segments.length - 1]!.to_city}</h1>
        <FlightLegs segments={o.segments} />
        <p className="mt-4 text-xs text-muted">Baggage per traveller: {o.baggage.checkin_kg} kg check-in, {o.baggage.cabin_kg} kg cabin</p>
      </div>
      <FlightBooker initial={data} />
    </div>
  );
}
