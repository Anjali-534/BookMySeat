import Link from "next/link";
import { formatPaise, formatShowDate, formatShowTime } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string }> };

export default async function PartnerHome({ params }: Props) {
  const { partnerId } = await params;
  const api = await serverApi(authConfig);
  const [{ data: pd }, { data: sd }] = await Promise.all([
    api.GET("/api/v1/partner/{partnerId}", { params: { path: { partnerId } } }),
    api.GET("/api/v1/partner/{partnerId}/shows", { params: { path: { partnerId } } }),
  ]);
  const role = pd?.my_role;
  if (role === "gate_staff") {
    return (
      <Link href={`/p/${partnerId}/checkin`} className="inline-block rounded-btn bg-primary px-5 py-3 font-medium text-primary-fg">
        Open gate check-in
      </Link>
    );
  }
  const p = pd?.partner;
  const shows = sd?.shows ?? [];
  const now = Date.now();
  const upcoming = shows.filter((s) => s.status === "scheduled" && Date.parse(s.starts_at) > now);
  const today = new Intl.DateTimeFormat("en-CA", { timeZone: "Asia/Kolkata" }).format(new Date());
  const todays = shows.filter((s) => new Intl.DateTimeFormat("en-CA", { timeZone: "Asia/Kolkata" }).format(new Date(s.starts_at)) === today);
  const sales = todays.reduce((a, s) => a + s.ticket_sales_paise, 0);
  const seats = todays.reduce((a, s) => a + s.seats_booked, 0);

  return (
    <div className="space-y-6">
      <div className="grid gap-4 sm:grid-cols-3">
        <Stat label="Today's ticket sales" value={formatPaise(sales)} />
        <Stat label="Seats sold today" value={String(seats)} />
        <Stat label="Upcoming shows" value={String(upcoming.length)} />
      </div>
      {p && (
        <p className="text-sm text-muted">
          Convenience fee {formatPaise(p.convenience_fee_paise)}/ticket (paid by the customer, plus GST) · Commission{" "}
          {(p.commission_bps / 100).toFixed(1)}% of ticket value before GST
        </p>
      )}
      <section className="rounded-card border border-line bg-surface shadow-card">
        <h2 className="border-b border-line px-5 py-3 font-medium">Next shows</h2>
        {upcoming.length === 0 ? (
          <p className="px-5 py-6 text-sm text-muted">
            No upcoming shows. <Link href={`/p/${partnerId}/shows`} className="text-primary">Schedule one</Link>
          </p>
        ) : (
          <ul className="divide-y divide-line">
            {upcoming.slice(0, 8).map((s) => (
              <li key={s.id}>
                <Link href={`/p/${partnerId}/shows/${s.id}`} className="flex flex-wrap justify-between gap-2 px-5 py-3 text-sm hover:bg-bg">
                  <span>
                    <span className="font-medium">{s.movie_title}</span>
                    <span className="text-muted">
                      {" "}· {s.venue_name}, {s.screen_name} · {formatShowDate(s.starts_at)} {formatShowTime(s.starts_at)}
                    </span>
                  </span>
                  <span className="text-muted">
                    {s.seats_booked}/{s.seat_count} sold
                  </span>
                </Link>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-card border border-line bg-surface p-5 shadow-card">
      <p className="text-xs text-muted">{label}</p>
      <p className="mt-1 text-2xl font-semibold">{value}</p>
    </div>
  );
}
