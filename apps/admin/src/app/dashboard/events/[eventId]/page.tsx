import Link from "next/link";
import { notFound } from "next/navigation";
import type { EventContent } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { EventReviewActions } from "@/components/Phase2Forms";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ eventId: string }> };

export const metadata = { title: "Event review" };

const FIELDS: { key: keyof EventContent; label: string }[] = [
  { key: "title", label: "Title" },
  { key: "category", label: "Category" },
  { key: "description", label: "Description" },
  { key: "lineup", label: "Lineup" },
  { key: "language", label: "Language" },
  { key: "age_limit", label: "Minimum age" },
  { key: "duration_min", label: "Duration (min)" },
  { key: "terms", label: "Terms" },
  { key: "poster_url", label: "Poster" },
  { key: "banner_url", label: "Banner" },
];

function show(v: unknown): string {
  if (v == null || v === "") return "—";
  if (Array.isArray(v)) return v.map((x: { name: string; role?: string }) => (x.role ? `${x.name} (${x.role})` : x.name)).join(", ") || "—";
  return String(v);
}

export default async function EventReviewPage({ params }: Props) {
  const { eventId } = await params;
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/admin/events/{eventId}", { params: { path: { eventId } } });
  if (!data) notFound();
  const e = data.event;
  const rev = data.latest_revision;
  const pendingRev = rev?.status === "pending" ? rev : null;

  return (
    <div className="max-w-5xl space-y-6">
      <Link href="/dashboard" className="text-sm text-primary">← Review queue</Link>
      <div>
        <h1 className="text-xl font-semibold">{e.title}</h1>
        <p className="text-sm text-muted">
          {data.partner_name} · {e.status} · /events/{e.slug}
        </p>
      </div>

      {e.status === "pending_review" && (
        <section className="space-y-3 rounded-card border border-line bg-surface p-5 shadow-card">
          <h2 className="font-medium">New event: approve to publish</h2>
          <dl className="grid grid-cols-[9rem_1fr] gap-y-1.5 text-sm">
            {FIELDS.map((f) => (
              <div key={f.key} className="contents">
                <dt className="text-muted">{f.label}</dt>
                <dd className="whitespace-pre-line">{show(e[f.key])}</dd>
              </div>
            ))}
          </dl>
          <EventReviewActions kind="event" id={e.id} />
        </section>
      )}

      {pendingRev && (
        <section className="space-y-3 rounded-card border border-line bg-surface p-5 shadow-card">
          <h2 className="font-medium">Proposed edit to a live event</h2>
          <p className="text-xs text-muted">Customers see the left column until you approve. Changed fields are highlighted.</p>
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="text-left text-xs text-muted">
                  <th className="w-32 py-1">Field</th>
                  <th className="py-1">Live (approved)</th>
                  <th className="py-1">Proposed</th>
                </tr>
              </thead>
              <tbody className="align-top">
                {FIELDS.map((f) => {
                  const a = show(e[f.key]);
                  const b = show(pendingRev.content[f.key]);
                  const changed = a !== b;
                  return (
                    <tr key={f.key} className={changed ? "bg-warning/10" : ""}>
                      <td className="py-1.5 pr-3 text-muted">{f.label}</td>
                      <td className="whitespace-pre-line py-1.5 pr-3">{a}</td>
                      <td className={`whitespace-pre-line py-1.5 ${changed ? "font-medium" : "text-muted"}`}>{b}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          <EventReviewActions kind="revision" id={pendingRev.id} />
        </section>
      )}

      {!pendingRev && e.status !== "pending_review" && (
        <p className="text-sm text-muted">
          Nothing to review.
          {rev && ` Last edit ${rev.status}${rev.reason ? `: ${rev.reason}` : ""}.`}
        </p>
      )}
    </div>
  );
}
