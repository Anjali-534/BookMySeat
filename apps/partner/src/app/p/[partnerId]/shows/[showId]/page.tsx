import Link from "next/link";
import { notFound } from "next/navigation";
import { formatPaise, formatShowDate, formatShowTime } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { StatusBadge } from "@/components/PanelShell";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string; showId: string }> };

export const metadata = { title: "Show bookings" };

export default async function ShowBookingsPage({ params }: Props) {
  const { partnerId, showId } = await params;
  const api = await serverApi(authConfig);
  const { data, response } = await api.GET("/api/v1/partner/{partnerId}/shows/{showId}/bookings", {
    params: { path: { partnerId, showId } },
  });
  if (response.status === 404 || !data) notFound();
  const confirmed = data.bookings.filter((b) => b.status === "confirmed");
  const gross = confirmed.reduce((a, b) => a + b.ticket_amount_paise, 0);
  const scanned = confirmed.filter((b) => b.checked_in_at).length;
  return (
    <div className="space-y-4">
      <Link href={`/p/${partnerId}/shows`} className="text-sm text-primary">← Shows</Link>
      <div className="flex flex-wrap items-center gap-3">
        <h2 className="text-lg font-semibold">
          {formatShowDate(data.show.starts_at)}, {formatShowTime(data.show.starts_at)} · {data.show.language} {data.show.format}
        </h2>
        <StatusBadge status={data.show.status} />
      </div>
      <p className="text-sm text-muted">
        {confirmed.length} bookings · {confirmed.reduce((a, b) => a + b.seat_count, 0)} seats · {formatPaise(gross)} ticket value ·{" "}
        {scanned} scanned
      </p>
      <div className="overflow-x-auto rounded-card border border-line bg-surface shadow-card">
        <table className="w-full text-left text-sm">
          <thead className="border-b border-line text-xs text-muted">
            <tr>
              <th className="px-4 py-2 font-medium">Code</th>
              <th className="px-4 py-2 font-medium">Seats</th>
              <th className="px-4 py-2 font-medium">Tickets</th>
              <th className="px-4 py-2 font-medium">Status</th>
              <th className="px-4 py-2 font-medium">Gate</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {data.bookings.map((b) => (
              <tr key={b.id}>
                <td className="px-4 py-2 font-mono">{b.code}</td>
                <td className="px-4 py-2">{b.seats}</td>
                <td className="px-4 py-2">{formatPaise(b.ticket_amount_paise)}</td>
                <td className="px-4 py-2 capitalize">{b.status}</td>
                <td className="px-4 py-2">{b.checked_in_at ? formatShowTime(b.checked_in_at) : "—"}</td>
              </tr>
            ))}
            {data.bookings.length === 0 && (
              <tr>
                <td colSpan={5} className="px-4 py-6 text-center text-muted">No bookings yet.</td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
