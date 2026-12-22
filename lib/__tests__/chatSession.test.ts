import { describe, it, expect, beforeEach } from "vitest";
import { forgetChatSessions, getPersistedSessionId, persistSessionId } from "../chatSession";

beforeEach(() => {
  sessionStorage.clear();
});

describe("chat session ids (web)", () => {
  it("keeps one per trip, and one for the companion", async () => {
    await persistSessionId("trip-1", "s-1");
    await persistSessionId(undefined, "s-c");
    expect(await getPersistedSessionId("trip-1")).toBe("s-1");
    expect(await getPersistedSessionId(undefined)).toBe("s-c");
    expect(await getPersistedSessionId("trip-2")).toBe("");
  });

  it("forgets them all and nothing else", async () => {
    await persistSessionId("trip-1", "s-1");
    await persistSessionId(undefined, "s-c");
    sessionStorage.setItem("toqui_post_login_redirect", "/shared/x");

    await forgetChatSessions();

    expect(Object.keys(sessionStorage)).toEqual(["toqui_post_login_redirect"]);
  });
});
