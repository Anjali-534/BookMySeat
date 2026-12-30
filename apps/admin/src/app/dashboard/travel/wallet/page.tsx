import Link from "next/link";
import { formatPaise, formatShowDate, formatShowTime } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { TopUpForm } from "@/components/TravelAdmin";
import { authConfig } from "@/lib/auth-config";
import { TravelOff } from "../off";

export const metadata = { title: "Supplier wallet" };

const KIND: Record<string, string> = { topup: "Top-up", ticket: "Ticket", refund: "Refund", adjustment: "Adjustment" };

type Props = { searchParams: Promise<{ vertical?: string }> };

export default async function WalletPage({ searchParams }: Props) {
  const vertical = (await searchParams).vertical === "flight" ? "flight" : "bus";
  const api = await serverApi(authConfig);
  const { data, response } = await api.GET("/api/v1/admin/travel/wallet", { params: { query: { vertical } } });
  const tab = (v: string, label: string) => (
    <Link
      href={`/dashboard/travel/wallet?vertical=${v}`}
      aria-current={vertical === v ? "page" : undefined}
      className={`rounded-full border px-3 py-1 text-xs ${vertical === v ? "border-ink bg-ink text-surface" : "border-line bg-surface hover:border-ink"}`}
    >
      {label}
    </Link>
  );
  const tabs = <div className="flex gap-2">{tab("bus", "Bus supplier")}{tab("flight", "Flight supplier")}</div>;
  if (!data) {
    return (
      <div className="space-y-4">
        {tabs}
        {response.status === 404 ? <TravelOff /> : <p className="text-sm text-danger">Couldn&apos;t load the wallet.</p>}
      </div>
    );
  }
  return (
    <div className="space-y-4">
      {tabs}
      <h1 className="text-xl font-semibold">Supplier wallet · {data.supplier}</h1>
      <div className={`rounded-card border p-4 shadow-card ${data.low ? "border-danger bg-danger/5" : "border-line bg-surface"}`}>
        <p className="text-xs text-muted">Balance at the supplier</p>
        <p className="text-2xl font-semibold">{data.balance_paise === null ? "Unknown" : formatPaise(data.balance_paise)}</p>
        {data.balance_error && <p className="text-sm text-danger">The supplier didn&apos;t answer: {data.balance_error}</p>}
        <p className="mt-1 text-sm text-muted">Minimum kept: {formatPaise(data.min_balance_paise)} (WALLET_MIN_BALANCE_PAISE)</p>
        {data.low && (
          <p className="mt-2 text-sm text-danger">
            Low balance: new {vertical} bookings are refused before payment until the wallet is topped up.
          </p>
        )}
      </div>
      <TopUpForm vertical={vertical} />
      <div className="overflow-x-auto rounded-card border border-line bg-surface shadow-card">
        <table className="w-full text-left text-sm">
          <thead className="border-b border-line text-xs text-muted">
            <tr>
              <th className="px-3 py-2 font-medium">When</th>
              <th className="px-3 py-2 font-medium">Kind</th>
              <th className="px-3 py-2 text-right font-medium">Amount</th>
              <th className="px-3 py-2 text-right font-medium">Supplier balance</th>
              <th className="px-3 py-2 font-medium">Note</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {data.ledger.length === 0 && (
              <tr>
                <td colSpan={5} className="px-3 py-6 text-center text-muted">No entries yet.</td>
              </tr>
            )}
            {data.ledger.map((e) => (
              <tr key={e.id}>
                <td className="whitespace-nowrap px-3 py-2">{formatShowDate(e.created_at)}, {formatShowTime(e.created_at)}</td>
                <td className="px-3 py-2">{KIND[e.kind] ?? e.kind}</td>
                <td className={`px-3 py-2 text-right ${e.amount_paise < 0 ? "text-danger" : "text-success"}`}>
                  {e.amount_paise < 0 ? "−" : "+"}{formatPaise(Math.abs(e.amount_paise))}
                </td>
                <td className="px-3 py-2 text-right">{e.supplier_balance_paise === null ? "" : formatPaise(e.supplier_balance_paise)}</td>
                <td className="px-3 py-2 text-xs">
                  {e.note}
                  {e.order_id && (
                    <Link href={`/dashboard/travel/${e.order_id}`} className="ml-1 text-primary">order →</Link>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
