import "server-only";
import { cookies, headers } from "next/headers";
import { redirect } from "next/navigation";
import { createApiClient } from "@bookmyseat/types";
import { apiUrl, bffSecret, cookieNames, type AppAuthConfig } from "../config";

/**
 * Typed API client for Server Components / Server Actions, authenticated with
 * the access-token cookie. proxy.ts refreshes the token before protected
 * pages render, so a 401 here means the session is truly gone.
 */
export async function serverApi(cfg: AppAuthConfig) {
  const store = await cookies();
  const h = await headers();
  const token = store.get(cookieNames(cfg).access)?.value;
  const extra: Record<string, string> = {};
  if (token) extra.Authorization = `Bearer ${token}`;
  const secret = bffSecret();
  const ip = h.get("x-forwarded-for")?.split(",")[0]?.trim();
  if (secret && ip) {
    extra["X-BFF-Secret"] = secret;
    extra["X-Client-IP"] = ip;
  }
  return createApiClient({ baseUrl: apiUrl(), headers: extra, fetch: (r) => fetch(r, { cache: "no-store" }) });
}

/** Public (unauthenticated) client for SSR pages, e.g. the city list. */
export function publicApi() {
  return createApiClient({ baseUrl: apiUrl() });
}

/** Loads the current user or redirects to login. */
export async function requireUser(cfg: AppAuthConfig) {
  const api = await serverApi(cfg);
  const { data, response } = await api.GET("/api/v1/me");
  if (!data) {
    if (response.status === 401) redirect(cfg.loginPath);
    throw new Error(`GET /me failed with ${response.status}`);
  }
  return data.user;
}
