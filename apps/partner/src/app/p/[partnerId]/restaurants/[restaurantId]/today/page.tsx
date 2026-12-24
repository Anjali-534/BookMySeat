import Link from "next/link";
import { serverApi } from "@bookmyseat/web-core/server";
import { TodayReservations } from "@/components/TodayReservations";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string; restaurantId: string }> };

export const metadata = { title: "Today's reservations" };

export default async function TodayPage({ params }: Props) {
  const { partnerId, restaurantId } = await params;
  const api = await serverApi(authConfig);
  const [{ data: me }, { data }] = await Promise.all([
    api.GET("/api/v1/partner/{partnerId}", { params: { path: { partnerId } } }),
    api.GET("/api/v1/partner/{partnerId}/restaurants", { params: { path: { partnerId } } }),
  ]);
  const r = data?.restaurants.find((x) => x.id === restaurantId);
  return (
    <div className="space-y-4">
      <Link href={`/p/${partnerId}/restaurants`} className="text-sm text-primary">← Restaurants</Link>
      <h2 className="text-xl font-semibold">{r?.name ?? "Reservations"}</h2>
      <p className="text-sm text-muted">
        Mark guests Arrived, Seated or No-show here, or scan their QR at Gate check-in (that marks them Arrived). A guest can be marked no-show
        from 15 minutes after their slot.
      </p>
      <TodayReservations partnerId={partnerId} restaurantId={restaurantId} canManage={me?.my_role !== "gate_staff"} />
    </div>
  );
}
