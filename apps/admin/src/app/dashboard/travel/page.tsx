import Link from "next/link";
import { formatPaise, formatShowDate, formatShowTime, TRAVEL_ORDER_STATUS_LABELS, VERTICAL_LABELS, type TravelOrderStatus } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { authConfig } from "@/lib/auth-config";
import { TravelOff } from "./off";

export const metadata = { title: "Travel orders" };

type Props = { searchParams: Promise<{ status?: string; code?: string; vertical?: string }> };

const ORDER: TravelOrderStatus[] = ["needs_attention", "ticketing", "fare_changed", "held", "confirmed", "failed", "cancelled", "operator_cancelled", "expired"];
const TONE: Partial<Record<TravelOrderStatus, string>> = {
  needs_attention: "bg-danger/10 text-danger",
  ticketing: "bg-warning/10 text-warning",
  fare_changed: "bg-warning/10 text-warning",
  confirmed: "bg-success/10 text-success",
};

export default async function TravelOrdersPage({ searchParams }: Props) {
  const sp = await searchParams;
  const status = ORDER.includes(sp.status as TravelOrderStatus) ? (sp.status as TravelOrderStatus) : undefined;
  const code = sp.code?.trim() || undefined;
  const vertical = sp.vertical === "bus" || sp.vertical === "flight" ? sp.vertical : undefined;
  const href = (p: { status?: string; vertical?: string }) => {
    const q = new URLSearchParams(Object.entries(p).filter((e): e is [string, string] => !!e[1])).toString();
    return `/dashboard/travel${q ? `?${q}` : ""}`;
  };
  const api = await serverApi(authConfig);
  const { data, response } = await api.GET("/api/v1/admin/travel/orders", { params: { query: { status, code, vertical } } });
  if (response.status === 404) return <TravelOff />;
  const orders = data?.orders ?? [];
  const counts = data?.counts ?? {};
  const chip = (on: boolean) => `rounded-full border px-3 py-1 text-xs ${on ? "border-ink bg-ink text-surface" : "border-line bg-surface hover:border-ink"}`;

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <h1 className="text-xl font-semibold">Travel orders</h1>
        <form className="flex gap-2">
          {status && <input type="hidden" name="status" value={status} />}
          {vertical && <input type="hidden" name="vertical" value={vertical} />}
          <input name="code" defaultValue={code} placeholder="Booking code (BKS…)" className="rounded-btn border border-line bg-surface px-3 py-1.5 text-sm" />
          <button className="rounded-btn bg-primary px-3 py-1.5 text-sm text-primary-fg">Find</button>
        </form>
      </div>
      {(counts.needs_attention ?? 0) > 0 && status !== "needs_attention" && (
        <Link href="/dashboard/travel?status=needs_attention" className="block rounded-card bg-danger/10 p-3 text-sm text-danger">
          {counts.needs_attention} {counts.needs_attention === 1 ? "order needs" : "orders need"} attention: paid, but the ticket status is unknown. Review now →
        </Link>
      )}
      <div className="flex flex-wrap gap-2" aria-label="Kind of travel">
        <Link href={href({ status })} className={chip(!vertical)}>Buses and flights</Link>
        <Link href={href({ status, vertical: "bus" })} className={chip(vertical === "bus")}>Buses</Link>
        <Link href={href({ status, vertical: "flight" })} className={chip(vertical === "flight")}>Flights</Link>
      </div>
      <div className="flex flex-wrap gap-2" aria-label="Status">
        <Link href={href({ vertical })} className={chip(!status)}>All</Link>
        {ORDER.map((s) => (
          <Link key={s} href={href({ status: s, vertical })} className={chip(status === s)}>
            {TRAVEL_ORDER_STATUS_LABELS[s]} · {counts[s] ?? 0}
          </Link>
        ))}
      </div>
      <div className="overflow-x-auto rounded-card border border-line bg-surface shadow-card">
        <table className="w-full text-left text-sm">
          <thead className="border-b border-line text-xs text-muted">
            <tr>
              <th className="px-3 py-2 font-medium">Booking</th>
              <th className="px-3 py-2 font-medium">Route</th>
              <th className="px-3 py-2 font-medium">Departs</th>
              <th className="px-3 py-2 font-medium">Status</th>
              <th className="px-3 py-2 text-right font-medium">Paid</th>
              <th className="px-3 py-2 font-medium">Supplier</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {orders.length === 0 && (
              <tr>
                <td colSpan={6} className="px-3 py-6 text-center text-muted">No orders.</td>
              </tr>
            )}
            {orders.map((o) => (
              <tr key={o.id} className="align-top">
                <td className="px-3 py-2">
                  <Link href={`/dashboard/travel/${o.id}`} className="font-mono text-primary">{o.code}</Link>
                  <span className="block text-xs text-muted">{VERTICAL_LABELS[o.vertical]} · {o.seat_count} {o.seat_count === 1 ? "seat" : "seats"}</span>
                </td>
                <td className="px-3 py-2">
                  {o.origin} → {o.destination}
                  <span className="block text-xs text-muted">{o.operator_name}</span>
                </td>
                <td className="px-3 py-2">{formatShowDate(o.departs_at)}, {formatShowTime(o.departs_at)}</td>
                <td className="px-3 py-2">
                  <span className={`rounded-full px-2 py-0.5 text-xs ${TONE[o.status] ?? "bg-bg text-muted"}`}>{TRAVEL_ORDER_STATUS_LABELS[o.status]}</span>
                  {o.attention_reason && <span className="mt-1 block text-xs text-danger">{o.attention_reason}</span>}
                </td>
                <td className="px-3 py-2 text-right">{formatPaise(o.total_paise)}</td>
                <td className="px-3 py-2 text-xs">
                  {o.supplier}
                  {o.pnr && <span className="block">PNR {o.pnr}</span>}
                  <span className="block text-muted">confirm ×{o.confirm_attempts} · checks ×{o.status_checks}</span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
