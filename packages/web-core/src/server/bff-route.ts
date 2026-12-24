import "server-only";
import { NextResponse, type NextRequest } from "next/server";
import type { Session } from "@bookmyseat/types";
import { apiUrl, type AppAuthConfig } from "../config";
import { callRefresh, clearSessionCookies, readTokens, setSessionCookies, upstreamHeaders } from "./upstream";

type Ctx = { params: Promise<{ path: string[] }> };

const FORWARD_REQ_HEADERS = ["content-type", "idempotency-key", "accept"];
const FORWARD_RES_HEADERS = ["content-type", "retry-after", "idempotent-replayed", "x-request-id", "content-disposition"];

/**
 * Same-origin proxy for browser → API calls: app/api/bff/[...path]/route.ts
 *
 * The browser calls /api/bff/api/v1/...; this handler attaches the access
 * token from the httpOnly cookie, refreshes it once if needed, and relays the
 * response. Only /api/v1/* is reachable through it.
 */
export function createBffRoute(cfg: AppAuthConfig) {
  async function handler(req: NextRequest, ctx: Ctx) {
    const segments = (await ctx.params).path;
    if (segments[0] !== "api" || segments[1] !== "v1" || segments.some((s) => s === ".." || s === ".")) {
      return NextResponse.json({ error: { code: "not_found", message: "Not found" } }, { status: 404 });
    }
    const target = `${apiUrl()}/${segments.map(encodeURIComponent).join("/")}${req.nextUrl.search}`;
    const body = req.method === "GET" || req.method === "HEAD" ? undefined : await req.arrayBuffer();

    let { access, refresh } = readTokens(req, cfg);
    let refreshed: Session | null = null;
    if (!access && refresh) {
      refreshed = await callRefresh(req, refresh);
      access = refreshed?.access_token;
    }

    const send = (token?: string) => {
      const h = upstreamHeaders(req);
      for (const name of FORWARD_REQ_HEADERS) {
        const v = req.headers.get(name);
        if (v) h.set(name, v);
      }
      if (token) h.set("Authorization", `Bearer ${token}`);
      // req.signal: when the browser goes away, the upstream request (e.g. an SSE stream) is cancelled too.
      return fetch(target, { method: req.method, headers: h, body, cache: "no-store", redirect: "manual", signal: req.signal });
    };

    let upstream = await send(access);
    // Access token expired between cookie check and API call → refresh once and retry.
    if (upstream.status === 401 && refresh && !refreshed) {
      refreshed = await callRefresh(req, refresh);
      if (refreshed) upstream = await send(refreshed.access_token);
    }

    const headers = new Headers();
    for (const name of FORWARD_RES_HEADERS) {
      const v = upstream.headers.get(name);
      if (v) headers.set(name, v);
    }
    // Server-Sent Events (live seat map): stream through without buffering.
    if (upstream.ok && upstream.headers.get("content-type")?.startsWith("text/event-stream") && upstream.body) {
      headers.set("cache-control", "no-cache, no-transform");
      headers.set("x-accel-buffering", "no");
      const res = new NextResponse(upstream.body, { status: 200, headers });
      if (refreshed) setSessionCookies(res, cfg, refreshed);
      return res;
    }
    const res = new NextResponse(upstream.status === 204 ? null : await upstream.arrayBuffer(), {
      status: upstream.status,
      headers,
    });
    if (refreshed) setSessionCookies(res, cfg, refreshed);
    else if (upstream.status === 401 && refresh) clearSessionCookies(res, cfg);
    return res;
  }
  return { GET: handler, POST: handler, PUT: handler, PATCH: handler, DELETE: handler };
}
