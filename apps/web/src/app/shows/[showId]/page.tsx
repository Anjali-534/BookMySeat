import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { formatDuration, formatShowDate, formatShowTime } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { SeatPicker } from "@/components/SeatPicker";

type Props = { params: Promise<{ showId: string }> };

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Select seats", robots: { index: false } };

export default async function ShowPage({ params }: Props) {
  const { showId } = await params;
  const { data, response } = await publicApi().GET("/api/v1/shows/{showId}", { params: { path: { showId } } });
  if (response.status === 404 || !data) notFound();
  const s = data.show;
  return (
    <div className="space-y-6">
      <div>
        <Link href={`/movies/${s.movie_slug}?city=${s.city_slug}`} className="text-sm text-primary">← {s.movie_title}</Link>
        <h1 className="mt-1 text-2xl font-semibold">{s.movie_title}</h1>
        <p className="text-sm text-muted">
          {s.venue_name} · {s.screen_name} · {formatShowDate(s.starts_at)}, {formatShowTime(s.starts_at)} · {s.language} {s.format} ·{" "}
          {s.certificate} · {formatDuration(s.duration_min)}
        </p>
      </div>
      {s.bookable ? (
        <SeatPicker
          target={{ kind: "show", id: s.id }}
          prices={data.prices}
          categories={data.categories}
          feePaise={s.convenience_fee_paise}
          returnPath={`/shows/${s.id}`}
        />
      ) : (
        <p className="rounded-card bg-warning/10 p-4 text-warning">This show is no longer open for booking.</p>
      )}
    </div>
  );
}
