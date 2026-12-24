import Link from "next/link";
import { publicApi, serverApi } from "@bookmyseat/web-core/server";
import { RESTAURANT_STATUS, RestaurantForm } from "@/components/RestaurantForms";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string }> };

export const metadata = { title: "Restaurants" };

export default async function RestaurantsPage({ params }: Props) {
  const { partnerId } = await params;
  const api = await serverApi(authConfig);
  const [{ data: me }, { data }] = await Promise.all([
    api.GET("/api/v1/partner/{partnerId}", { params: { path: { partnerId } } }),
    api.GET("/api/v1/partner/{partnerId}/restaurants", { params: { path: { partnerId } } }),
  ]);
  const canManage = me?.my_role !== "gate_staff";
  const restaurants = data?.restaurants ?? [];
  const list = (
    <section>
      {restaurants.length === 0 ? (
        <p className="rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">
          No restaurants yet. Add a venue of type Restaurant, create the restaurant, add slot rules, then submit it for review.
        </p>
      ) : (
        <ul className="divide-y divide-line rounded-card border border-line bg-surface shadow-card">
          {restaurants.map((r) => {
            const st = RESTAURANT_STATUS[r.status];
            return (
              <li key={r.id} className="flex flex-wrap items-center justify-between gap-2 px-5 py-4">
                <span>
                  {canManage ? (
                    <Link href={`/p/${partnerId}/restaurants/${r.id}`} className="font-medium hover:text-primary">{r.name}</Link>
                  ) : (
                    <span className="font-medium">{r.name}</span>
                  )}
                  <span className="block text-xs text-muted">
                    {r.venue_name} · {r.reservation_mode === "deposit" ? "Deposit" : "Free"} reservations · {r.rule_count} slot rule{r.rule_count === 1 ? "" : "s"}
                  </span>
                </span>
                <span className="flex items-center gap-2">
                  {r.has_pending_revision && <span className="rounded-full bg-primary/10 px-2 py-0.5 text-xs text-primary">Edit in review</span>}
                  <span className={`rounded-full px-2.5 py-0.5 text-xs font-medium ${st.cls}`}>{st.label}</span>
                  <Link href={`/p/${partnerId}/restaurants/${r.id}/today`} className="rounded-btn border border-primary px-3 py-1 text-sm font-medium text-primary">
                    Today&apos;s reservations
                  </Link>
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
  if (!canManage) return list;

  const [{ data: v }, { data: c }, { data: g }] = await Promise.all([
    api.GET("/api/v1/partner/{partnerId}/venues", { params: { path: { partnerId } } }),
    publicApi().GET("/api/v1/cuisines"),
    publicApi().GET("/api/v1/gst-rates"),
  ]);
  const taken = new Set(restaurants.map((r) => r.venue_id));
  const free = (v?.venues ?? []).filter((x) => x.venue_type === "restaurant" && !taken.has(x.id));
  return (
    <div className="grid gap-6 lg:grid-cols-[1fr_460px]">
      {list}
      <aside>
        <RestaurantForm partnerId={partnerId} venues={free} cuisines={c?.cuisines ?? []} gstRates={g?.gst_rates ?? []} />
      </aside>
    </div>
  );
}
