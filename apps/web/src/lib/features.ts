import type { Features } from "@bookmyseat/types";
import { publicApi } from "@bookmyseat/web-core/server";

/** Travel feature flags; both off when the API can't be reached. */
export async function getFeatures(): Promise<Features> {
  try {
    const { data } = await publicApi().GET("/api/v1/features");
    return data ?? { bus: false, flights: false };
  } catch {
    return { bus: false, flights: false };
  }
}
