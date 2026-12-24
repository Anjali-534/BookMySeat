import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { formatDateOnly, type Movie } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { Poster } from "@/components/Poster";
import { VerticalTabs } from "@/components/VerticalTabs";

type Props = { params: Promise<{ city: string }> };

export const dynamic = "force-dynamic";

async function load(slug: string) {
  const { data, response } = await publicApi().GET("/api/v1/cities/{slug}/movies", { params: { path: { slug } } });
  if (response.status === 404) return null;
  if (!data) throw new Error(`city movies failed: ${response.status}`);
  return data;
}

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const data = await load((await params).city);
  return data ? { title: `Movies in ${data.city.name}` } : {};
}

export default async function CityPage({ params }: Props) {
  const slug = (await params).city;
  const data = await load(slug);
  if (!data) notFound();
  return (
    <div className="space-y-10">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="space-y-3">
          <VerticalTabs city={slug} active="movies" />
          <h1 className="text-2xl font-semibold">Movies in {data.city.name}</h1>
        </div>
        <Link href="/" className="text-sm text-primary">Change city</Link>
      </div>

      <section>
        <h2 className="text-lg font-semibold">Now showing</h2>
        {data.now_showing.length === 0 ? (
          <p className="mt-3 rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">
            No shows scheduled in {data.city.name} yet. Run the seed script for demo shows (see README).
          </p>
        ) : (
          <MovieGrid movies={data.now_showing} city={slug} />
        )}
      </section>

      {data.coming_soon.length > 0 && (
        <section>
          <h2 className="text-lg font-semibold">Coming soon</h2>
          <MovieGrid movies={data.coming_soon} city={slug} comingSoon />
        </section>
      )}
    </div>
  );
}

function MovieGrid({ movies, city, comingSoon }: { movies: Movie[]; city: string; comingSoon?: boolean }) {
  return (
    <ul className="mt-4 grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5">
      {movies.map((m) => (
        <li key={m.id}>
          <Link href={`/movies/${m.slug}?city=${city}`} className="group block">
            <Poster slug={m.slug} title={m.title} posterUrl={m.poster_url} className="transition group-hover:opacity-90" />
            <p className="mt-2 font-medium leading-snug group-hover:text-primary">{m.title}</p>
            <p className="text-xs text-muted">
              {comingSoon ? `Releases ${formatDateOnly(m.release_date)}` : `${m.certificate} · ${m.genres.slice(0, 2).join(", ")}`}
            </p>
          </Link>
        </li>
      ))}
    </ul>
  );
}
