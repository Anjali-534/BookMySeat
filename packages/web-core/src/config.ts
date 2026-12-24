// Per-app settings for the shared auth layer. Each Next.js app creates one
// AppAuthConfig in src/lib/auth-config.ts.
export type AppAuthConfig = {
  /**
   * Cookie name prefix. MUST differ per app: browsers don't isolate cookies
   * by port, so on localhost:3000/3001/3002 the apps would otherwise
   * overwrite each other's sessions.
   */
  cookiePrefix: "web" | "partner" | "admin";
  /** Where unauthenticated users are sent. */
  loginPath: string;
  /** Where users land after login when no ?next= is given. */
  afterLoginPath: string;
  /** Path prefixes that require a session (checked in proxy.ts). */
  protectedPrefixes: string[];
};

/** Server-only: the Go API origin, e.g. http://localhost:8090 */
export function apiUrl(): string {
  const u = process.env.API_URL;
  if (!u) throw new Error("API_URL is not set (see .env.example)");
  return u.replace(/\/+$/, "");
}

/** Server-only: shared secret that lets the API trust X-Client-IP. */
export function bffSecret(): string | undefined {
  return process.env.BFF_SHARED_SECRET || undefined;
}

export const cookieNames = (cfg: AppAuthConfig) => ({
  access: `${cfg.cookiePrefix}_at`,
  refresh: `${cfg.cookiePrefix}_rt`,
});

/** Only allow same-site relative redirects (prevents open redirects via ?next=). */
export function safeNext(next: string | null | undefined, fallback: string): string {
  if (!next || !next.startsWith("/") || next.startsWith("//") || next.startsWith("/\\")) return fallback;
  return next;
}
