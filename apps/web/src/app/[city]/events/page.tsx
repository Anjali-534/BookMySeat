import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { formatPaise, formatShowDate, formatShowTime, type Banner, type CityEvent } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { Poster } from "@/components/Poster";
import { VerticalTabs } from "@/components/VerticalTabs";

type When = "all" | "today" | "weekend" | "date";
type Props = {
  params: Promise<{ city: string }>;
  searchParams: Promise<{ category?: string; when?: string; date?: string }>;
};

export const dynamic = "force-dynamic";

const WHEN: { key: When; label: string }[] = [
  { key: "all", label: "Any day" },
  { key: "today", label: "Today" },
  { key: "weekend", label: "This weekend" },
];

async function load(slug: string, category?: string, when?: When, date?: string) {
  const api = publicApi();
  const [list, home] = await Promise.all([
    api.GET("/api/v1/cities/{slug}/events", {
      params: { path: { slug }, query: { category: category || undefined, when: when === "all" ? undefined : when, date } },
    }),
    api.GET("/api/v1/cities/{slug}/home", { params: { path: { slug } } }),
  ]);
  if (list.response.status === 404) return null;
  if (list.response.status === 400) return { bad: true as const };
  if (!list.data) throw new Error(`city events failed: ${list.response.status}`);
  return { ...list.data, banners: home.data?.banners?.events ?? [], featured: home.data?.featured_events ?? [] };
}

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const { city } = await params;
  return { title: `Events in ${city.charAt(0).toUpperCase()}${city.slice(1)}` };
}

export default async function CityEventsPage({ params, searchParams }: Props) {
  const { city } = await params;
  const sp = await searchParams;
  const when: When = sp.when === "today" || sp.when === "weekend" || sp.when === "date" ? sp.when : "all";
  const date = when === "date" && /^\d{4}-\d{2}-\d{2}$/.test(sp.date ?? "") ? sp.date : undefined;
  const data = await load(city, sp.category, when === "date" && !date ? "all" : when, date);
  if (!data) notFound();
  if ("bad" in data) notFound();

  const href = (q: { category?: string; when?: When; date?: string }) => {
    const u = new URLSearchParams();
    const cat = "category" in q ? q.category : sp.category;
    const w = "when" in q ? q.when : when;
    if (cat) u.set("category", cat);
    if (w && w !== "all") u.set("when", w);
    const d = "date" in q ? q.date : date;
    if (w === "date" && d) u.set("date", d);
    const s = u.toString();
    return `/${city}/events${s ? `?${s}` : ""}`;
  };
  const chip = (active: boolean) =>
    `rounded-full border px-3 py-1 text-sm transition ${active ? "border-ink bg-ink text-surface" : "border-line bg-surface text-muted hover:text-ink"}`;

  return (
    <div className="space-y-8">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="space-y-3">
          <VerticalTabs city={city} active="events" />
          <h1 className="text-2xl font-semibold">Events in {data.city.name}</h1>
        </div>
        <Link href="/" className="text-sm text-primary">Change city</Link>
      </div>

      {data.banners.length > 0 && <Banners items={data.banners} />}

      {data.featured.length > 0 && !sp.category && when === "all" && (
        <section>
          <h2 className="text-lg font-semibold">Featured</h2>
          <ul className="mt-3 flex gap-4 overflow-x-auto pb-2">
            {data.featured.map((e) => (
              <li key={e.id} className="w-40 shrink-0">
                <Link href={`/events/${e.slug}?city=${city}`} className="group block">
                  <Poster slug={e.slug} title={e.title} posterUrl={e.poster_url} className="group-hover:opacity-90" />
                  <p className="mt-2 text-sm font-medium group-hover:text-primary">{e.title}</p>
                  <p className="text-xs text-muted">{formatShowDate(e.next_session_at)}</p>
                </Link>
              </li>
            ))}
          </ul>
        </section>
      )}

      <div className="space-y-3">
        <div className="flex flex-wrap gap-2" aria-label="Category">
          <Link href={href({ category: undefined })} className={chip(!sp.category)}>All</Link>
          {data.categories.map((c) => (
            <Link key={c.slug} href={href({ category: c.slug })} className={chip(sp.category === c.slug)}>
              {c.name}
            </Link>
          ))}
        </div>
        <div className="flex flex-wrap items-center gap-2" aria-label="When">
          {WHEN.map((w) => (
            <Link key={w.key} href={href({ when: w.key })} className={chip(when === w.key && !(w.key === "all" && date))}>
              {w.label}
            </Link>
          ))}
          <form action={`/${city}/events`} className="flex items-center gap-2">
            {sp.category && <input type="hidden" name="category" value={sp.category} />}
            <input type="hidden" name="when" value="date" />
            <label className="sr-only" htmlFor="event-date">Pick a date</label>
            <input
              id="event-date"
              type="date"
              name="date"
              defaultValue={date}
              className={`${chip(when === "date" && !!date)} py-0.5`}
            />
            <button type="submit" className="text-sm text-primary">Go</button>
          </form>
        </div>
      </div>

      {data.events.length === 0 ? (
        <p className="rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">
          No events match. Try another day or category{data.categories.length ? "" : ", or run the seed script for demo events"}.
        </p>
      ) : (
        <EventGrid events={data.events} city={city} />
      )}
    </div>
  );
}

function EventGrid({ events, city }: { events: CityEvent[]; city: string }) {
  return (
    <ul className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5">
      {events.map((e) => (
        <li key={e.id}>
          <Link href={`/events/${e.slug}?city=${city}`} className="group block">
            <Poster slug={e.slug} title={e.title} posterUrl={e.poster_url} className="transition group-hover:opacity-90" />
            <p className="mt-2 font-medium leading-snug group-hover:text-primary">{e.title}</p>
            <p className="text-xs text-muted">
              {formatShowDate(e.next_session_at)}, {formatShowTime(e.next_session_at)}
              {e.session_count > 1 ? ` +${e.session_count - 1} more` : ""}
            </p>
            <p className="text-xs text-muted">{e.venue_name}</p>
            {e.min_price_paise > 0 && <p className="mt-0.5 text-sm font-medium">From {formatPaise(e.min_price_paise)}</p>}
          </Link>
        </li>
      ))}
    </ul>
  );
}

function Banners({ items }: { items: Banner[] }) {
  return (
    <div className="flex gap-4 overflow-x-auto pb-2">
      {items.map((b) => {
        const body = (
          <div
            className="flex h-36 w-80 shrink-0 flex-col justify-end rounded-card bg-gradient-to-br from-primary to-accent p-5 text-white shadow-card"
            style={b.image_url ? { backgroundImage: `url(${b.image_url})`, backgroundSize: "cover" } : undefined}
          >
            <p className="text-lg font-semibold leading-tight">{b.title}</p>
            {b.subtitle && <p className="text-sm text-white/80">{b.subtitle}</p>}
          </div>
        );
        return b.link_url ? (
          <Link key={b.id} href={b.link_url}>{body}</Link>
        ) : (
          <div key={b.id}>{body}</div>
        );
      })}
    </div>
  );
}
