import { useQuery } from "@tanstack/react-query";
import { api } from "./api";
import type { SignedURL } from "./types";

const renewalMargin = 30_000;
export const assetCacheTime = 15 * 60_000;

export function useAssetURL(
  assetId: string | undefined,
  variant: "original" | "cover" = "original",
  enabled = true,
) {
  return useQuery({
    queryKey: variant === "cover" ? ["asset-url", assetId, "cover"] : ["asset-url", assetId],
    queryFn: ({ signal }) => api<SignedURL>(
      `/assets/${assetId}/access${variant === "cover" ? "?variant=cover" : ""}`,
      { signal },
    ),
    enabled: enabled && !!assetId,
    // A new signature is a new browser cache key. Reuse the existing URL until
    // it needs renewal rather than applying the short business-data stale time.
    staleTime: (query) => query.state.data
      ? Math.max(0, Date.parse(query.state.data.expires_at) - query.state.dataUpdatedAt - renewalMargin)
      : 0,
    gcTime: assetCacheTime,
    refetchInterval: (query) => enabled && query.state.data
      ? Math.max(10_000, Date.parse(query.state.data.expires_at) - Date.now() - renewalMargin)
      : false,
  });
}
