import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { needsSignIn, rememberPage, takePage } from "../sessionReturn";

const KEY = "toqui_session_return";

beforeEach(() => {
  takePage("");
  sessionStorage.clear();
});
afterEach(() => vi.restoreAllMocks());

describe("the page a session ended on", () => {
  it.each([
    "/trips/7a1f-22",
    "/trips/7a1f-22/chat",
    "/trips/new?destination=S%C3%A3o+Paulo",
    "/companion",
    "/settings",
  ])("goes back to %s, once", (href) => {
    expect(needsSignIn(href)).toBe(true);
    rememberPage(href, "u-1");
    expect(takePage("u-1")).toBe(href);
    expect(takePage("u-1")).toBeNull();
  });

  it("is nobody else's", () => {
    rememberPage("/trips/1", "u-1");
    expect(takePage("u-2")).toBeNull();
    expect(takePage("u-1")).toBeNull();
  });

  it("is anyone's when nobody was signed in", () => {
    rememberPage("/trips/1", null);
    expect(takePage("u-2")).toBe("/trips/1");
    expect(takePage("u-2")).toBeNull();
  });

  it.each(["/", "/shared/abc", "/trips/invite?token=abc", "/trips/invite", "/privacy", "/terms", "/auth/callback?code=x", "/auth/email-login", "/tripsy"])(
    "never leads to %s, which needs no sign-in",
    (href) => {
      expect(needsSignIn(href)).toBe(false);
      rememberPage(href, "u-1");
      expect(takePage("u-1")).toBeNull();
    },
  );

  it.each([
    "https://evil.example/trips/1",
    "//evil.example/trips/1",
    "/\\evil.example",
    "/trips//evil.example",
    "/trips/../..//evil.example",
    "/trips/1\\@evil.example",
    "/\t/evil.example",
    "javascript:alert(1)",
    "trips/1",
  ])("is not followed when storage holds %j", (href) => {
    sessionStorage.setItem(KEY, JSON.stringify({ href, userId: "u-1" }));
    expect(takePage("u-1")).toBeNull();
  });

  it.each(["not json", "null", "{}", '{"href":["/trips/1"],"userId":"u-1"}'])("survives %s in storage", (stored) => {
    sessionStorage.setItem(KEY, stored);
    expect(takePage("u-1")).toBeNull();
  });

  it("is still known when storage is closed to the page", () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("denied");
    });
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("denied");
    });
    rememberPage("/trips/1", "u-1");
    expect(takePage("u-1")).toBe("/trips/1");
  });
});
