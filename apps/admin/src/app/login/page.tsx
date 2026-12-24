import { Suspense } from "react";
import { brand } from "@bookmyseat/brand";
import { LoginForm } from "@bookmyseat/web-core/client";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Sign in" };

export default function LoginPage() {
  return (
    <main className="flex min-h-dvh items-center justify-center px-4">
      <Suspense>
        <LoginForm
          title={brand.adminPanelName}
          subtitle="Internal team access only."
          afterLoginPath={authConfig.afterLoginPath}
        />
      </Suspense>
    </main>
  );
}
