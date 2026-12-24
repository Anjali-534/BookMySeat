import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { ageLabel, formatShowDate, formatShowTime } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";
import { GAPicker } from "@/components/GAPicker";
import { SeatPicker } from "@/components/SeatPicker";

type Props = { params: Promise<{ sessionId: string }> };

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Book tickets", robots: { index: false } };

export default async function SessionPage({ params }: Props) {
  const { sessionId } = await params;
  const api = publicApi();
  const { data, response } = await api.GET("/api/v1/sessions/{sessionId}", { params: { path: { sessionId } } });
  if (response.status === 404 || !data) notFound();
  const s = data.session;
  const seated = s.seating_mode === "seated";
  const map = seated ? (await api.GET("/api/v1/sessions/{sessionId}/seats", { params: { path: { sessionId } } })).data : null;
  const tiers = s.cancellation_policy.tiers;

  return (
    <div className="space-y-6">
      <div>
        <Link href={`/events/${s.event_slug}?city=${s.city_slug}`} className="text-sm text-primary">← {s.event_title}</Link>
        <h1 className="mt-1 text-2xl font-semibold">{s.event_title}</h1>
        <p className="text-sm text-muted">
          {[s.venue_name, s.screen_name].filter(Boolean).join(", ")} · {formatShowDate(s.starts_at)}, {formatShowTime(s.starts_at)} ·{" "}
          {ageLabel(s.age_limit)}
          {s.language ? ` · ${s.language}` : ""}
        </p>
        <p className="mt-1 text-xs text-muted">
          {tiers.length === 0
            ? "Tickets can't be cancelled."
            : `Cancellation: ${tiers.map((t) => `${t.refund_bps / 100}% refund up to ${t.hours_before}h before`).join(", ")} (tickets only).`}
        </p>
      </div>
      {!s.bookable ? (
        <p className="rounded-card bg-warning/10 p-4 text-warning">This session is no longer open for booking.</p>
      ) : seated ? (
        map ? (
          <SeatPicker
            target={{ kind: "session", id: s.id }}
            prices={data.ticket_types
              .filter((t) => t.seat_category)
              .map((t) => ({ category: t.seat_category as string, price_paise: t.price_paise }))}
            categories={map.categories}
            feePaise={s.convenience_fee_paise}
            returnPath={`/sessions/${s.id}`}
          />
        ) : (
          <p className="text-sm text-muted">Seat map unavailable. Try again shortly.</p>
        )
      ) : (
        <GAPicker sessionId={s.id} ticketTypes={data.ticket_types} feePaise={s.convenience_fee_paise} />
      )}
    </div>
  );
}
