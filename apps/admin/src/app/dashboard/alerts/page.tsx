import Link from "next/link";
import { formatShowDate, formatShowTime, type OpsAlert } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { ResolveAlert } from "@/components/Alerts";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Alerts" };

const at = (t: string) => `${formatShowDate(t)}, ${formatShowTime(t)}`;

function AlertCard({ a }: { a: OpsAlert }) {
  return (
    <li className={`rounded-card border bg-surface p-4 text-sm shadow-card ${a.resolved_at ? "border-line opacity-70" : "border-danger/40"}`}>
      <p className="font-medium">{a.title}</p>
      <p className="mt-1">{a.body}</p>
      <p className="mt-2 text-xs text-muted">
        Opened {at(a.opened_at)}
        {a.reminded_at && !a.resolved_at && " · reminder sent"}
        {a.resolved_at && ` · closed ${at(a.resolved_at)}${a.resolution_note ? `: ${a.resolution_note}` : ""}`}
      </p>
      {a.order_id && (
        <Link href={`/dashboard/travel/${a.order_id}`} className="mt-2 inline-block text-primary">
          Open order {a.booking_code}
        </Link>
      )}
      {!a.resolved_at && a.kind === "wallet_low" && (
        <Link href="/dashboard/travel/wallet" className="mt-2 inline-block text-primary">
          Open supplier wallet
        </Link>
      )}
      {!a.resolved_at && (a.kind === "recon_mismatch" || a.kind === "refund_overdue") && <ResolveAlert alertId={a.id} />}
    </li>
  );
}

export default async function AlertsPage({ searchParams }: { searchParams: Promise<{ all?: string }> }) {
  const all = (await searchParams).all === "true";
  const api = await serverApi(authConfig);
  const res = await api.GET("/api/v1/admin/alerts", { params: { query: { all } } });
  const alerts = res.data?.alerts ?? [];
  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold">Alerts</h1>
          <p className="text-sm text-muted">
            Every admin is told when an alert opens, and once more if it is still open after 30 minutes. Booking and wallet alerts close by themselves once fixed; refund alerts close when the refund goes through, or when you close them.
          </p>
        </div>
        <Link href={all ? "/dashboard/alerts" : "/dashboard/alerts?all=true"} className="text-sm text-primary">
          {all ? "Show open only" : "Show closed too"}
        </Link>
      </div>
      {!res.data && <p className="text-sm text-danger">Alerts couldn&apos;t be loaded. Refresh to try again.</p>}
      {res.data && alerts.length === 0 && <p className="text-sm text-muted">Nothing needs attention.</p>}
      <ul className="space-y-3">
        {alerts.map((a) => (
          <AlertCard key={a.id} a={a} />
        ))}
      </ul>
    </div>
  );
}
