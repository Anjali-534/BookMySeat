import { formatPaise, formatShowDate } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Settlements" };

export default async function AdminSettlementsPage() {
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/admin/settlements");
  const rows = data?.settlements ?? [];
  const sum = (k: "tcs_paise" | "tds_paise" | "net_payable_paise" | "commission_paise") => rows.reduce((a, r) => a + r[k], 0);
  return (
    <div className="space-y-4">
      <h1 className="text-xl font-semibold">Settlements</h1>
      <p className="text-sm text-muted">
        Last {rows.length} shows · commission {formatPaise(sum("commission_paise"))} · TCS to deposit {formatPaise(sum("tcs_paise"))} ·
        TDS to deposit {formatPaise(sum("tds_paise"))} · payable to partners {formatPaise(sum("net_payable_paise"))}
      </p>
      <div className="overflow-x-auto rounded-card border border-line bg-surface shadow-card">
        <table className="w-full text-right text-sm">
          <thead className="border-b border-line text-xs text-muted">
            <tr>
              <th className="px-3 py-2 text-left font-medium">Partner / show</th>
              <th className="px-3 py-2 font-medium">Gross</th>
              <th className="px-3 py-2 font-medium">Taxable</th>
              <th className="px-3 py-2 font-medium">TCS</th>
              <th className="px-3 py-2 font-medium">TDS</th>
              <th className="px-3 py-2 font-medium">Net</th>
              <th className="px-3 py-2 text-left font-medium">Payout</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {rows.map((s) => (
              <tr key={s.id}>
                <td className="px-3 py-2 text-left">
                  {s.partner_name}
                  <span className="block text-xs text-muted">{s.movie_title} · {formatShowDate(s.starts_at)}</span>
                </td>
                <td className="px-3 py-2">{formatPaise(s.ticket_gross_paise)}</td>
                <td className="px-3 py-2">{formatPaise(s.taxable_value_paise)}</td>
                <td className="px-3 py-2">{formatPaise(s.tcs_paise)}</td>
                <td className="px-3 py-2">{formatPaise(s.tds_paise)}</td>
                <td className="px-3 py-2 font-medium">{formatPaise(s.net_payable_paise)}</td>
                <td className="px-3 py-2 text-left text-xs">{s.payout_mode} · {s.status}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
