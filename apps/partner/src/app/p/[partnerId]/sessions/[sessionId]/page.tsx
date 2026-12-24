import Link from "next/link";
import { notFound } from "next/navigation";
import { formatShowDate, formatShowTime } from "@bookmyseat/types";
import { publicApi, serverApi } from "@bookmyseat/web-core/server";
import { CancelSessionButton, TicketTypeForm, TicketTypeRow } from "@/components/EventForms";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string; sessionId: string }> };

export const metadata = { title: "Session" };

export default async function SessionPage({ params }: Props) {
  const { partnerId, sessionId } = await params;
  const api = await serverApi(authConfig);
  const [{ data }, { data: rates }, { data: cats }] = await Promise.all([
    api.GET("/api/v1/partner/{partnerId}/sessions/{sessionId}", { params: { path: { partnerId, sessionId } } }),
    publicApi().GET("/api/v1/gst-rates"),
    publicApi().GET("/api/v1/event-categories"),
  ]);
  if (!data) notFound();
  const s = data.session;
  const seated = s.seating_mode === "seated";
  const scheduled = s.status === "scheduled";
  const defaultGst = cats?.categories.find((c) => c.slug === s.event_category)?.default_gst_rate_bps ?? 1800;
  const sold = data.ticket_types.reduce((a, t) => a + (t.tickets_sold ?? 0), 0);
  const quota = data.ticket_types.reduce((a, t) => a + t.quota, 0);

  return (
    <div className="space-y-6">
      {s.event_id && <Link href={`/p/${partnerId}/events/${s.event_id}`} className="text-sm text-primary">← {s.event_title ?? "Event"}</Link>}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-xl font-semibold">
            {formatShowDate(s.starts_at)}, {formatShowTime(s.starts_at)}
          </h2>
          <p className="text-sm text-muted">
            {seated ? "Reserved seats" : "General admission"} · {s.status}
            {s.cancel_reason ? ` (${s.cancel_reason})` : ""} · {sold}/{quota} sold
          </p>
        </div>
        <div className="flex items-center gap-4">
          <a href={`/api/bff/api/v1/partner/${partnerId}/sessions/${sessionId}/attendees.csv`} className="text-sm text-primary">
            Download attendees (CSV)
          </a>
          {scheduled && <CancelSessionButton partnerId={partnerId} sessionId={sessionId} />}
        </div>
      </div>
      <p className="text-xs text-muted">The attendee list masks names and phone numbers except the last 4 characters.</p>

      <div className="grid gap-6 lg:grid-cols-[1fr_440px]">
        <section>
          <h3 className="mb-3 font-semibold">Ticket types &amp; sales</h3>
          {data.ticket_types.length === 0 ? (
            <p className="text-sm text-muted">No ticket types yet.</p>
          ) : (
            <ul className="divide-y divide-line rounded-card border border-line bg-surface shadow-card">
              {data.ticket_types.map((t) => (
                <TicketTypeRow
                  key={t.id}
                  partnerId={partnerId}
                  sessionId={sessionId}
                  seated={seated}
                  categories={data.categories}
                  gstRates={rates?.gst_rates ?? []}
                  ticketType={t}
                  editable={scheduled}
                />
              ))}
            </ul>
          )}
        </section>
        {scheduled && (
          <aside>
            <TicketTypeForm
              partnerId={partnerId}
              sessionId={sessionId}
              seated={seated}
              categories={data.categories.filter((c) => !data.ticket_types.some((t) => t.seat_category === c.id))}
              gstRates={rates?.gst_rates ?? []}
              defaultGst={defaultGst}
            />
          </aside>
        )}
      </div>
    </div>
  );
}
