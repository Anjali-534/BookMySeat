import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { formatPaise, gstRateLabel, minutesLabel } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { RestaurantCover } from "@/components/RestaurantCover";
import { TableBooker } from "@/components/TableBooker";

type Props = { params: Promise<{ slug: string }>; searchParams: Promise<{ party?: string }> };

export const dynamic = "force-dynamic";

async function load(slug: string) {
  const api = publicApi();
  const [r, c] = await Promise.all([
    api.GET("/api/v1/restaurants/{slug}", { params: { path: { slug } } }),
    api.GET("/api/v1/cuisines"),
  ]);
  if (r.response.status === 404) return null;
  if (!r.data) throw new Error(`restaurant failed: ${r.response.status}`);
  const names = Object.fromEntries((c.data?.cuisines ?? []).map((x) => [x.slug, x.name]));
  return { restaurant: r.data.restaurant, names };
}

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const { slug } = await params;
  const data = await load(slug);
  return { title: data ? `${data.restaurant.name}: book a table` : "Restaurant" };
}

export default async function RestaurantPage({ params, searchParams }: Props) {
  const { slug } = await params;
  const sp = await searchParams;
  const data = await load(slug);
  if (!data) notFound();
  const r = data.restaurant;
  const party = Number(sp.party);
  const tiers = r.cancellation_policy.tiers;
  const today = new Date().toLocaleDateString("en-US", { timeZone: "Asia/Kolkata", weekday: "long" });

  return (
    <div className="space-y-6">
      <Link href={`/${r.city_slug}/restaurants`} className="text-sm text-primary">← Restaurants in {r.city_name}</Link>
      <div className="grid gap-6 lg:grid-cols-[1fr_400px]">
        <div className="space-y-6">
          <RestaurantCover slug={r.slug} name={r.name} photo={r.photos[0]} />
          {r.photos.length > 1 && (
            <ul className="flex gap-3 overflow-x-auto pb-1">
              {r.photos.slice(1).map((p) => (
                <li key={p} className="w-40 shrink-0">
                  {/* eslint-disable-next-line @next/next/no-img-element */}
                  <img src={p} alt={r.name} className="aspect-[4/3] w-full rounded-card object-cover" />
                </li>
              ))}
            </ul>
          )}
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="text-2xl font-semibold">{r.name}</h1>
              {r.veg_only && <span className="rounded-full bg-success/10 px-2 py-0.5 text-xs text-success">Pure veg</span>}
            </div>
            <p className="text-sm text-muted">{r.cuisines.map((c) => data.names[c] ?? c).join(", ")}</p>
            <p className="mt-1 text-sm">{formatPaise(r.cost_for_two_paise)} for two (approx.)</p>
            <p className="mt-2 text-sm text-muted">
              {r.venue_name}, {r.venue_address} ·{" "}
              <a href={r.map_url} target="_blank" rel="noopener noreferrer" className="text-primary">Map</a>
            </p>
          </div>
          {r.description && <p className="whitespace-pre-line text-sm leading-relaxed">{r.description}</p>}
          {r.amenities.length > 0 && (
            <ul className="flex flex-wrap gap-2">
              {r.amenities.map((a) => (
                <li key={a} className="rounded-full border border-line bg-surface px-3 py-1 text-xs text-muted">{a}</li>
              ))}
            </ul>
          )}
          <section className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
            <h2 className="font-medium">Opening hours</h2>
            <dl className="mt-3 grid grid-cols-[110px_1fr] gap-y-1">
              {[...r.opening_hours.slice(1), ...r.opening_hours.slice(0, 1)].map((d) => (
                <div key={d.weekday} className={`contents ${d.day === today ? "font-medium" : ""}`}>
                  <dt className={d.day === today ? "" : "text-muted"}>{d.day}</dt>
                  <dd className={d.text === "closed" ? "text-muted" : ""}>{d.text === "closed" ? "Closed" : d.text}</dd>
                </div>
              ))}
            </dl>
          </section>
          <section className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
            <h2 className="font-medium">Good to know</h2>
            <ul className="mt-2 list-disc space-y-1 pl-5 text-muted">
              <li>Tables are held for about {r.dining_duration_min} minutes. Bookings close {r.booking_lead_min} minutes before each slot.</li>
              <li>Up to {r.max_party_size} guests per booking.</li>
              {r.reservation_mode === "deposit" ? (
                <>
                  <li>
                    Deposit {formatPaise(r.deposit_per_cover_paise)} per guest{r.deposit_gst_rate_bps > 0 ? ` (incl. GST ${gstRateLabel(r.deposit_gst_rate_bps)})` : ""}, deducted from your bill.
                  </li>
                  <li>
                    {tiers.length === 0
                      ? "Deposits are not refundable."
                      : `Cancellation: ${tiers.map((t) => `${t.refund_bps / 100}% of the deposit back up to ${t.hours_before}h before`).join(", ")}. The convenience fee isn't refunded.`}
                  </li>
                </>
              ) : (
                <li>Free to reserve. Cancel free up to {minutesLabel(r.free_cancel_minutes)} before; 3 no-shows in 90 days pauses free reservations.</li>
              )}
            </ul>
          </section>
        </div>
        <div className="lg:sticky lg:top-6 lg:self-start">
          <TableBooker
            slug={r.slug}
            mode={r.reservation_mode}
            maxParty={r.max_party_size}
            initialParty={Number.isInteger(party) && party >= 1 ? party : 2}
            freeCancelMinutes={r.free_cancel_minutes}
          />
        </div>
      </div>
    </div>
  );
}
