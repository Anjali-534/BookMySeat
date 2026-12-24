import type { AppAuthConfig } from "@bookmyseat/web-core/server";

export const authConfig: AppAuthConfig = {
  cookiePrefix: "web",
  loginPath: "/login",
  afterLoginPath: "/account",
  protectedPrefixes: ["/account", "/bookings"],
};
