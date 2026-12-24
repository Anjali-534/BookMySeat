import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { formatPaise, type CityRestaurant } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { RestaurantCover } from "@/components/RestaurantCover";
import { VerticalTabs } from "@/components/VerticalTabs";

type Props = {
  params: Promise<{ city: string }>;
  searchParams: Promise<{ cuisine?: string; veg?: string; cost?: string; tonight?: string; party?: string }>;
};

export const dynamic = "force-dynamic";

/** Cost-for-two ceilings offered as filters (rupees). */
const COSTS = [800, 1500, 2500];

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const { city } = await params;
  return { title: `Restaurants in ${city.charAt(0).toUpperCase()}${city.slice(1)}` };
}

export default async function CityRestaurantsPage({ params, searchParams }: Props) {
  const { city } = await params;
  const sp = await searchParams;
  const veg = sp.veg === "1";
  const tonight = sp.tonight === "1";
  const cost = COSTS.includes(Number(sp.cost)) ? Number(sp.cost) : undefined;
  const partyN = Number(sp.party);
  const party = Number.isInteger(partyN) && partyN >= 1 && partyN <= 20 ? partyN : 2;

  const { data, response } = await publicApi().GET("/api/v1/cities/{slug}/restaurants", {
    params: {
      path: { slug: city },
      query: {
        cuisine: sp.cuisine || undefined,
        veg: veg ? "1" : undefined,
        cost_max: cost ? cost * 100 : undefined,
        tonight: tonight ? "1" : undefined,
        party,
      },
    },
  });
  if (response.status === 404 || response.status === 400) notFound();
  if (!data) throw new Error(`city restaurants failed: ${response.status}`);

  type Q = { cuisine?: string; veg?: boolean; cost?: number; tonight?: boolean; party?: number };
  const href = (q: Q) => {
    const u = new URLSearchParams();
    const cu = "cuisine" in q ? q.cuisine : sp.cuisine;
    const v = "veg" in q ? q.veg : veg;
    const c = "cost" in q ? q.cost : cost;
    const t = "tonight" in q ? q.tonight : tonight;
    const p = "party" in q ? q.party : party;
    if (cu) u.set("cuisine", cu);
    if (v) u.set("veg", "1");
    if (c) u.set("cost", String(c));
    if (t) u.set("tonight", "1");
    if (p && p !== 2) u.set("party", String(p));
    const s = u.toString();
    return `/${city}/restaurants${s ? `?${s}` : ""}`;
  };
  const chip = (active: boolean) =>
    `rounded-full border px-3 py-1 text-sm transition ${active ? "border-ink bg-ink text-surface" : "border-line bg-surface text-muted hover:text-ink"}`;

  return (
    <div className="space-y-8">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="space-y-3">
          <VerticalTabs city={city} active="restaurants" />
          <h1 className="text-2xl font-semibold">Book a table in {data.city.name}</h1>
        </div>
        <Link href="/" className="text-sm text-primary">Change city</Link>
      </div>

      <div className="space-y-3">
        <div className="flex flex-wrap gap-2" aria-label="Cuisine">
          <Link href={href({ cuisine: undefined })} className={chip(!sp.cuisine)}>All cuisines</Link>
          {data.cuisines.map((c) => (
            <Link key={c.slug} href={href({ cuisine: c.slug })} className={chip(sp.cuisine === c.slug)}>
              {c.name}
            </Link>
          ))}
        </div>
        <div className="flex flex-wrap items-center gap-2" aria-label="Filters">
          <Link href={href({ veg: !veg })} className={chip(veg)}>Pure veg</Link>
          {COSTS.map((c) => (
            <Link key={c} href={href({ cost: cost === c ? undefined : c })} className={chip(cost === c)}>
              Under ₹{c} for two
            </Link>
          ))}
          <Link href={href({ tonight: !tonight })} className={chip(tonight)}>Available tonight</Link>
          {tonight && (
            <form action={`/${city}/restaurants`} className="flex items-center gap-2">
              {sp.cuisine && <input type="hidden" name="cuisine" value={sp.cuisine} />}
              {veg && <input type="hidden" name="veg" value="1" />}
              {cost && <input type="hidden" name="cost" value={cost} />}
              <input type="hidden" name="tonight" value="1" />
              <label htmlFor="party" className="text-sm text-muted">for</label>
              <select id="party" name="party" defaultValue={party} className={`${chip(false)} py-0.5`}>
                {Array.from({ length: 12 }, (_, i) => i + 1).map((n) => (
                  <option key={n} value={n}>{n} {n === 1 ? "guest" : "guests"}</option>
                ))}
              </select>
              <button type="submit" className="text-sm text-primary">Go</button>
            </form>
          )}
        </div>
      </div>

      {data.restaurants.length === 0 ? (
        <p className="rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">
          No restaurants match. Try fewer filters{data.cuisines.length ? "" : ", or run the seed script for demo restaurants"}.
        </p>
      ) : (
        <RestaurantGrid restaurants={data.restaurants} party={party} names={Object.fromEntries(data.cuisines.map((c) => [c.slug, c.name]))} />
      )}
    </div>
  );
}

function RestaurantGrid({ restaurants, party, names }: { restaurants: CityRestaurant[]; party: number; names: Record<string, string> }) {
  return (
    <ul className="grid gap-5 sm:grid-cols-2 lg:grid-cols-3">
      {restaurants.map((r) => (
        <li key={r.id}>
          <Link href={`/restaurants/${r.slug}${party !== 2 ? `?party=${party}` : ""}`} className="group block">
            <RestaurantCover slug={r.slug} name={r.name} photo={r.photos[0]} className="transition group-hover:opacity-90" />
            <div className="mt-2 flex items-start justify-between gap-2">
              <p className="font-medium leading-snug group-hover:text-primary">{r.name}</p>
              {r.veg_only && <span className="shrink-0 rounded-full bg-success/10 px-2 py-0.5 text-xs text-success">Pure veg</span>}
            </div>
            <p className="text-xs text-muted">{r.cuisines.map((c) => names[c] ?? c).join(", ")}</p>
            <p className="text-xs text-muted">{r.venue_name}</p>
            <p className="mt-0.5 text-sm">
              {formatPaise(r.cost_for_two_paise)} for two ·{" "}
              {r.reservation_mode === "free" ? "Free reservation" : `Deposit ${formatPaise(r.deposit_per_cover_paise)}/guest`}
            </p>
            {r.next_offer && <p className="mt-0.5 text-sm font-medium text-accent">{r.next_offer}</p>}
          </Link>
        </li>
      ))}
    </ul>
  );
}
