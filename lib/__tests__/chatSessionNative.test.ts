import { describe, it, expect, vi } from "vitest";

vi.mock("react-native", async () => {
  const actual = await vi.importActual<typeof import("react-native")>("react-native");
  return { ...actual, Platform: { OS: "ios" } };
});

const phone = new Map<string, string>();
vi.mock("@react-native-async-storage/async-storage", () => ({
  default: {
    getItem: vi.fn((key: string) => Promise.resolve(phone.get(key) ?? null)),
    setItem: vi.fn((key: string, value: string) => Promise.resolve(void phone.set(key, value))),
    getAllKeys: vi.fn(() => Promise.resolve([...phone.keys()])),
    multiRemove: vi.fn((keys: string[]) => {
      keys.forEach((key) => phone.delete(key));
      return Promise.resolve();
    }),
  },
}));

import { forgetChatSessions, getPersistedSessionId, persistSessionId } from "../chatSession";

describe("chat session ids on a phone", () => {
  it("forgets them all and leaves the app's other keys", async () => {
    await persistSessionId("trip-1", "s-1");
    await persistSessionId(undefined, "s-c");
    phone.set("toqui_server_url", "https://example.test");
    expect(await getPersistedSessionId("trip-1")).toBe("s-1");

    await forgetChatSessions();

    expect([...phone.keys()]).toEqual(["toqui_server_url"]);
  });
});
