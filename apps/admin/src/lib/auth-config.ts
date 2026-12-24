import type { AppAuthConfig } from "@bookmyseat/web-core/server";

export const authConfig: AppAuthConfig = {
  cookiePrefix: "admin",
  loginPath: "/login",
  afterLoginPath: "/dashboard",
  protectedPrefixes: ["/dashboard"],
};
