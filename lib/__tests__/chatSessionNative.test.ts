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
  },
}));

import { getPersistedSessionId, persistSessionId } from "../chatSession";

describe("chat session ids on a phone", () => {
  it("are kept per person there too", async () => {
    await persistSessionId("u-1", "trip-1", "s-1");
    await persistSessionId(undefined, "trip-1", "s-0");

    expect(await getPersistedSessionId("u-1", "trip-1")).toBe("s-1");
    expect(await getPersistedSessionId("u-2", "trip-1")).toBe("");
    expect(phone.size).toBe(1);
  });
});
