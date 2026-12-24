import "server-only";
import type { Session } from "@bookmyseat/types";
import type { NextRequest, NextResponse } from "next/server";
import { apiUrl, bffSecret, cookieNames, type AppAuthConfig } from "../config";

/** The end user's IP as seen by Vercel / the local dev server. */
export function clientIp(req: Request): string | undefined {
  const xff = req.headers.get("x-forwarded-for");
  const first = xff?.split(",")[0]?.trim();
  return first || req.headers.get("x-real-ip") || undefined;
}

/** Headers every server-to-API call carries. */
export function upstreamHeaders(req: Request | undefined, extra?: HeadersInit): Headers {
  const h = new Headers(extra);
  const secret = bffSecret();
  const ip = req ? clientIp(req) : undefined;
  if (secret && ip) {
    h.set("X-BFF-Secret", secret);
    h.set("X-Client-IP", ip);
  }
  const rid = req?.headers.get("x-request-id");
  if (rid) h.set("X-Request-Id", rid);
  return h;
}

export async function callRefresh(req: Request | undefined, refreshToken: string): Promise<Session | null> {
  const res = await fetch(`${apiUrl()}/api/v1/auth/refresh`, {
    method: "POST",
    headers: upstreamHeaders(req, { "Content-Type": "application/json" }),
    body: JSON.stringify({ refresh_token: refreshToken }),
    cache: "no-store",
  });
  if (!res.ok) return null;
  const body = (await res.json()) as { session: Session };
  return body.session;
}

const secure = () => process.env.NODE_ENV === "production";

/** Writes both session cookies (httpOnly: JavaScript can never read the tokens). */
export function setSessionCookies(res: NextResponse, cfg: AppAuthConfig, s: Session) {
  const names = cookieNames(cfg);
  const accessMaxAge = Math.max(0, Math.floor((Date.parse(s.access_expires_at) - Date.now()) / 1000) - 60);
  const refreshMaxAge = Math.max(0, Math.floor((Date.parse(s.refresh_expires_at) - Date.now()) / 1000));
  res.cookies.set(names.access, s.access_token, {
    httpOnly: true, secure: secure(), sameSite: "lax", path: "/", maxAge: accessMaxAge,
  });
  res.cookies.set(names.refresh, s.refresh_token, {
    httpOnly: true, secure: secure(), sameSite: "lax", path: "/", maxAge: refreshMaxAge,
  });
}

export function clearSessionCookies(res: NextResponse, cfg: AppAuthConfig) {
  const names = cookieNames(cfg);
  res.cookies.set(names.access, "", { httpOnly: true, path: "/", maxAge: 0 });
  res.cookies.set(names.refresh, "", { httpOnly: true, path: "/", maxAge: 0 });
}

export function readTokens(req: NextRequest, cfg: AppAuthConfig) {
  const names = cookieNames(cfg);
  return {
    access: req.cookies.get(names.access)?.value,
    refresh: req.cookies.get(names.refresh)?.value,
  };
}
