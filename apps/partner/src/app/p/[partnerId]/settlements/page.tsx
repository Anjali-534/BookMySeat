import { formatPaise, formatShowDate, formatShowTime } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string }> };

export const metadata = { title: "Settlements" };

const STATUS: Record<string, string> = {
  pending: "Pending payout",
  released: "Released to your account",
  paid: "Paid",
};

export default async function SettlementsPage({ params }: Props) {
  const { partnerId } = await params;
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/partner/{partnerId}/settlements", { params: { path: { partnerId } } });
  const rows = data?.settlements ?? [];
  return (
    <div className="space-y-4">
      <p className="max-w-3xl text-sm text-muted">
        Each show is settled after it ends. From the ticket value we deduct our commission (on the value before GST) plus 18% GST
        on it, <strong>TCS at 0.5% of the ticket value excluding GST</strong>, and <strong>TDS at 0.1% of the gross amount
        credited</strong> (ticket value including GST). TCS and TDS are deposited with the government in your name.
      </p>
      <div className="overflow-x-auto rounded-card border border-line bg-surface shadow-card">
        <table className="w-full text-right text-sm">
          <thead className="border-b border-line text-xs text-muted">
            <tr>
              <th className="px-3 py-2 text-left font-medium">Show</th>
              <th className="px-3 py-2 font-medium">Tickets (incl. GST)</th>
              <th className="px-3 py-2 font-medium">Taxable value</th>
              <th className="px-3 py-2 font-medium">Commission + GST</th>
              <th className="px-3 py-2 font-medium">TCS 0.5%</th>
              <th className="px-3 py-2 font-medium">TDS 0.1%</th>
              <th className="px-3 py-2 font-medium">Net payable</th>
              <th className="px-3 py-2 text-left font-medium">Payout</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {rows.map((s) => (
              <tr key={s.id}>
                <td className="px-3 py-2 text-left">
                  <span className="font-medium">{s.movie_title}</span>
                  <span className="block text-xs text-muted">
                    {formatShowDate(s.starts_at)} {formatShowTime(s.starts_at)} · {s.screen_name} · {s.seat_count} seats
                  </span>
                </td>
                <td className="px-3 py-2">{formatPaise(s.ticket_gross_paise)}</td>
                <td className="px-3 py-2">{formatPaise(s.taxable_value_paise)}</td>
                <td className="px-3 py-2">−{formatPaise(s.commission_paise + s.commission_gst_paise)}</td>
                <td className="px-3 py-2">−{formatPaise(s.tcs_paise)}</td>
                <td className="px-3 py-2">−{formatPaise(s.tds_paise)}</td>
                <td className="px-3 py-2 font-semibold">{formatPaise(s.net_payable_paise)}</td>
                <td className="px-3 py-2 text-left text-xs">
                  {STATUS[s.status] ?? s.status}
                  <span className="block text-muted">{s.payout_mode === "route" ? "Razorpay Route" : "Bank transfer"}</span>
                </td>
              </tr>
            ))}
            {rows.length === 0 && (
              <tr>
                <td colSpan={8} className="px-3 py-6 text-center text-muted">Settlements appear here after each show ends.</td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
