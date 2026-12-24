import { notFound } from "next/navigation";
import { serverApi } from "@bookmyseat/web-core/server";
import { KycPanel } from "@/components/KycForms";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string }> };

export const metadata = { title: "KYC & bank details" };

// Owner only (the API returns 403 to managers and gate staff).
export default async function KycPage({ params }: Props) {
  const { partnerId } = await params;
  const api = await serverApi(authConfig);
  const { data, response } = await api.GET("/api/v1/partner/{partnerId}/kyc", { params: { path: { partnerId } } });
  if (response.status === 403) {
    return <p className="text-sm text-muted">Only the business owner can view and change KYC and bank details.</p>;
  }
  if (!data) notFound();
  return <KycPanel partnerId={partnerId} initial={data} />;
}
