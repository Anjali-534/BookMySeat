import Link from "next/link";
import { notFound } from "next/navigation";
import { formatPaise, formatShowDate, formatShowTime } from "@bookmyseat/types";
import { publicApi, serverApi } from "@bookmyseat/web-core/server";
import { EventContentForm, SessionForm, SubmitEventButton } from "@/components/EventForms";
import { EVENT_STATUS } from "@/components/eventStatus";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string; eventId: string }> };

export const metadata = { title: "Event" };

export default async function EventPage({ params }: Props) {
  const { partnerId, eventId } = await params;
  const api = await serverApi(authConfig);
  const [{ data }, { data: cats }, { data: v }, { data: sc }] = await Promise.all([
    api.GET("/api/v1/partner/{partnerId}/events/{eventId}", { params: { path: { partnerId, eventId } } }),
    publicApi().GET("/api/v1/event-categories"),
    api.GET("/api/v1/partner/{partnerId}/venues", { params: { path: { partnerId } } }),
    api.GET("/api/v1/partner/{partnerId}/screens", { params: { path: { partnerId } } }),
  ]);
  if (!data) notFound();
  const e = data.event;
  const rev = data.latest_revision;
  const st = EVENT_STATUS[e.status];
  const live = e.status === "published";
  const shown = rev?.status === "pending" ? rev.content : e;

  return (
    <div className="space-y-6">
      <Link href={`/p/${partnerId}/events`} className="text-sm text-primary">← Events</Link>
      <div className="flex flex-wrap items-center gap-3">
        <h2 className="text-xl font-semibold">{e.title}</h2>
        <span className={`rounded-full px-2.5 py-0.5 text-xs font-medium ${st.cls}`}>{st.label}</span>
        {(e.status === "draft" || e.status === "rejected") && <SubmitEventButton partnerId={partnerId} eventId={eventId} />}
      </div>
      {e.status === "rejected" && e.review_reason && (
        <p className="rounded-card bg-danger/10 px-4 py-3 text-sm text-danger">Not approved: {e.review_reason}. Make changes and submit again.</p>
      )}
      {e.status === "pending_review" && <p className="rounded-card bg-warning/10 px-4 py-3 text-sm text-warning">Our team is reviewing this event.</p>}
      {rev?.status === "pending" && (
        <p className="rounded-card bg-primary/5 px-4 py-3 text-sm text-primary">
          Your latest edit is waiting for review. Customers see the approved version until then.
        </p>
      )}
      {rev?.status === "rejected" && rev.reason && (
        <p className="rounded-card bg-danger/10 px-4 py-3 text-sm text-danger">
          Your edit &ldquo;{rev.content.title}&rdquo; wasn&apos;t approved: {rev.reason}. The previous version is still live.
        </p>
      )}

      <div className="grid gap-6 lg:grid-cols-[1fr_420px]">
        <section className="space-y-4">
          <h3 className="font-semibold">Sessions</h3>
          {data.sessions.length === 0 ? (
            <p className="text-sm text-muted">No sessions yet. Add one, then add ticket types to it.</p>
          ) : (
            <ul className="divide-y divide-line rounded-card border border-line bg-surface shadow-card">
              {data.sessions.map((s) => (
                <li key={s.id}>
                  <Link href={`/p/${partnerId}/sessions/${s.id}`} className="flex flex-wrap items-center justify-between gap-2 px-5 py-4 hover:bg-bg">
                    <span>
                      <span className="font-medium">
                        {formatShowDate(s.starts_at)}, {formatShowTime(s.starts_at)}
                      </span>
                      <span className="block text-xs text-muted">
                        {[s.venue_name, s.screen_name].filter(Boolean).join(", ")} · {s.seating_mode === "seated" ? "Reserved seats" : "General admission"}
                        {s.status !== "scheduled" && ` · ${s.status}`}
                      </span>
                    </span>
                    <span className="text-right text-sm">
                      <span className="block font-medium">{s.tickets_sold ?? 0} sold</span>
                      <span className="block text-xs text-muted">{formatPaise(s.ticket_sales_paise ?? 0)}</span>
                    </span>
                  </Link>
                </li>
              ))}
            </ul>
          )}
          {e.status !== "cancelled" && (
            <SessionForm partnerId={partnerId} eventId={eventId} venues={v?.venues ?? []} screens={sc?.screens ?? []} />
          )}
        </section>
        <aside>
          <EventContentForm
            key={rev?.id ?? e.id}
            partnerId={partnerId}
            eventId={eventId}
            initial={shown}
            categories={cats?.categories ?? []}
            live={live}
          />
        </aside>
      </div>
    </div>
  );
}
