import type { AppAuthConfig } from "@bookmyseat/web-core/server";

export const authConfig: AppAuthConfig = {
  cookiePrefix: "partner",
  loginPath: "/login",
  afterLoginPath: "/dashboard",
  protectedPrefixes: ["/dashboard", "/p"],
};
