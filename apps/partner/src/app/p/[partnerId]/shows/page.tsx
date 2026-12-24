import Link from "next/link";
import { formatPaise, formatShowDate, formatShowTime } from "@bookmyseat/types";
import { publicApi, serverApi } from "@bookmyseat/web-core/server";
import { CancelShowButton, ShowForm, showLabel } from "@/components/InventoryForms";
import { StatusBadge } from "@/components/PanelShell";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string }> };

export const metadata = { title: "Shows" };

export default async function ShowsPage({ params }: Props) {
  const { partnerId } = await params;
  const api = await serverApi(authConfig);
  const [{ data: sh }, { data: sc }, { data: mv }] = await Promise.all([
    api.GET("/api/v1/partner/{partnerId}/shows", { params: { path: { partnerId } } }),
    api.GET("/api/v1/partner/{partnerId}/screens", { params: { path: { partnerId } } }),
    publicApi().GET("/api/v1/movies"),
  ]);
  const shows = sh?.shows ?? [];
  const now = Date.now();
  return (
    <div className="grid gap-6 lg:grid-cols-[1fr_380px]">
      <section className="rounded-card border border-line bg-surface shadow-card">
        <h2 className="border-b border-line px-5 py-3 font-medium">Shows ({shows.length})</h2>
        {shows.length === 0 ? (
          <p className="px-5 py-6 text-sm text-muted">Nothing scheduled.</p>
        ) : (
          <ul className="divide-y divide-line">
            {shows.map((s) => (
              <li key={s.id} className="flex flex-wrap items-center justify-between gap-2 px-5 py-3 text-sm">
                <div>
                  <Link href={`/p/${partnerId}/shows/${s.id}`} className="font-medium hover:text-primary">{s.movie_title}</Link>
                  <p className="text-xs text-muted">
                    {formatShowDate(s.starts_at)} {formatShowTime(s.starts_at)} · {s.venue_name}, {s.screen_name} · {s.language} {s.format}
                  </p>
                </div>
                <div className="flex items-center gap-3 text-right">
                  <span className="text-xs text-muted">
                    {s.seats_booked}/{s.seat_count} · {formatPaise(s.ticket_sales_paise)}
                  </span>
                  {s.status !== "scheduled" && <StatusBadge status={s.status} />}
                  {s.status === "scheduled" && Date.parse(s.starts_at) > now && (
                    <CancelShowButton partnerId={partnerId} showId={s.id} label={showLabel(s.movie_title, s.starts_at)} />
                  )}
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>
      <aside>
        <ShowForm partnerId={partnerId} screens={sc?.screens ?? []} movies={mv?.movies ?? []} />
      </aside>
    </div>
  );
}
