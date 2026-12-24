// Next.js 16 "proxy" (formerly middleware.ts). Runs on the Node.js runtime.
// Session check only; the admin role is enforced by the API on every call
// and checked again in the dashboard layout.
import { createAuthProxy } from "@bookmyseat/web-core/proxy";
import { authConfig } from "@/lib/auth-config";

export const proxy = createAuthProxy(authConfig);

export const config = {
  matcher: ["/dashboard/:path*", "/login"],
};
