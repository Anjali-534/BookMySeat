import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { apiErrorMessage, CABIN_LABELS, formatDateOnly, istToday, partyLabel, type FlightCabin } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { FlightResults } from "@/components/FlightResults";
import { FlightSearchForm } from "@/components/FlightSearchForm";
import { getFeatures } from "@/lib/features";

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Flights", robots: { index: false } };

type Props = { searchParams: Promise<Record<"from" | "to" | "date" | "adults" | "children" | "infants" | "cabin", string | undefined>> };

const num = (v: string | undefined, def: number) => (v && /^\d$/.test(v) ? Number(v) : def);

export default async function FlightResultsPage({ searchParams }: Props) {
  if (!(await getFeatures()).flights) notFound();
  const sp = await searchParams;
  const from = sp.from ?? "";
  const to = sp.to ?? "";
  const date = sp.date ?? istToday(1);
  const adults = num(sp.adults, 1);
  const children = num(sp.children, 0);
  const infants = num(sp.infants, 0);
  const cabin: FlightCabin = sp.cabin && sp.cabin in CABIN_LABELS ? (sp.cabin as FlightCabin) : "economy";
  const api = publicApi();
  const [{ data: ad }, res] = await Promise.all([
    api.GET("/api/v1/flights/airports"),
    from && to ? api.GET("/api/v1/flights/search", { params: { query: { from, to, date, adults, children, infants, cabin } } }) : Promise.resolve(null),
  ]);
  const popular = ad?.airports ?? [];
  const d = res?.data ?? null;
  const known = (code: string) => popular.find((a) => a.code === code) ?? null;
  const error = res && !d ? apiErrorMessage(res.error, "Flight search isn't available right now. Try again in a few minutes.") : null;

  return (
    <div className="space-y-6">
      <Link href="/flights" className="text-sm text-primary">← Flight tickets</Link>
      <FlightSearchForm
        key={`${from}-${to}-${date}`}
        popular={popular}
        from={d?.from ?? known(from)}
        to={d?.to ?? known(to)}
        date={date}
        adults={adults}
        childCount={children}
        infants={infants}
        cabin={cabin}
        compact
      />
      {d && (
        <h1 className="text-xl font-semibold">
          {d.from.city} → {d.to.city}{" "}
          <span className="text-base font-normal text-muted">
            · {formatDateOnly(date)} · {partyLabel(adults, children, infants)} · {CABIN_LABELS[cabin]}
          </span>
        </h1>
      )}
      {error ? (
        <p role="alert" className="rounded-card bg-warning/10 p-4 text-sm text-warning">{error}</p>
      ) : d === null ? null : d.offers.length === 0 ? (
        <p className="rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">
          No flights left for this search. Try another date or cabin.
        </p>
      ) : (
        <FlightResults offers={d.offers} travellers={adults + children + infants} />
      )}
    </div>
  );
}
