import { useState, useEffect, useMemo } from "react";
import { useAuth } from "@/lib/auth";
import { useNetworkStatus } from "@/lib/hooks/useNetworkStatus";
import {
  offlineStorage,
  bundleKey,
  syncMetaKey,
  type OfflineSyncMeta,
} from "./offlineStorage";
import { readSavedTrip, type SavedTrip } from "./savedTrip";

export interface OfflineTripData {
  /** The trip's saved copy, when the person signed in is the one who saved it */
  saved: SavedTrip | null;
  /** Whether the device is currently offline */
  isOffline: boolean;
  /** Whether the saved copy is still being read from the device */
  isLoadingCache: boolean;
  /** ISO timestamp of when data was last synced */
  lastSyncedAt: string | null;
}

export function useOfflineTrip(tripId: string | undefined): OfflineTripData {
  const { isConnected } = useNetworkStatus();
  const { user } = useAuth();
  const [stored, setStored] = useState<unknown>(null);
  const [isLoadingCache, setIsLoadingCache] = useState(true);
  const [lastSyncedAt, setLastSyncedAt] = useState<string | null>(null);

  useEffect(() => {
    if (!tripId) {
      setStored(null);
      setIsLoadingCache(false);
      return;
    }

    let cancelled = false;
    setIsLoadingCache(true);

    void (async () => {
      const [cached, meta] = await Promise.all([
        offlineStorage.get<unknown>(bundleKey(tripId)),
        offlineStorage.get<OfflineSyncMeta>(syncMetaKey(tripId)),
      ]);
      if (!cancelled) {
        setStored(cached);
        setLastSyncedAt(meta?.lastSyncedAt ?? null);
        setIsLoadingCache(false);
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [tripId]);

  const saved = useMemo(
    () => readSavedTrip(stored, user?.id),
    [stored, user?.id],
  );

  return { saved, isOffline: !isConnected, isLoadingCache, lastSyncedAt };
}
