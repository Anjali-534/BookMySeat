import Link from "next/link";
import { requireUser, serverApi } from "@bookmyseat/web-core/server";
import { PanelShell, ROLE_LABELS, StatusBadge } from "@/components/PanelShell";
import { RegisterBusinessForm } from "@/components/RegisterBusinessForm";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Dashboard" };

export default async function Dashboard() {
  const user = await requireUser(authConfig);
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/partner/memberships");
  const memberships = data?.memberships ?? [];

  return (
    <PanelShell phone={user.phone}>
      {memberships.length === 0 ? (
        <RegisterBusinessForm />
      ) : (
        <>
          <h1 className="text-xl font-semibold">Your businesses</h1>
          <ul className="mt-4 grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {memberships.map((m) => (
              <li key={m.id}>
                <Link
                  href={`/p/${m.id}`}
                  className="block rounded-card border border-line bg-surface p-5 shadow-card transition hover:border-primary"
                >
                  <div className="flex items-start justify-between gap-2">
                    <span className="font-medium">{m.display_name}</span>
                    <StatusBadge status={m.status} />
                  </div>
                  <p className="mt-2 text-sm text-muted">{ROLE_LABELS[m.role] ?? m.role}</p>
                </Link>
              </li>
            ))}
          </ul>
        </>
      )}
    </PanelShell>
  );
}
