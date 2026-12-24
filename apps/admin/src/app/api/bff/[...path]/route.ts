import { createBffRoute } from "@bookmyseat/web-core/server";
import { authConfig } from "@/lib/auth-config";

export const { GET, POST, PUT, PATCH, DELETE } = createBffRoute(authConfig);
