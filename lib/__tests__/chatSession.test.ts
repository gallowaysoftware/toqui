import { describe, it, expect, beforeEach } from "vitest";
import { getPersistedSessionId, persistSessionId } from "../chatSession";

beforeEach(() => {
  sessionStorage.clear();
});

describe("chat session ids (web)", () => {
  it("keeps one per trip, and one for the companion", async () => {
    await persistSessionId("u-1", "trip-1", "s-1");
    await persistSessionId("u-1", undefined, "s-c");
    expect(await getPersistedSessionId("u-1", "trip-1")).toBe("s-1");
    expect(await getPersistedSessionId("u-1", undefined)).toBe("s-c");
    expect(await getPersistedSessionId("u-1", "trip-2")).toBe("");
  });

  it("gives nobody another person's, and the first person theirs again", async () => {
    await persistSessionId("u-1", "trip-1", "s-1");
    expect(await getPersistedSessionId("u-2", "trip-1")).toBe("");
    await persistSessionId("u-2", "trip-1", "s-2");
    expect(await getPersistedSessionId("u-1", "trip-1")).toBe("s-1");
  });

  it("keeps none while nobody is signed in", async () => {
    await persistSessionId(undefined, "trip-1", "s-1");
    expect(sessionStorage.length).toBe(0);
    expect(await getPersistedSessionId(undefined, "trip-1")).toBe("");
  });
});
