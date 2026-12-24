"use client";
import { createApiClient } from "@bookmyseat/types";

/**
 * Browser API client. All calls go through this app's same-origin BFF
 * (/api/bff/...), which attaches the httpOnly session cookie, so no tokens
 * are ever exposed to JavaScript.
 */
export const browserApi = createApiClient({ baseUrl: "/api/bff" });

/** A fresh Idempotency-Key per user action. Reuse the same key when retrying that action. */
export function newIdempotencyKey(): string {
  return crypto.randomUUID();
}
