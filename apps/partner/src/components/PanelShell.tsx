import Link from "next/link";
import { brand } from "@bookmyseat/brand";
import { LogoutButton } from "@bookmyseat/web-core/client";
import { authConfig } from "@/lib/auth-config";

export function PanelShell({ children, phone }: { children: React.ReactNode; phone: string }) {
  return (
    <>
      <header className="border-b border-line bg-surface">
        <div className="mx-auto flex h-14 max-w-6xl items-center justify-between gap-4 px-4">
          <Link href="/dashboard" className="font-semibold text-ink">
            {brand.partnerPanelName}
          </Link>
          <div className="flex items-center gap-3">
            <span className="hidden text-sm text-muted sm:inline">{phone}</span>
            <LogoutButton loginPath={authConfig.loginPath} />
          </div>
        </div>
      </header>
      <main className="mx-auto max-w-6xl px-4 py-8">{children}</main>
    </>
  );
}

const STATUS_STYLES: Record<string, string> = {
  approved: "bg-success/10 text-success",
  pending: "bg-warning/10 text-warning",
  rejected: "bg-danger/10 text-danger",
  suspended: "bg-danger/10 text-danger",
};

export function StatusBadge({ status }: { status: string }) {
  return (
    <span className={`rounded-full px-2 py-0.5 text-xs font-medium capitalize ${STATUS_STYLES[status] ?? "bg-bg text-muted"}`}>
      {status}
    </span>
  );
}

export const ROLE_LABELS: Record<string, string> = {
  partner_owner: "Owner",
  partner_manager: "Manager",
  gate_staff: "Gate staff",
};
