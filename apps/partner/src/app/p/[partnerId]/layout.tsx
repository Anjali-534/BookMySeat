import Link from "next/link";
import { notFound } from "next/navigation";
import { requireUser, serverApi } from "@bookmyseat/web-core/server";
import { PanelShell, ROLE_LABELS, StatusBadge } from "@/components/PanelShell";
import { PartnerNav } from "@/components/PartnerNav";
import { authConfig } from "@/lib/auth-config";

type Props = { children: React.ReactNode; params: Promise<{ partnerId: string }> };

// Every page under /p/:partnerId. The API returns 404 for partners the
// caller doesn't belong to, so another partner's id shows Not Found.
export default async function PartnerLayout({ children, params }: Props) {
  const { partnerId } = await params;
  const user = await requireUser(authConfig);
  const api = await serverApi(authConfig);
  const { data, response } = await api.GET("/api/v1/partner/{partnerId}", { params: { path: { partnerId } } });
  if (response.status === 404) notFound();
  if (!data) {
    return (
      <PanelShell phone={user.phone}>
        <p className="text-danger">Couldn&apos;t load this partner (HTTP {response.status}).</p>
      </PanelShell>
    );
  }
  const p = data.partner;
  return (
    <PanelShell phone={user.phone}>
      <Link href="/dashboard" className="text-sm text-primary">← All businesses</Link>
      <div className="mt-2 flex flex-wrap items-center gap-3">
        <h1 className="text-2xl font-semibold">{p.display_name}</h1>
        <StatusBadge status={p.status} />
        <span className="text-sm text-muted">You are {ROLE_LABELS[data.my_role] ?? data.my_role}</span>
      </div>
      {p.status === "pending" && (
        <p className="mt-4 rounded-card bg-warning/10 px-4 py-3 text-sm text-warning">
          Your account is under review. You can set up venues and shows once it&apos;s approved.
        </p>
      )}
      {p.status === "rejected" && p.status_reason && (
        <p className="mt-4 rounded-card bg-danger/10 px-4 py-3 text-sm text-danger">Not approved: {p.status_reason}</p>
      )}
      <PartnerNav partnerId={partnerId} role={data.my_role} />
      <div className="mt-6">{children}</div>
    </PanelShell>
  );
}
