// Single source of truth for brand strings across all apps.
// The Go API embeds a copy of brand.json (services/api/internal/brand) and a
// Go test fails if the two drift apart. Edit brand.json, then run scripts/gen.ps1.
import brandJson from "./brand.json";

export type Brand = typeof brandJson;
export const brand: Brand = brandJson;
export default brand;
