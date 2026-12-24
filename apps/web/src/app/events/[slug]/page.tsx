import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { ageLabel, formatDuration, formatPaise, formatShowDate, formatShowTime, type PublicSession } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { Poster } from "@/components/Poster";

type Props = { params: Promise<{ slug: string }>; searchParams: Promise<{ city?: string }> };

export const dynamic = "force-dynamic";

async function load(slug: string, city?: string) {
  const { data, response } = await publicApi().GET("/api/v1/events/{slug}", {
    params: { path: { slug }, query: { city: city || undefined } },
  });
  if (response.status === 404) return null;
  if (!data) throw new Error(`event failed: ${response.status}`);
  return data;
}

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const data = await load((await params).slug);
  return data ? { title: data.event.title, description: data.event.description.slice(0, 160) } : {};
}

export default async function EventPage({ params, searchParams }: Props) {
  const { slug } = await params;
  const { city } = await searchParams;
  const data = await load(slug, city);
  if (!data) notFound();
  const e = data.event;
  const byDay = new Map<string, PublicSession[]>();
  for (const s of data.sessions) {
    const day = formatShowDate(s.starts_at);
    byDay.set(day, [...(byDay.get(day) ?? []), s]);
  }

  return (
    <div className="space-y-8">
      {city && <Link href={`/${city}/events`} className="text-sm text-primary">← Events</Link>}
      <div className="grid gap-6 sm:grid-cols-[220px_1fr]">
        <div className="w-[220px]">
          <Poster slug={e.slug} title={e.title} posterUrl={e.poster_url} />
        </div>
        <div className="space-y-3">
          <span className="rounded-full bg-bg px-2.5 py-0.5 text-xs font-medium text-muted">{e.category_name}</span>
          <h1 className="text-3xl font-semibold">{e.title}</h1>
          <p className="text-sm text-muted">
            {[e.language, ageLabel(e.age_limit), formatDuration(e.duration_min)].filter(Boolean).join(" · ")}
          </p>
          {e.description && <p className="whitespace-pre-line leading-relaxed">{e.description}</p>}
          {e.lineup.length > 0 && (
            <div>
              <h2 className="text-sm font-semibold uppercase tracking-wide text-muted">Lineup</h2>
              <ul className="mt-2 flex flex-wrap gap-2">
                {e.lineup.map((l) => (
                  <li key={l.name} className="rounded-full border border-line bg-surface px-3 py-1 text-sm">
                    {l.name}
                    {l.role && <span className="text-muted"> · {l.role}</span>}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      </div>

      <section>
        <h2 className="text-lg font-semibold">Pick a date &amp; time</h2>
        {data.sessions.length === 0 ? (
          <p className="mt-3 rounded-card border border-dashed border-line bg-surface p-6 text-sm text-muted">
            No upcoming dates{city ? " in this city" : ""}.
          </p>
        ) : (
          <div className="mt-3 space-y-5">
            {[...byDay].map(([day, sessions]) => (
              <div key={day}>
                <h3 className="text-sm font-medium text-muted">{day}</h3>
                <ul className="mt-2 grid gap-3 sm:grid-cols-2">
                  {sessions.map((s) => (
                    <li key={s.id} className="flex items-center justify-between gap-3 rounded-card border border-line bg-surface p-4 shadow-card">
                      <div>
                        <p className="font-medium">{formatShowTime(s.starts_at)}</p>
                        <p className="text-sm">{[s.venue_name, s.screen_name].filter(Boolean).join(", ")}</p>
                        <a href={s.map_url} target="_blank" rel="noopener noreferrer" className="text-xs text-primary">
                          {s.venue_address || "Open in Maps"} ↗
                        </a>
                        <p className="mt-1 text-xs text-muted">
                          {s.seating_mode === "seated" ? "Reserved seating" : "General admission"}
                          {s.min_price_paise > 0 ? ` · from ${formatPaise(s.min_price_paise)}` : ""}
                        </p>
                      </div>
                      {s.remaining > 0 ? (
                        <Link
                          href={`/sessions/${s.id}`}
                          className="rounded-btn bg-primary px-4 py-2 text-sm font-medium text-primary-fg hover:bg-primary-hover"
                        >
                          Book
                        </Link>
                      ) : (
                        <span className="text-sm font-medium text-muted">Sold out</span>
                      )}
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </div>
        )}
      </section>

      {e.terms && (
        <section className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
          <h2 className="font-medium">Terms &amp; conditions</h2>
          <p className="mt-2 whitespace-pre-line text-muted">{e.terms}</p>
        </section>
      )}
    </div>
  );
}
