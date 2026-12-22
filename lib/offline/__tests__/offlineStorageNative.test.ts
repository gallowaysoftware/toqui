import { describe, it, expect, vi } from "vitest";

vi.mock("react-native", async () => {
  const actual = await vi.importActual<typeof import("react-native")>("react-native");
  return { ...actual, Platform: { OS: "ios" } };
});

const phone = new Map<string, string>();
vi.mock("@react-native-async-storage/async-storage", () => ({
  default: {
    getAllKeys: vi.fn(() => Promise.resolve([...phone.keys()])),
    multiRemove: vi.fn((keys: string[]) => {
      keys.forEach((key) => phone.delete(key));
      return Promise.resolve();
    }),
  },
}));

import { offlineStorage } from "../offlineStorage";

describe("offlineStorage.clear on a phone", () => {
  it("removes every saved copy and leaves the app's other keys", async () => {
    phone.set("toqui_offline_bundle_trip-1", "{}");
    phone.set("toqui_offline_sync_meta_trip-1", "{}");
    phone.set("toqui_session_trip-1", "s-1");
    phone.set("toqui_server_url", "https://example.test");

    await offlineStorage.clear();

    expect([...phone.keys()]).toEqual(["toqui_session_trip-1", "toqui_server_url"]);
  });
});
