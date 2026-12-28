import { serverApi } from "@bookmyseat/web-core/server";
import { FeeForm } from "@/components/TravelAdmin";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Travel fees" };

export default async function FeesPage() {
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/admin/travel/fees");
  if (!data) return <p className="text-sm text-danger">Couldn&apos;t load the fees.</p>;
  return (
    <div className="space-y-4">
      <h1 className="text-xl font-semibold">Convenience fees</h1>
      <p className="max-w-2xl text-sm text-muted">
        A separate, visible fee: never a markup on the operator&apos;s fare. {data.fee_gst_rate_bps / 100}% GST is added on top. Customers see it on the
        review screen and the ticket, with this note: &ldquo;{data.note}&rdquo;
      </p>
      <div className="grid gap-4 lg:grid-cols-2">
        {data.fees.map((f) => (
          <FeeForm key={f.vertical} fee={f} gstBps={data.fee_gst_rate_bps} />
        ))}
      </div>
    </div>
  );
}
