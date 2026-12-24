import Link from "next/link";
import { serverApi } from "@bookmyseat/web-core/server";
import { CuisineForm, SuspendRestaurant } from "@/components/RestaurantAdmin";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Restaurants" };

type Row = { id: string; name: string; status: string; reservation_mode: string; partner_name: string; venue_name: string; city_name: string };

export default async function RestaurantsPage() {
  const api = await serverApi(authConfig);
  const [{ data }, { data: c }] = await Promise.all([api.GET("/api/v1/admin/restaurants"), api.GET("/api/v1/admin/cuisines")]);
  const restaurants = (data?.restaurants ?? []) as Row[];
  const cuisines = c?.cuisines ?? [];
  return (
    <div className="space-y-6">
      <h1 className="text-xl font-semibold">Restaurants</h1>
      <ul className="divide-y divide-line rounded-card border border-line bg-surface shadow-card">
        {restaurants.map((r) => (
          <li key={r.id} className="flex flex-wrap items-center justify-between gap-3 px-5 py-3 text-sm">
            <span>
              <Link href={`/dashboard/restaurants/${r.id}`} className="font-medium text-primary">{r.name}</Link>
              <span className="block text-xs text-muted">
                {r.partner_name} · {r.venue_name}, {r.city_name} · {r.reservation_mode} · {r.status.replace("_", " ")}
              </span>
            </span>
            {(r.status === "published" || r.status === "suspended") && <SuspendRestaurant id={r.id} suspended={r.status === "suspended"} />}
          </li>
        ))}
        {restaurants.length === 0 && <li className="px-5 py-6 text-sm text-muted">No restaurants yet.</li>}
      </ul>

      <section className="space-y-3 rounded-card border border-line bg-surface p-5 shadow-card">
        <h2 className="font-medium">Cuisines</h2>
        <p className="text-xs text-muted">Partners pick from the active ones; customers filter by them. Inactive cuisines stay on restaurants that already use them.</p>
        <ul className="space-y-1.5">
          {cuisines.map((x) => (
            <li key={x.slug}>
              <CuisineForm cuisine={x} />
            </li>
          ))}
        </ul>
        <div className="border-t border-line pt-3">
          <CuisineForm />
        </div>
      </section>
    </div>
  );
}
