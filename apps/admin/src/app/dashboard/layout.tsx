import Link from "next/link";
import { brand } from "@bookmyseat/brand";
import { requireUser } from "@bookmyseat/web-core/server";
import { LogoutButton } from "@bookmyseat/web-core/client";
import { AlertsNavLink } from "@/components/Alerts";
import { authConfig } from "@/lib/auth-config";

// Protected admin layout: non-admins see a refusal instead of the panel.
// (The API also rejects every /admin call for non-admins.)
export default async function AdminLayout({ children }: { children: React.ReactNode }) {
  const user = await requireUser(authConfig);
  if (user.role !== "admin") {
    return (
      <main className="flex min-h-dvh items-center justify-center px-4">
        <div className="max-w-sm rounded-card border border-line bg-surface p-6 text-center shadow-card">
          <h1 className="text-lg font-semibold">Not authorised</h1>
          <p className="mt-2 text-sm text-muted">{user.phone} doesn&apos;t have admin access.</p>
          <div className="mt-4 flex justify-center">
            <LogoutButton loginPath={authConfig.loginPath} />
          </div>
        </div>
      </main>
    );
  }
  const nav = [
    { href: "/dashboard", label: "Review queue" },
    { href: "/dashboard/partners", label: "Partners & KYC" },
    { href: "/dashboard/movies", label: "Movies" },
    { href: "/dashboard/events", label: "Events" },
    { href: "/dashboard/restaurants", label: "Restaurants" },
    { href: "/dashboard/catalog", label: "Categories & GST" },
    { href: "/dashboard/banners", label: "Banners" },
    { href: "/dashboard/bookings", label: "Bookings" },
    { href: "/dashboard/settlements", label: "Settlements" },
    { href: "/dashboard/travel", label: "Travel" },
  ];
  return (
    <div className="flex min-h-dvh flex-col sm:flex-row">
      <aside className="border-b border-line bg-primary text-primary-fg sm:w-56 sm:border-b-0 sm:border-r">
        <div className="flex items-center justify-between px-4 py-4 sm:block">
          <Link href="/dashboard" className="font-semibold">{brand.adminPanelName}</Link>
        </div>
        <nav className="flex gap-1 overflow-x-auto px-2 pb-3 text-sm sm:flex-col sm:pb-0">
          <AlertsNavLink />
          {nav.map((n) => (
            <Link key={n.href} href={n.href} className="whitespace-nowrap rounded-btn px-3 py-2 text-primary-fg/80 hover:bg-white/10 hover:text-primary-fg">
              {n.label}
            </Link>
          ))}
        </nav>
      </aside>
      <div className="flex-1">
        <header className="flex h-14 items-center justify-end gap-3 border-b border-line bg-surface px-4">
          <span className="text-sm text-muted">{user.phone}</span>
          <LogoutButton loginPath={authConfig.loginPath} />
        </header>
        <main className="p-4 sm:p-8">{children}</main>
      </div>
    </div>
  );
}
