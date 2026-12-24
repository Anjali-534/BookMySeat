import Link from "next/link";
import { serverApi } from "@bookmyseat/web-core/server";
import { KycReview, VerifyBankButton } from "@/components/Phase2Forms";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ id: string }> };

export const metadata = { title: "Partner KYC" };

const fmt = (iso?: string | null) => (iso ? new Date(iso).toLocaleString("en-IN") : "—");

// Admins see status and last-4 values only: the API never returns a full PAN or account number.
export default async function PartnerKycPage({ params }: Props) {
  const { id } = await params;
  const api = await serverApi(authConfig);
  const [{ data }, { data: list }] = await Promise.all([
    api.GET("/api/v1/admin/partners/{id}/kyc", { params: { path: { id } } }),
    api.GET("/api/v1/admin/partners", { params: { query: { limit: 200 } } }),
  ]);
  const p = list?.partners.find((x) => x.id === id);
  if (!data) return <p className="text-danger">Couldn&apos;t load this partner.</p>;
  const k = data.kyc;
  const onHold = data.payout.status === "on_hold";
  return (
    <div className="max-w-3xl space-y-6">
      <Link href="/dashboard/partners" className="text-sm text-primary">← Partners</Link>
      <h1 className="text-xl font-semibold">{p?.display_name ?? "Partner"}</h1>

      <section className="space-y-3 rounded-card border border-line bg-surface p-5 shadow-card">
        <h2 className="font-medium">KYC · {k?.status ?? "not submitted"}</h2>
        {k ? (
          <dl className="grid grid-cols-[10rem_1fr] gap-y-1.5 text-sm">
            <dt className="text-muted">Legal name</dt>
            <dd>{k.legal_name}</dd>
            <dt className="text-muted">PAN</dt>
            <dd className="font-mono">••••••{k.pan_last4}</dd>
            <dt className="text-muted">GSTIN</dt>
            <dd className="font-mono">{k.gstin ?? "—"}</dd>
            <dt className="text-muted">Address</dt>
            <dd>{k.legal_address}</dd>
            <dt className="text-muted">Submitted</dt>
            <dd>{fmt(k.submitted_at)}</dd>
            <dt className="text-muted">Reviewed</dt>
            <dd>{fmt(k.reviewed_at)}</dd>
            {k.reject_reason && (
              <>
                <dt className="text-muted">Reject reason</dt>
                <dd>{k.reject_reason}</dd>
              </>
            )}
          </dl>
        ) : (
          <p className="text-sm text-muted">The owner hasn&apos;t submitted KYC yet.</p>
        )}
        {k && k.status !== "draft" && <KycReview partnerId={id} />}
      </section>

      <section className="space-y-3 rounded-card border border-line bg-surface p-5 shadow-card">
        <h2 className="font-medium">
          Bank accounts · payouts{" "}
          <span className={onHold ? "text-warning" : "text-success"}>{onHold ? "on hold" : "active"}</span>
        </h2>
        {onHold && <p className="text-sm text-warning">{data.payout.hold_reason}</p>}
        <p className="text-xs text-muted">Last verified {fmt(data.payout.bank_verified_at)}</p>
        {data.bank_accounts.length === 0 ? (
          <p className="text-sm text-muted">No bank accounts.</p>
        ) : (
          <ul className="divide-y divide-line text-sm">
            {data.bank_accounts.map((a) => (
              <li key={a.id} className="flex justify-between py-2">
                <span>
                  {a.holder_name} <span className="font-mono text-muted">••••{a.account_last4}</span> · {a.ifsc}
                </span>
                {a.is_primary && <span className="text-xs font-medium text-primary">Payout account</span>}
              </li>
            ))}
          </ul>
        )}
        {onHold && data.bank_accounts.some((a) => a.is_primary) && (
          <>
            <p className="text-xs text-muted">
              Check the primary account with the owner (e.g. penny drop) before resuming. Settlements and Route releases skipped while on hold are queued again.
            </p>
            <VerifyBankButton partnerId={id} />
          </>
        )}
      </section>
    </div>
  );
}
