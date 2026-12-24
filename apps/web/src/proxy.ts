// Next.js 16 "proxy" (formerly middleware.ts). Runs on the Node.js runtime.
import { createAuthProxy } from "@bookmyseat/web-core/proxy";
import { authConfig } from "@/lib/auth-config";

export const proxy = createAuthProxy(authConfig);

export const config = {
  matcher: ["/account/:path*", "/bookings/:path*", "/login"],
};
