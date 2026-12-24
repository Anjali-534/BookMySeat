import Link from "next/link";
import { serverApi } from "@bookmyseat/web-core/server";
import { FeaturedForm } from "@/components/Phase2Forms";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Events" };

export default async function EventsPage() {
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/admin/events");
  const events = (data?.events ?? []) as {
    id: string;
    title: string;
    status: string;
    category: string;
    partner_name: string;
    featured_rank: number | null;
  }[];
  return (
    <div className="space-y-4">
      <h1 className="text-xl font-semibold">Events</h1>
      <p className="text-sm text-muted">Featured events (rank 1 first) appear on the city&apos;s Events home.</p>
      <ul className="divide-y divide-line rounded-card border border-line bg-surface shadow-card">
        {events.map((e) => (
          <li key={e.id} className="flex flex-wrap items-center justify-between gap-3 px-5 py-3 text-sm">
            <span>
              <Link href={`/dashboard/events/${e.id}`} className="font-medium text-primary">{e.title}</Link>
              <span className="block text-xs text-muted">
                {e.partner_name} · {e.category} · {e.status}
              </span>
            </span>
            {e.status === "published" && <FeaturedForm eventId={e.id} rank={e.featured_rank} />}
          </li>
        ))}
        {events.length === 0 && <li className="px-5 py-6 text-sm text-muted">No events yet.</li>}
      </ul>
    </div>
  );
}
