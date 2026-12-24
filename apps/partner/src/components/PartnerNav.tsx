"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import type { PartnerRole } from "@bookmyseat/types";

const ITEMS = [
  { href: "", label: "Overview", staff: false, owner: false },
  { href: "/shows", label: "Shows", staff: false, owner: false },
  { href: "/events", label: "Events", staff: false, owner: false },
  { href: "/restaurants", label: "Restaurants", staff: true, owner: false },
  { href: "/venues", label: "Venues & layouts", staff: false, owner: false },
  { href: "/checkin", label: "Gate check-in", staff: true, owner: false },
  { href: "/settlements", label: "Settlements", staff: false, owner: false },
  { href: "/kyc", label: "KYC & bank", staff: false, owner: true },
];

export function PartnerNav({ partnerId, role }: { partnerId: string; role: PartnerRole }) {
  const path = usePathname();
  const base = `/p/${partnerId}`;
  const items =
    role === "gate_staff" ? ITEMS.filter((i) => i.staff) : ITEMS.filter((i) => !i.owner || role === "partner_owner");
  return (
    <nav className="mt-5 flex gap-1 overflow-x-auto border-b border-line" aria-label="Partner sections">
      {items.map((i) => {
        const href = base + i.href;
        const active =
          i.href === "" ? path === base : path.startsWith(href) || (i.href === "/events" && path.startsWith(`${base}/sessions`));
        return (
          <Link
            key={i.href}
            href={href}
            aria-current={active ? "page" : undefined}
            className={`-mb-px whitespace-nowrap border-b-2 px-3 py-2 text-sm ${
              active ? "border-primary font-medium text-primary" : "border-transparent text-muted hover:text-ink"
            }`}
          >
            {i.label}
          </Link>
        );
      })}
    </nav>
  );
}
