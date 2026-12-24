import type { Metadata } from "next";
import { brand } from "@bookmyseat/brand";
import "./globals.css";

export const metadata: Metadata = {
  title: { default: brand.adminPanelName, template: `%s | ${brand.adminPanelName}` },
  robots: { index: false, follow: false },
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en-IN">
      <body className="min-h-dvh font-sans">{children}</body>
    </html>
  );
}
