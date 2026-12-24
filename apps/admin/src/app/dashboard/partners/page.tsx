import Link from "next/link";
import { serverApi } from "@bookmyseat/web-core/server";
import { PartnerStatusSelect, PayoutAccountForm, TermsForm } from "@/components/AdminForms";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Partners" };

export default async function PartnersPage() {
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/admin/partners", { params: { query: { limit: 200 } } });
  const partners = data?.partners ?? [];
  return (
    <div className="space-y-4">
      <h1 className="text-xl font-semibold">Partners</h1>
      <p className="max-w-3xl text-sm text-muted">
        The linked account is only used when the API runs with RAZORPAY_ROUTE_ENABLED=true: each booking&apos;s partner share is
        transferred on hold at payment and released after the show. Without it, settlements are recorded for manual bank transfer. Commission (default 5% for new partners) is on the ticket value before GST; the convenience fee is per ticket, before 18% GST. Changes apply to new bookings only.
      </p>
      <ul className="divide-y divide-line rounded-card border border-line bg-surface shadow-card">
        {partners.map((p) => (
          <li key={p.id} className="flex flex-wrap items-center justify-between gap-3 px-5 py-4 text-sm">
            <span>
              <Link href={`/dashboard/partners/${p.id}`} className="font-medium text-primary">{p.display_name}</Link>
              <span className="block text-xs text-muted">
                {p.legal_name} · KYC {p.kyc_status ?? "draft"}
                {p.payout_status === "on_hold" && <span className="text-warning"> · payouts on hold</span>}
              </span>
            </span>
            <div className="flex flex-wrap items-center gap-3">
              <TermsForm partnerId={p.id} commissionBps={p.commission_bps} feePaise={p.convenience_fee_paise} />
              <PayoutAccountForm partnerId={p.id} />
              <PartnerStatusSelect partnerId={p.id} status={p.status} />
            </div>
          </li>
        ))}
      </ul>
    </div>
  );
}
