import Link from "next/link";

const tabs = [
  { href: "/dashboard/travel", label: "Orders" },
  { href: "/dashboard/travel/wallet", label: "Supplier wallet" },
  { href: "/dashboard/travel/fees", label: "Fees" },
  { href: "/dashboard/travel/reconciliation", label: "Reconciliation" },
];

export default function TravelLayout({ children }: { children: React.ReactNode }) {
  return (
    <div className="space-y-5">
      <nav className="flex flex-wrap gap-1 border-b border-line pb-2 text-sm" aria-label="Travel">
        {tabs.map((t) => (
          <Link key={t.href} href={t.href} className="rounded-btn px-3 py-1.5 text-muted hover:bg-bg hover:text-ink">
            {t.label}
          </Link>
        ))}
      </nav>
      {children}
    </div>
  );
}
