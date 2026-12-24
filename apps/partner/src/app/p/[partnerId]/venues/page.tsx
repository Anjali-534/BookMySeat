import Link from "next/link";
import { publicApi, serverApi } from "@bookmyseat/web-core/server";
import { ScreenForm, VenueForm } from "@/components/InventoryForms";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string }> };

export const metadata = { title: "Venues & layouts" };

export default async function VenuesPage({ params }: Props) {
  const { partnerId } = await params;
  const api = await serverApi(authConfig);
  const [{ data: v }, { data: s }, { data: c }] = await Promise.all([
    api.GET("/api/v1/partner/{partnerId}/venues", { params: { path: { partnerId } } }),
    api.GET("/api/v1/partner/{partnerId}/screens", { params: { path: { partnerId } } }),
    publicApi().GET("/api/v1/cities"),
  ]);
  const venues = v?.venues ?? [];
  const screens = s?.screens ?? [];
  return (
    <div className="grid gap-6 lg:grid-cols-[1fr_380px]">
      <section className="space-y-4">
        {venues.length === 0 && <p className="text-sm text-muted">No venues yet. Add your first one.</p>}
        {venues.map((venue) => (
          <div key={venue.id} className="rounded-card border border-line bg-surface p-5 shadow-card">
            <p className="font-medium">{venue.name}</p>
            <p className="text-xs text-muted">
              {venue.city_name} · {venue.address || "No address"}
              {venue.venue_type === "event_venue" ? " · Event venue" : venue.venue_type === "restaurant" ? " · Restaurant" : ""}
              {venue.capacity ? ` · capacity ${venue.capacity}` : ""}
            </p>
            <ul className="mt-3 flex flex-wrap gap-2">
              {screens
                .filter((sc) => sc.venue_id === venue.id)
                .map((sc) => (
                  <li key={sc.id}>
                    <Link
                      href={`/p/${partnerId}/screens/${sc.id}`}
                      className="block rounded-btn border border-line px-3 py-1.5 text-sm hover:border-primary"
                    >
                      {sc.name} <span className="text-muted">· {sc.seat_count} seats · edit categories</span>
                    </Link>
                  </li>
                ))}
            </ul>
          </div>
        ))}
      </section>
      <aside className="space-y-6">
        <VenueForm partnerId={partnerId} cities={c?.cities ?? []} />
        {venues.length > 0 && <ScreenForm partnerId={partnerId} venues={venues} />}
      </aside>
    </div>
  );
}
