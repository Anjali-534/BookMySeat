import { NextResponse, type NextRequest } from "next/server";
import { cookieNames, safeNext, type AppAuthConfig } from "./config";
import { callRefresh, clearSessionCookies, readTokens, setSessionCookies } from "./server/upstream";

/**
 * Builds the Next.js 16 `proxy` function (the file convention that replaced
 * middleware.ts; runs on the Node.js runtime).
 *
 * For protected paths:
 *   access cookie present          → continue
 *   only refresh cookie present    → rotate tokens, set new cookies on the response
 *                                    AND on the forwarded request so Server Components
 *                                    in this same request see the fresh access token
 *   no session                     → redirect to login?next=<path>
 * A logged-in user visiting the login page is sent to afterLoginPath.
 */
export function createAuthProxy(cfg: AppAuthConfig) {
  return async function proxy(req: NextRequest) {
    const { pathname, search } = req.nextUrl;
    const { access, refresh } = readTokens(req, cfg);

    if (pathname === cfg.loginPath) {
      if (access || refresh) {
        const next = safeNext(req.nextUrl.searchParams.get("next"), cfg.afterLoginPath);
        return NextResponse.redirect(new URL(next, req.url));
      }
      return NextResponse.next();
    }

    const isProtected = cfg.protectedPrefixes.some((p) => pathname === p || pathname.startsWith(p.endsWith("/") ? p : p + "/"));
    if (!isProtected || access) return NextResponse.next();

    if (refresh) {
      const s = await callRefresh(req, refresh);
      if (s) {
        const names = cookieNames(cfg);
        const reqHeaders = new Headers(req.headers);
        req.cookies.set(names.access, s.access_token);
        req.cookies.set(names.refresh, s.refresh_token);
        reqHeaders.set("cookie", req.cookies.toString());
        const res = NextResponse.next({ request: { headers: reqHeaders } });
        setSessionCookies(res, cfg, s);
        return res;
      }
    }
    const login = new URL(cfg.loginPath, req.url);
    login.searchParams.set("next", pathname + search);
    const res = NextResponse.redirect(login);
    if (refresh) clearSessionCookies(res, cfg);
    return res;
  };
}
