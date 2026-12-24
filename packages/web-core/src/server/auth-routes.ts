import "server-only";
import { NextResponse, type NextRequest } from "next/server";
import type { Session, User } from "@bookmyseat/types";
import { apiUrl, type AppAuthConfig } from "../config";
import { clearSessionCookies, readTokens, setSessionCookies, upstreamHeaders } from "./upstream";

type Ctx = { params: Promise<{ action: string[] }> };

/**
 * Route handler for app/api/auth/[...action]/route.ts
 *
 *   POST /api/auth/otp/send    → API, passthrough
 *   POST /api/auth/otp/verify  → API; tokens go into httpOnly cookies, browser gets only the user
 *   POST /api/auth/logout      → API revoke + clear cookies
 */
export function createAuthRoutes(cfg: AppAuthConfig) {
  async function POST(req: NextRequest, ctx: Ctx) {
    const action = (await ctx.params).action.join("/");
    switch (action) {
      case "otp/send":
        return forward(req, "/api/v1/auth/otp/send");
      case "otp/verify": {
        const upstream = await post(req, "/api/v1/auth/otp/verify", await req.text());
        const body = await upstream.json().catch(() => ({}));
        if (!upstream.ok) return NextResponse.json(body, { status: upstream.status });
        const { session, user, is_new_user } = body as { session: Session; user: User; is_new_user: boolean };
        const res = NextResponse.json({ user, is_new_user });
        setSessionCookies(res, cfg, session);
        return res;
      }
      case "logout": {
        const { refresh } = readTokens(req, cfg);
        if (refresh) {
          await post(req, "/api/v1/auth/logout", JSON.stringify({ refresh_token: refresh })).catch(() => undefined);
        }
        const res = new NextResponse(null, { status: 204 });
        clearSessionCookies(res, cfg);
        return res;
      }
      default:
        return NextResponse.json({ error: { code: "not_found", message: "Not found" } }, { status: 404 });
    }
  }
  return { POST };
}

function post(req: NextRequest, path: string, body: string) {
  return fetch(`${apiUrl()}${path}`, {
    method: "POST",
    headers: upstreamHeaders(req, { "Content-Type": "application/json" }),
    body,
    cache: "no-store",
  });
}

async function forward(req: NextRequest, path: string) {
  const upstream = await post(req, path, await req.text());
  const headers = new Headers({ "Content-Type": upstream.headers.get("Content-Type") ?? "application/json" });
  const ra = upstream.headers.get("Retry-After");
  if (ra) headers.set("Retry-After", ra);
  return new NextResponse(await upstream.arrayBuffer(), { status: upstream.status, headers });
}
