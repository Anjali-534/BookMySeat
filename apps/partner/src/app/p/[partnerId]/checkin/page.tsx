import { serverApi } from "@bookmyseat/web-core/server";
import { CheckinForm } from "@/components/CheckinForm";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string }> };

export const metadata = { title: "Gate check-in" };

export default async function CheckinPage({ params }: Props) {
  const { partnerId } = await params;
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/partner/{partnerId}/venues", { params: { path: { partnerId } } });
  const venues = (data?.venues ?? []).map((v) => ({ id: v.id, name: v.name }));
  return <CheckinForm partnerId={partnerId} venues={venues} />;
}
