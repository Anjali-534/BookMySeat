"use client";

import { useRouter } from "next/navigation";
import { useState } from "react";

export function LogoutButton({ loginPath, className }: { loginPath: string; className?: string }) {
  const router = useRouter();
  const [busy, setBusy] = useState(false);
  return (
    <button
      type="button"
      disabled={busy}
      className={className ?? "rounded-btn border border-line px-3 py-1.5 text-sm text-ink hover:bg-bg disabled:opacity-60"}
      onClick={async () => {
        setBusy(true);
        await fetch("/api/auth/logout", { method: "POST" }).catch(() => undefined);
        router.replace(loginPath);
        router.refresh();
      }}
    >
      {busy ? "Logging out…" : "Log out"}
    </button>
  );
}
