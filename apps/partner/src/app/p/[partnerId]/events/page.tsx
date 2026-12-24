import Link from "next/link";
import { formatShowDate, formatShowTime } from "@bookmyseat/types";
import { publicApi, serverApi } from "@bookmyseat/web-core/server";
import { EventContentForm } from "@/components/EventForms";
import { EVENT_STATUS } from "@/components/eventStatus";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string }> };

export const metadata = { title: "Events" };

export default async function EventsPage({ params }: Props) {
  const { partnerId } = await params;
  const api = await serverApi(authConfig);
  const [{ data }, { data: cats }] = await Promise.all([
    api.GET("/api/v1/partner/{partnerId}/events", { params: { path: { partnerId } } }),
    publicApi().GET("/api/v1/event-categories"),
  ]);
  const events = data?.events ?? [];
  return (
    <div className="grid gap-6 lg:grid-cols-[1fr_420px]">
      <section>
        {events.length === 0 ? (
          <p className="rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">
            No events yet. Create a draft, add sessions and ticket types, then submit it for review.
          </p>
        ) : (
          <ul className="divide-y divide-line rounded-card border border-line bg-surface shadow-card">
            {events.map((e) => {
              const st = EVENT_STATUS[e.status];
              return (
                <li key={e.id}>
                  <Link href={`/p/${partnerId}/events/${e.id}`} className="flex flex-wrap items-center justify-between gap-2 px-5 py-4 hover:bg-bg">
                    <span>
                      <span className="font-medium">{e.title}</span>
                      <span className="block text-xs text-muted">
                        {e.category} · {e.session_count} session{e.session_count === 1 ? "" : "s"}
                        {e.session_count > 0 && ` · next ${formatShowDate(e.next_session_at)} ${formatShowTime(e.next_session_at)}`}
                      </span>
                    </span>
                    <span className="flex items-center gap-2">
                      {e.has_pending_revision && <span className="rounded-full bg-primary/10 px-2 py-0.5 text-xs text-primary">Edit in review</span>}
                      <span className={`rounded-full px-2.5 py-0.5 text-xs font-medium ${st.cls}`}>{st.label}</span>
                    </span>
                  </Link>
                </li>
              );
            })}
          </ul>
        )}
      </section>
      <aside>
        <EventContentForm partnerId={partnerId} categories={cats?.categories ?? []} />
      </aside>
    </div>
  );
}
