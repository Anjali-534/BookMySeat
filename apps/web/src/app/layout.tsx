import type { Metadata } from "next";
import Link from "next/link";
import { cookies } from "next/headers";
import { brand } from "@bookmyseat/brand";
import "./globals.css";

export const metadata: Metadata = {
  metadataBase: new URL(process.env.NEXT_PUBLIC_SITE_URL ?? "http://localhost:3000"),
  title: { default: `${brand.name}: movies, events & more`, template: `%s | ${brand.name}` },
  description: brand.tagline,
};

export default async function RootLayout({ children }: { children: React.ReactNode }) {
  const store = await cookies();
  const loggedIn = store.has("web_rt");
  return (
    <html lang="en-IN">
      <body className="min-h-dvh font-sans">
        <header className="sticky top-0 z-10 border-b border-line bg-surface/90 backdrop-blur">
          <div className="mx-auto flex h-14 max-w-6xl items-center justify-between px-4">
            <Link href="/" className="text-lg font-bold tracking-tight text-ink">
              {brand.name}
            </Link>
            <Link
              href={loggedIn ? "/account" : "/login"}
              className="rounded-btn bg-primary px-3 py-1.5 text-sm font-medium text-primary-fg hover:bg-primary-hover"
            >
              {loggedIn ? "My account" : "Sign in"}
            </Link>
          </div>
        </header>
        <main className="mx-auto max-w-6xl px-4 py-8">{children}</main>
      </body>
    </html>
  );
}
