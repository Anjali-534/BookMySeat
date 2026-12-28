import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { formatDateOnly, formatDuration, formatPaise, formatShowTime, isComingSoon } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { Poster } from "@/components/Poster";

type Props = {
  params: Promise<{ slug: string }>;
  searchParams: Promise<{ city?: string; date?: string }>;
};

export const dynamic = "force-dynamic";

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const { data } = await publicApi().GET("/api/v1/movies/{slug}", { params: { path: { slug: (await params).slug } } });
  return data ? { title: data.movie.title, description: data.movie.synopsis } : {};
}

export default async function MoviePage({ params, searchParams }: Props) {
  const { slug } = await params;
  const { city, date } = await searchParams;
  const api = publicApi();
  const { data: md, response } = await api.GET("/api/v1/movies/{slug}", { params: { path: { slug } } });
  if (response.status === 404 || !md) notFound();
  const m = md.movie;
  const comingSoon = isComingSoon(m.release_date);
  const shows = city
    ? (await api.GET("/api/v1/movies/{slug}/shows", { params: { path: { slug }, query: { city, date } } })).data
    : undefined;

  return (
    <div className="space-y-8">
      <div className="grid gap-6 sm:grid-cols-[200px_1fr]">
        <div className="max-w-[200px]">
          <Poster slug={m.slug} title={m.title} posterUrl={m.poster_url} />
        </div>
        <div>
          <h1 className="text-3xl font-bold">{m.title}</h1>
          {comingSoon && (
            <p className="mt-2 inline-block rounded-full bg-bg px-2.5 py-0.5 text-xs font-medium text-muted">Coming soon</p>
          )}
          <p className="mt-2 text-sm text-muted">
            {m.certificate} · {formatDuration(m.duration_min)} · {m.genres.join(", ")} · {m.languages.join(", ")}
          </p>
          <p className="mt-1 text-sm text-muted">Release: {formatDateOnly(m.release_date)}</p>
          <p className="mt-4 max-w-2xl leading-relaxed">{m.synopsis}</p>
        </div>
      </div>

      {!city ? (
        <p className="text-sm text-muted">
          <Link href="/" className="text-primary">Pick a city</Link> to see showtimes.
        </p>
      ) : !shows ? (
        <p className="text-sm text-danger">Couldn&apos;t load showtimes.</p>
      ) : (
        <section>
          <h2 className="text-lg font-semibold">Showtimes in {shows.city.name}</h2>
          {shows.dates.length === 0 ? (
            <p className="mt-3 text-sm text-muted">
              {comingSoon
                ? `Coming soon. Releases ${formatDateOnly(m.release_date)}; bookings open once cinemas in ${shows.city.name} list shows.`
                : `No upcoming shows in ${shows.city.name}.`}
            </p>
          ) : (
            <>
              <nav className="mt-3 flex gap-2 overflow-x-auto pb-1" aria-label="Dates">
                {shows.dates.map((d) => (
                  <Link
                    key={d}
                    href={`/movies/${slug}?city=${city}&date=${d}`}
                    aria-current={d === shows.date ? "date" : undefined}
                    className={`whitespace-nowrap rounded-btn border px-3 py-2 text-sm ${
                      d === shows.date ? "border-primary bg-primary text-primary-fg" : "border-line bg-surface hover:border-primary"
                    }`}
                  >
                    {formatDateOnly(d)}
                  </Link>
                ))}
              </nav>
              <ul className="mt-4 space-y-3">
                {shows.venues.map((v) => (
                  <li key={v.venue_id} className="rounded-card border border-line bg-surface p-4 shadow-card">
                    <p className="font-medium">{v.name}</p>
                    <p className="text-xs text-muted">{v.address}</p>
                    <div className="mt-3 flex flex-wrap gap-2">
                      {v.shows.map((s) => {
                        const soldOut = s.seats_available === 0;
                        const fast = !soldOut && s.seats_available / s.seat_count < 0.2;
                        return (
                          <Link
                            key={s.id}
                            href={soldOut ? "#" : `/shows/${s.id}`}
                            aria-disabled={soldOut}
                            className={`rounded-btn border px-3 py-2 text-center text-sm ${
                              soldOut
                                ? "pointer-events-none border-line text-muted line-through"
                                : fast
                                  ? "border-warning text-warning hover:bg-warning/5"
                                  : "border-success text-success hover:bg-success/5"
                            }`}
                          >
                            <span className="block font-medium">{formatShowTime(s.starts_at)}</span>
                            <span className="block text-[11px] text-muted">
                              {s.language} · {s.format} · from {formatPaise(s.min_price_paise)}
                            </span>
                          </Link>
                        );
                      })}
                    </div>
                  </li>
                ))}
              </ul>
            </>
          )}
        </section>
      )}
    </div>
  );
}
