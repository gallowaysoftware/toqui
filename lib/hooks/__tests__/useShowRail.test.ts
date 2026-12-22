import { describe, it, expect, vi, beforeEach } from "vitest";
import { renderHook } from "@testing-library/react";

const state = {
  width: 1440,
  accessToken: "token" as string | null,
  pathname: "/",
};

vi.mock("react-native", async () => {
  const actual =
    await vi.importActual<typeof import("react-native")>("react-native");
  return {
    ...actual,
    useWindowDimensions: () => ({ width: state.width, height: 900 }),
  };
});
vi.mock("expo-router", () => ({ usePathname: () => state.pathname }));
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ accessToken: state.accessToken }),
}));

import { isEdgeToEdge, useShowRail } from "@/lib/hooks/useShowRail";
import { WIDE_BREAKPOINT } from "@/lib/design";

const showRail = () => renderHook(() => useShowRail()).result.current;

beforeEach(() => {
  state.width = 1440;
  state.accessToken = "token";
  state.pathname = "/";
});

describe("useShowRail", () => {
  it("shows the rail to a signed-in user from the wide breakpoint up", () => {
    state.width = WIDE_BREAKPOINT;
    expect(showRail()).toBe(true);
    state.width = WIDE_BREAKPOINT - 1;
    expect(showRail()).toBe(false);
  });

  it("leaves a signed-out visitor on a wide screen with the tab bar", () => {
    state.accessToken = null;
    expect(showRail()).toBe(false);
  });

  it("stays out of the sign-in, onboarding, server-setup and shared pages", () => {
    for (const pathname of [
      "/auth/email-login",
      "/onboarding",
      "/server-setup",
      "/shared/abc",
    ]) {
      state.pathname = pathname;
      expect(showRail(), pathname).toBe(false);
    }
    state.pathname = "/trips/abc";
    expect(showRail()).toBe(true);
  });
});

describe("isEdgeToEdge", () => {
  it("is true only for the screens that bring their own panel", () => {
    for (const pathname of [
      "/auth/email-login",
      "/auth/email-register",
      "/onboarding",
      "/server-setup",
    ]) {
      expect(isEdgeToEdge(pathname), pathname).toBe(true);
    }
    for (const pathname of [
      "/",
      "/auth/callback",
      "/trips/abc",
      "/shared/abc",
    ]) {
      expect(isEdgeToEdge(pathname), pathname).toBe(false);
    }
  });
});
