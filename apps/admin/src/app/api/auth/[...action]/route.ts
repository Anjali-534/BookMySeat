import { createAuthRoutes } from "@bookmyseat/web-core/server";
import { authConfig } from "@/lib/auth-config";

export const { POST } = createAuthRoutes(authConfig);
