import Link from "next/link";
import { formatShowDate, formatShowTime } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { ReconcileButton } from "@/components/TravelAdmin";
import { CallsTable } from "@/components/TravelCalls";
import { authConfig } from "@/lib/auth-config";
import { TravelOff } from "../off";

export const metadata = { title: "Reconciliation" };

export default async function ReconciliationPage() {
  const api = await serverApi(authConfig);
  const [runs, calls] = await Promise.all([api.GET("/api/v1/admin/travel/reconciliation"), api.GET("/api/v1/admin/travel/calls")]);
  if (runs.response.status === 404) return <TravelOff />;
  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold">Reconciliation</h1>
          <p className="text-sm text-muted">
            The worker compares our orders with the supplier every hour: operator and airline cancellations are refunded in full, schedule changes are sent to customers, stuck orders are settled and mismatches flagged.
          </p>
        </div>
        <ReconcileButton />
      </div>
      <section className="space-y-3">
        <h2 className="font-medium">Last runs</h2>
        {(runs.data?.runs ?? []).length === 0 && <p className="text-sm text-muted">No runs yet.</p>}
        {(runs.data?.runs ?? []).map((r) => (
          <div key={r.id} className="rounded-card border border-line bg-surface p-4 text-sm shadow-card">
            <p>
              <span className="font-medium">
                {formatShowDate(r.started_at)}, {formatShowTime(r.started_at)}
              </span>
              <span className="text-muted">
                {" "}· checked {r.checked} · changed {r.changed} ·{" "}
              </span>
              <span className={r.errors > 0 ? "text-danger" : "text-muted"}>errors {r.errors}</span>
              {!r.finished_at && <span className="ml-2 text-warning">still running or interrupted</span>}
            </p>
            {r.notes.length > 0 && (
              <ul className="mt-2 space-y-1 text-xs">
                {r.notes.map((n, i) => (
                  <li key={i}>
                    <Link href={`/dashboard/travel/${n.order_id}`} className="font-mono text-primary">{n.code}</Link> {n.from} → {n.to}: {n.detail}
                  </li>
                ))}
              </ul>
            )}
          </div>
        ))}
      </section>
      <section className="rounded-card border border-line bg-surface p-4 text-sm shadow-card">
        <h2 className="font-medium">Recent supplier calls</h2>
        <CallsTable calls={calls.data?.calls ?? []} />
      </section>
    </div>
  );
}
