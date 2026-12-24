import { Suspense } from "react";
import type { Metadata } from "next";
import { brand } from "@bookmyseat/brand";
import { LoginForm } from "@bookmyseat/web-core/client";
import { authConfig } from "@/lib/auth-config";

export const metadata: Metadata = { title: "Sign in", robots: { index: false } };

export default function LoginPage() {
  return (
    <div className="flex justify-center py-8">
      <Suspense>
        <LoginForm
          title={`Sign in to ${brand.name}`}
          subtitle="We'll send a one-time password to your mobile."
          afterLoginPath={authConfig.afterLoginPath}
        />
      </Suspense>
    </div>
  );
}
