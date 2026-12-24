import { createApiClient, type Session } from "@bookmyseat/types";
import { storage } from "./storage";

export const API_URL = (process.env.EXPO_PUBLIC_API_URL ?? "").replace(/\/+$/, "");

let onSessionExpired: (() => void) | null = null;
/** The session provider registers this so a dead refresh token logs the user out. */
export function setSessionExpiredHandler(fn: (() => void) | null) {
  onSessionExpired = fn;
}

// Single-flight refresh: concurrent 401s share one refresh call, because the
// API rotates refresh tokens and treats reuse as theft.
let refreshing: Promise<string | null> | null = null;

async function refreshAccess(): Promise<string | null> {
  refreshing ??= (async () => {
    try {
      const { refresh } = await storage.getTokens();
      if (!refresh) return null;
      const res = await fetch(`${API_URL}/api/v1/auth/refresh`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ refresh_token: refresh }),
      });
      if (!res.ok) {
        if (res.status === 401 || res.status === 403) {
          await storage.clearSession();
          onSessionExpired?.();
        }
        return null;
      }
      const { session } = (await res.json()) as { session: Session };
      await storage.setSession(session);
      return session.access_token;
    } catch {
      return null; // offline etc.: keep the session, the caller sees the 401
    } finally {
      refreshing = null;
    }
  })();
  return refreshing;
}

/** fetch with Bearer token + one transparent refresh-and-retry on 401. */
async function authFetch(input: Request): Promise<Response> {
  const retry = input.clone();
  const { access } = await storage.getTokens();
  if (access) input.headers.set("Authorization", `Bearer ${access}`);
  const res = await fetch(input);
  if (res.status !== 401 || !access) return res;
  const fresh = await refreshAccess();
  if (!fresh) return res;
  retry.headers.set("Authorization", `Bearer ${fresh}`);
  return fetch(retry);
}

export const api = createApiClient({ baseUrl: API_URL, fetch: authFetch });

/** New Idempotency-Key for one user action (reuse it when retrying that action). */
export function newIdempotencyKey(): string {
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}-${Math.random().toString(36).slice(2, 12)}`;
}
