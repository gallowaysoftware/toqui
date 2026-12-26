/**
 * Hook that periodically fetches the trip bundle from the backend and caches
 * it locally for offline access.
 *
 * The backend endpoint is `GET /api/trips/{tripId}/bundle`. The request names
 * the last fetch as `last_modified`, but the server reads only an
 * `If-Modified-Since` header, so today every sync downloads the whole bundle
 * and the 304 branch below never runs against it.
 */
import { useEffect, useRef, useCallback, useState } from "react";
import { useAuth } from "@/lib/auth";
import { useNetworkStatus } from "@/lib/hooks/useNetworkStatus";
import { authFetch } from "@/lib/authFetch";
import { getConfig } from "@/lib/config";
import {
  offlineStorage,
  bundleKey,
  syncMetaKey,
  type OfflineSyncMeta,
} from "./offlineStorage";

/** How often to attempt a background sync (5 minutes) */
const SYNC_INTERVAL_MS = 5 * 60 * 1000;

export interface OfflineSyncState {
  /** ISO timestamp of the last successful sync, or null if never synced */
  lastSyncedAt: string | null;
  /** Whether a sync is currently in progress */
  isSyncing: boolean;
  /** The last error encountered during sync, if any */
  syncError: string | null;
  /** Manually trigger a sync */
  syncNow: () => Promise<void>;
}

export function useOfflineSync(tripId: string | undefined): OfflineSyncState {
  const { accessToken, user } = useAuth();
  const userId = user?.id;
  const { isConnected } = useNetworkStatus();
  const [lastSyncedAt, setLastSyncedAt] = useState<string | null>(null);
  const [isSyncing, setIsSyncing] = useState(false);
  const [syncError, setSyncError] = useState<string | null>(null);
  const mountedRef = useRef(true);
  const intervalRef = useRef<ReturnType<typeof setInterval> | null>(null);

  // Load persisted sync metadata on mount
  useEffect(() => {
    if (!tripId) return;
    void offlineStorage.get<OfflineSyncMeta>(syncMetaKey(tripId)).then((meta) => {
      if (meta?.lastSyncedAt && mountedRef.current) {
        setLastSyncedAt(meta.lastSyncedAt);
      }
    });
  }, [tripId]);

  const performSync = useCallback(async () => {
    if (!tripId || !accessToken) return;

    setIsSyncing(true);
    setSyncError(null);

    try {
      const epoch = offlineStorage.epoch();
      // Read existing sync metadata for conditional fetch
      const existingMeta = await offlineStorage.get<OfflineSyncMeta>(syncMetaKey(tripId));
      // Someone else's copy is replaced whole, never kept as "not modified".
      const stored = await offlineStorage.get<{ savedBy?: unknown }>(bundleKey(tripId));
      const mine = !!userId && stored?.savedBy === userId;
      const lastModified = (mine && existingMeta?.lastModified) || "";

      const url = new URL(`/api/trips/${encodeURIComponent(tripId)}/bundle`, getConfig().apiUrl);
      if (lastModified) {
        url.searchParams.set("last_modified", lastModified);
      }

      // The address is the same for everyone on the trip and the answer is not:
      // a cache that revalidates by address would hand over the last person's bundle.
      const res = await authFetch(url.toString(), accessToken, { cache: "no-store" });

      // A sign-out while the answer was on its way has emptied the device: leave it empty.
      if (offlineStorage.epoch() !== epoch) return;

      if (res.status === 304) {
        // Not modified — update sync timestamp only
        const now = new Date().toISOString();
        const meta: OfflineSyncMeta = {
          lastSyncedAt: now,
          lastModified: existingMeta?.lastModified ?? "",
        };
        await offlineStorage.set(syncMetaKey(tripId), meta);
        if (mountedRef.current) setLastSyncedAt(now);
        return;
      }

      if (res.status === 404) {
        // The trip is gone, or this person is off it: its saved copy goes too.
        // A 404 in other words is from something in between, such as a proxy.
        const said = await res.text();
        if (offlineStorage.epoch() !== epoch) return;
        if (mine && said.trim() === "trip not found") {
          await Promise.all([
            offlineStorage.remove(bundleKey(tripId)),
            offlineStorage.remove(syncMetaKey(tripId)),
          ]);
          if (mountedRef.current) setLastSyncedAt(null);
        }
        return;
      }

      if (!res.ok) {
        throw new Error(`Bundle fetch failed (${res.status})`);
      }

      const bundle: Record<string, unknown> = await res.json();
      if (offlineStorage.epoch() !== epoch) return;

      const now = new Date().toISOString();
      const meta: OfflineSyncMeta = { lastSyncedAt: now, lastModified: now };
      // Both writes start before either is awaited, so a sign-out cannot fall between them.
      await Promise.all([
        offlineStorage.set(bundleKey(tripId), { ...bundle, savedBy: userId }),
        offlineStorage.set(syncMetaKey(tripId), meta),
      ]);
      if (mountedRef.current) setLastSyncedAt(now);
    } catch (err) {
      if (mountedRef.current) {
        setSyncError(err instanceof Error ? err.message : "Sync failed");
      }
    } finally {
      if (mountedRef.current) setIsSyncing(false);
    }
  }, [tripId, accessToken, userId]);

  // Sync on mount and periodically while online
  useEffect(() => {
    mountedRef.current = true;

    if (!tripId || !accessToken || !isConnected) {
      return () => {
        mountedRef.current = false;
      };
    }

    // Initial sync
    void performSync();

    // Periodic background sync
    intervalRef.current = setInterval(() => {
      void performSync();
    }, SYNC_INTERVAL_MS);

    return () => {
      mountedRef.current = false;
      if (intervalRef.current) {
        clearInterval(intervalRef.current);
        intervalRef.current = null;
      }
    };
  }, [tripId, accessToken, isConnected, performSync]);

  const syncNow = useCallback(async () => {
    await performSync();
  }, [performSync]);

  return { lastSyncedAt, isSyncing, syncError, syncNow };
}
