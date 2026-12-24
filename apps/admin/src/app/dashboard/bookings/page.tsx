import { formatPaise, formatShowDate, formatShowTime } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Bookings" };

type Props = { searchParams: Promise<{ code?: string }> };

export default async function BookingsPage({ searchParams }: Props) {
  const { code } = await searchParams;
  const api = await serverApi(authConfig);
  const res = code ? await api.GET("/api/v1/admin/bookings", { params: { query: { code } } }) : null;
  const b = res?.data?.booking;
  return (
    <div className="max-w-2xl space-y-4">
      <h1 className="text-xl font-semibold">Find a booking</h1>
      <form className="flex gap-2">
        <input name="code" defaultValue={code} placeholder="Booking code" className="flex-1 rounded-btn border border-line px-3 py-2 font-mono uppercase" />
        <button className="rounded-btn bg-primary px-4 py-2 font-medium text-primary-fg">Search</button>
      </form>
      {code && !b && <p className="text-sm text-muted">No booking with code {code}.</p>}
      {b && (
        <div className="space-y-3 rounded-card border border-line bg-surface p-5 text-sm shadow-card">
          <p className="font-mono text-lg font-semibold">{b.code}</p>
          <p>
            {b.movie_title} · {b.venue_name} · {formatShowDate(b.starts_at)} {formatShowTime(b.starts_at)}
          </p>
          <p className="text-muted">
            Customer {b.user_phone} · {b.seat_count} seats · status <span className="font-medium">{b.status}</span>
            {b.cancel_reason ? ` (${b.cancel_reason})` : ""}
            {b.checked_in_at ? " · scanned" : ""}
          </p>
          <p>
            Paid {formatPaise(b.total_paise)} = tickets {formatPaise(b.ticket_amount_paise)} + fee {formatPaise(b.fee_paise)} + GST{" "}
            {formatPaise(b.fee_gst_paise)}
          </p>
          {res?.data?.refunds.map((r) => (
            <p key={r.id} className="text-muted">
              Refund {formatPaise(r.amount_paise)} · {r.reason} · {r.status}
            </p>
          ))}
        </div>
      )}
    </div>
  );
}
