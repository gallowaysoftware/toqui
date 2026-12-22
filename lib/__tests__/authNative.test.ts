import { describe, it, expect, vi, beforeEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";
import React from "react";

// On a phone the keychain answers later, where the browser's storage answers
// at once: a sign-out and a renewal can each be part-way through it.

vi.mock("react-native", async () => {
  const actual = await vi.importActual<typeof import("react-native")>("react-native");
  return { ...actual, Platform: { OS: "ios" } };
});

// The keychain is faked beneath expo-secure-store, not in place of it: vitest
// hands a mocked module to only the first of several imports made at once,
// which is how the provider reads its three values at start.
const keychain = vi.hoisted(() => new Map<string, string>());
vi.mock("expo-modules-core", () => ({
  requireNativeModule: () => ({
    getValueWithKeyAsync: async (key: string) => keychain.get(key) ?? null,
    setValueWithKeyAsync: async (value: string, key: string) => void keychain.set(key, value),
    deleteValueWithKeyAsync: async (key: string) => {
      await new Promise((resolve) => setTimeout(resolve, 0));
      keychain.delete(key);
    },
  }),
}));
vi.mock("@react-native-async-storage/async-storage", () => ({
  default: {
    getAllKeys: vi.fn(() => Promise.resolve([])),
    multiRemove: vi.fn(() => Promise.resolve()),
  },
}));

const mockRefreshToken = vi.fn();
vi.mock("@connectrpc/connect-web", () => ({ createConnectTransport: vi.fn(() => "transport") }));
vi.mock("@connectrpc/connect", async () => ({
  ...(await vi.importActual<typeof import("@connectrpc/connect")>("@connectrpc/connect")),
  createClient: vi.fn(() => ({ refreshToken: mockRefreshToken })),
}));
vi.mock("@gen/toqui/v1/auth_pb", () => ({ AuthService: "MockAuthService" }));

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { AuthProvider, useAuth } from "../auth";

const wrapper = ({ children }: { children: React.ReactNode }) =>
  React.createElement(
    QueryClientProvider,
    { client: new QueryClient() },
    React.createElement(AuthProvider, null, children),
  );

async function signedIn() {
  keychain.set("toqui_access_token", "at");
  keychain.set("toqui_refresh_token", "rt");
  keychain.set("toqui_user", JSON.stringify({ id: "u-1", email: "a@b", name: "A" }));
  const hook = renderHook(() => useAuth(), { wrapper });
  await waitFor(() => expect(hook.result.current.accessToken).toBe("at"));
  return hook;
}

beforeEach(() => {
  keychain.clear();
  mockRefreshToken.mockReset();
  // Sign-out revokes nothing on the server, which goes on accepting the token.
  mockRefreshToken.mockResolvedValue({
    accessToken: "at-2",
    refreshToken: "rt-2",
    user: { id: "u-1", email: "a@b", name: "A" },
  });
});

describe("AuthProvider on a phone", () => {
  it("a sign-out right behind the start of a renewal is not undone by it", async () => {
    const { result } = await signedIn();

    await act(async () => {
      const renewal = result.current.refreshTokens();
      await result.current.logout();
      expect(await renewal).toBeNull();
    });

    expect(mockRefreshToken).not.toHaveBeenCalled();
    expect(result.current.accessToken).toBeNull();
    expect([...keychain.keys()]).toEqual([]);
  });

  it("a renewal asked for while a sign-out is still emptying the keychain finds no token", async () => {
    const { result } = await signedIn();

    await act(async () => {
      const signOut = result.current.logout();
      const renewal = result.current.refreshTokens();
      await signOut;
      expect(await renewal).toBeNull();
    });

    expect(mockRefreshToken).not.toHaveBeenCalled();
    expect(result.current.accessToken).toBeNull();
    expect(result.current.user).toBeNull();
    expect([...keychain.keys()]).toEqual([]);
  });
});
