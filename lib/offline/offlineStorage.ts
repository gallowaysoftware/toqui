/**
 * Cross-platform offline storage abstraction.
 *
 * Uses AsyncStorage on native (backed by SQLite / SharedPreferences) and
 * localStorage on web. All values are JSON-serialized before storage.
 *
 * Keys are prefixed with `toqui_offline_` to avoid collisions.
 */
import { Platform } from "react-native";
import AsyncStorage from "@react-native-async-storage/async-storage";

const KEY_PREFIX = "toqui_offline_";

// Counts clear() calls: a sync that began before a sign-out must not write after it.
let epoch = 0;

function prefixedKey(key: string): string {
  return `${KEY_PREFIX}${key}`;
}

export const offlineStorage = {
  async get<T>(key: string): Promise<T | null> {
    const fullKey = prefixedKey(key);
    if (Platform.OS === "web") {
      const raw = localStorage.getItem(fullKey);
      if (raw === null) return null;
      try {
        return JSON.parse(raw) as T;
      } catch {
        return null;
      }
    }
    const raw = await AsyncStorage.getItem(fullKey);
    if (raw === null) return null;
    try {
      return JSON.parse(raw) as T;
    } catch {
      return null;
    }
  },

  async set<T>(key: string, value: T): Promise<void> {
    const fullKey = prefixedKey(key);
    const serialized = JSON.stringify(value);
    if (Platform.OS === "web") {
      localStorage.setItem(fullKey, serialized);
      return;
    }
    await AsyncStorage.setItem(fullKey, serialized);
  },

  async remove(key: string): Promise<void> {
    const fullKey = prefixedKey(key);
    if (Platform.OS === "web") {
      localStorage.removeItem(fullKey);
      return;
    }
    await AsyncStorage.removeItem(fullKey);
  },

  /** Removes every saved copy on the device, whoever saved it. */
  async clear(): Promise<void> {
    epoch += 1;
    if (Platform.OS === "web") {
      Array.from({ length: localStorage.length }, (_, i) => localStorage.key(i))
        .filter((key): key is string => !!key && key.startsWith(KEY_PREFIX))
        .forEach((key) => localStorage.removeItem(key));
      return;
    }
    const keys = await AsyncStorage.getAllKeys();
    await AsyncStorage.multiRemove(
      keys.filter((key) => key.startsWith(KEY_PREFIX)),
    );
  },

  epoch(): number {
    return epoch;
  },
};

export interface OfflineSyncMeta {
  lastSyncedAt: string; // ISO timestamp
  lastModified: string; // When this copy was fetched, by the device's clock
}

/** Storage keys for a given trip */
export function bundleKey(tripId: string): string {
  return `bundle_${tripId}`;
}

export function syncMetaKey(tripId: string): string {
  return `sync_meta_${tripId}`;
}
