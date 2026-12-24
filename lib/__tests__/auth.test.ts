// CLAIMED BY AGENT 1
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";
import React from "react";

// ---------------------------------------------------------------------------
// Mocks — must be declared before any import that touches the modules
// ---------------------------------------------------------------------------

// Mock ConnectRPC: createConnectTransport and createClient
const mockGoogleLogin = vi.fn();
const mockOIDCLogin = vi.fn();
const mockEmailLogin = vi.fn();
const mockEmailRegister = vi.fn();
const mockRefreshToken = vi.fn();
const mockBeginPasskeyLogin = vi.fn();
const mockFinishPasskeyLogin = vi.fn();
const mockBeginPasskeySignup = vi.fn();
const mockFinishPasskeySignup = vi.fn();
const mockGetPasskey = vi.fn();
const mockCreatePasskey = vi.fn();

vi.mock("@connectrpc/connect-web", () => ({
  createConnectTransport: vi.fn(() => "mock-transport"),
}));

vi.mock("@connectrpc/connect", async () => ({
  ...(await vi.importActual<typeof import("@connectrpc/connect")>("@connectrpc/connect")),
  createClient: vi.fn(() => ({
    googleLogin: mockGoogleLogin,
    oIDCLogin: mockOIDCLogin,
    emailLogin: mockEmailLogin,
    emailRegister: mockEmailRegister,
    refreshToken: mockRefreshToken,
    beginPasskeyLogin: mockBeginPasskeyLogin,
    finishPasskeyLogin: mockFinishPasskeyLogin,
    beginPasskeySignup: mockBeginPasskeySignup,
    finishPasskeySignup: mockFinishPasskeySignup,
  })),
}));

vi.mock("../passkeys", async () => {
  const actual = await vi.importActual<typeof import("../passkeys")>("../passkeys");
  return {
    PasskeyError: actual.PasskeyError,
    getPasskey: (options: string) => mockGetPasskey(options),
    createPasskey: (options: string) => mockCreatePasskey(options),
    describeThisDevice: () => "Chrome on Linux",
  };
});

vi.mock("@gen/toqui/v1/auth_pb", () => ({
  AuthService: "MockAuthService",
}));

// We run in jsdom so Platform.OS === "web" and localStorage is used.
// No need to mock expo-secure-store for web path, but mock the module
// in case the import is resolved statically.
vi.mock("expo-secure-store", () => ({
  getItemAsync: vi.fn(),
  setItemAsync: vi.fn(),
  deleteItemAsync: vi.fn(),
}));

// Now import the module under test
import { Code, ConnectError } from "@connectrpc/connect";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { AuthProvider, useAuth } from "../auth";
import { offlineStorage } from "../offline/offlineStorage";

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

let queryClient = new QueryClient();

function wrapper({ children }: { children: React.ReactNode }) {
  return React.createElement(
    QueryClientProvider,
    { client: queryClient },
    React.createElement(AuthProvider, null, children),
  );
}

const BUNDLE = "toqui_offline_bundle_trip-1";
const SYNC_META = "toqui_offline_sync_meta_trip-1";

// One person's session with their travel data on the device, as mid-trip.
function signedInWithTravelData(id = "u-1") {
  localStorage.setItem("toqui_access_token", "at");
  localStorage.setItem("toqui_refresh_token", "rt");
  localStorage.setItem("toqui_user", JSON.stringify({ id, email: "a@b", name: "A" }));
  localStorage.setItem(BUNDLE, JSON.stringify({ savedBy: id, bookings: [{ confirmation_code: "ABC123" }] }));
  localStorage.setItem(SYNC_META, JSON.stringify({ lastSyncedAt: "x" }));
  localStorage.setItem("toqui_theme", "dark");
  queryClient.setQueryData(["trips"], [{ id: "trip-1" }]);
  queryClient.setQueryData(["bookings", "trip-1"], [{ confirmationCode: "ABC123" }]);
}

const travelDataLeft = () => ({
  saved: [BUNDLE, SYNC_META].filter((key) => localStorage.getItem(key) !== null),
  cached: queryClient.getQueryCache().getAll().length,
});
const NOTHING = { saved: [], cached: 0 };
const EVERYTHING = { saved: [BUNDLE, SYNC_META], cached: 2 };

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe("AuthProvider", () => {
  beforeEach(() => {
    localStorage.clear();
    vi.clearAllMocks();
    // Answers queued by a test that never asked for them would go to the next one.
    mockRefreshToken.mockReset();
    queryClient = new QueryClient();
  });

  afterEach(() => {
    localStorage.clear();
  });

  // ── useAuth outside provider ──────────────────────────────────────────

  it("throws when useAuth is called outside AuthProvider", () => {
    // Suppress React error boundary noise
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});
    expect(() => renderHook(() => useAuth())).toThrow(
      "useAuth must be used within AuthProvider",
    );
    spy.mockRestore();
  });

  // ── Initial state: no persisted data ──────────────────────────────────

  it("starts in loading state then resolves with null tokens", async () => {
    const { result } = renderHook(() => useAuth(), { wrapper });

    // isLoading should be true initially
    expect(result.current.isLoading).toBe(true);

    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.accessToken).toBeNull();
    expect(result.current.refreshToken).toBeNull();
    expect(result.current.user).toBeNull();
  });

  // ── Hydration from localStorage ─────────────────────────────────────

  it("restores tokens and user from localStorage on mount", async () => {
    const user = { id: "u1", email: "a@b.com", name: "Alice" };
    localStorage.setItem("toqui_access_token", "at-123");
    localStorage.setItem("toqui_refresh_token", "rt-456");
    localStorage.setItem("toqui_user", JSON.stringify(user));

    const { result } = renderHook(() => useAuth(), { wrapper });

    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.accessToken).toBe("at-123");
    expect(result.current.refreshToken).toBe("rt-456");
    expect(result.current.user).toEqual(user);
  });

  it("handles corrupt user JSON gracefully on hydration", async () => {
    localStorage.setItem("toqui_access_token", "at-123");
    localStorage.setItem("toqui_refresh_token", "rt-456");
    localStorage.setItem("toqui_user", "NOT-JSON{{{");

    const { result } = renderHook(() => useAuth(), { wrapper });

    await waitFor(() => expect(result.current.isLoading).toBe(false));

    // Tokens should still load; user should be null because parse failed
    expect(result.current.accessToken).toBe("at-123");
    expect(result.current.user).toBeNull();
  });

  // ── Login flow ────────────────────────────────────────────────────────

  it("login stores tokens and user in state and localStorage", async () => {
    mockGoogleLogin.mockResolvedValueOnce({
      accessToken: "new-at",
      refreshToken: "new-rt",
      user: { id: "u2", email: "b@c.com", name: "Bob" },
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.login("google-code-xyz", "http://redirect");
    });

    expect(result.current.accessToken).toBe("new-at");
    expect(result.current.refreshToken).toBe("new-rt");
    expect(result.current.user).toEqual({
      id: "u2",
      email: "b@c.com",
      name: "Bob",
    });

    // Verify persistence
    expect(localStorage.getItem("toqui_access_token")).toBe("new-at");
    expect(localStorage.getItem("toqui_refresh_token")).toBe("new-rt");
    expect(JSON.parse(localStorage.getItem("toqui_user")!)).toEqual({
      id: "u2",
      email: "b@c.com",
      name: "Bob",
    });
  });

  it("login with no user in response does not crash and does not store user", async () => {
    mockGoogleLogin.mockResolvedValueOnce({
      accessToken: "at-no-user",
      refreshToken: "rt-no-user",
      user: undefined, // server returned no user
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.login("code");
    });

    expect(result.current.accessToken).toBe("at-no-user");
    expect(result.current.user).toBeNull();
    // user key should NOT have been written
    expect(localStorage.getItem("toqui_user")).toBeNull();
  });

  it("login passes redirectUri to googleLogin RPC", async () => {
    mockGoogleLogin.mockResolvedValueOnce({
      accessToken: "at",
      refreshToken: "rt",
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.login("the-code", "https://app.toqui.travel/callback");
    });

    expect(mockGoogleLogin).toHaveBeenCalledWith({
      code: "the-code",
      redirectUri: "https://app.toqui.travel/callback",
    });
  });

  it("login defaults redirectUri to empty string when omitted", async () => {
    mockGoogleLogin.mockResolvedValueOnce({
      accessToken: "at",
      refreshToken: "rt",
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.login("code-only");
    });

    expect(mockGoogleLogin).toHaveBeenCalledWith({
      code: "code-only",
      redirectUri: "",
    });
  });

  // ── OIDC / SSO flow ───────────────────────────────────────────────────
  it("loginWithOIDC stores tokens and user and passes code+redirect+verifier", async () => {
    mockOIDCLogin.mockResolvedValueOnce({
      accessToken: "oidc-at",
      refreshToken: "oidc-rt",
      user: { id: "u9", email: "sso@corp.com", name: "Esso" },
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.loginWithOIDC("sso-code", "https://app.example.com/auth/callback", "verifier-123");
    });

    expect(mockOIDCLogin).toHaveBeenCalledWith({
      code: "sso-code",
      redirectUri: "https://app.example.com/auth/callback",
      codeVerifier: "verifier-123",
    });
    expect(result.current.accessToken).toBe("oidc-at");
    expect(result.current.user).toEqual({ id: "u9", email: "sso@corp.com", name: "Esso" });
    expect(localStorage.getItem("toqui_refresh_token")).toBe("oidc-rt");
  });

  it("loginWithOIDC defaults codeVerifier to empty string when omitted (web flow)", async () => {
    mockOIDCLogin.mockResolvedValueOnce({ accessToken: "at", refreshToken: "rt" });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.loginWithOIDC("code", "https://app.example.com/auth/callback");
    });

    expect(mockOIDCLogin).toHaveBeenCalledWith({
      code: "code",
      redirectUri: "https://app.example.com/auth/callback",
      codeVerifier: "",
    });
  });

  // ── Logout flow ───────────────────────────────────────────────────────

  it("logout clears state and all localStorage keys", async () => {
    localStorage.setItem("toqui_access_token", "at");
    localStorage.setItem("toqui_refresh_token", "rt");
    localStorage.setItem("toqui_user", '{"id":"1","email":"a@b","name":"A"}');

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    // Verify hydration first
    expect(result.current.accessToken).toBe("at");

    await act(async () => {
      await result.current.logout();
    });

    expect(result.current.accessToken).toBeNull();
    expect(result.current.refreshToken).toBeNull();
    expect(result.current.user).toBeNull();

    expect(localStorage.getItem("toqui_access_token")).toBeNull();
    expect(localStorage.getItem("toqui_refresh_token")).toBeNull();
    expect(localStorage.getItem("toqui_user")).toBeNull();
  });

  it("logout leaves no saved trip and nothing read this session for the next person", async () => {
    signedInWithTravelData();
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(travelDataLeft()).toEqual(EVERYTHING);

    await act(async () => {
      await result.current.logout();
    });

    expect(travelDataLeft()).toEqual(NOTHING);
    // What is not one person's stays.
    expect(localStorage.getItem("toqui_theme")).toBe("dark");
  });

  it("logout drops a read that was still on its way", async () => {
    signedInWithTravelData();
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    let answer!: (rows: unknown[]) => void;
    void queryClient
      .fetchQuery({
        queryKey: ["bookings", "trip-2"],
        queryFn: () => new Promise<unknown[]>((resolve) => (answer = resolve)),
      })
      .catch(() => {});
    await waitFor(() => expect(answer).toBeDefined());

    await act(async () => {
      await result.current.logout();
      answer([{ confirmationCode: "LATE99" }]);
    });

    expect(travelDataLeft()).toEqual(NOTHING);
  });

  // ── Signing in over a session ─────────────────────────────────────────

  it("signing in as someone else without signing out first leaves them none of the last person's travel data", async () => {
    signedInWithTravelData("u-1");
    mockEmailLogin.mockResolvedValueOnce({
      accessToken: "at-2",
      refreshToken: "rt-2",
      user: { id: "u-2", email: "c@d", name: "C" },
    });
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.loginWithEmail("c@d", "pw");
    });

    expect(result.current.user?.id).toBe("u-2");
    expect(travelDataLeft()).toEqual(NOTHING);
  });

  it("signing in as someone else swaps the token in the same step as it empties the cache", async () => {
    signedInWithTravelData("u-1");
    mockEmailLogin.mockResolvedValueOnce({
      accessToken: "at-2",
      refreshToken: "rt-2",
      user: { id: "u-2", email: "c@d", name: "C" },
    });
    let cleared!: () => void;
    const clearing = vi
      .spyOn(offlineStorage, "clear")
      .mockReturnValueOnce(new Promise((resolve) => (cleared = resolve)));
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    let signIn!: Promise<void>;
    await act(async () => {
      signIn = result.current.loginWithEmail("c@d", "pw");
      await waitFor(() => expect(clearing).toHaveBeenCalled());
    });
    // A read begun now, while the saved copies are still being removed, is the new person's.
    expect(travelDataLeft().cached).toBe(0);
    expect(result.current.accessToken).toBe("at-2");
    expect(result.current.user?.id).toBe("u-2");

    await act(async () => {
      cleared();
      await signIn;
    });
    expect(localStorage.getItem("toqui_refresh_token")).toBe("rt-2");
    clearing.mockRestore();
  });

  it("signing in again as the same person keeps their travel data", async () => {
    signedInWithTravelData("u-1");
    mockEmailLogin.mockResolvedValueOnce({
      accessToken: "at-2",
      refreshToken: "rt-2",
      user: { id: "u-1", email: "a@b", name: "A" },
    });
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.loginWithEmail("a@b", "pw");
    });

    expect(result.current.accessToken).toBe("at-2");
    expect(travelDataLeft()).toEqual(EVERYTHING);
  });

  // ── Token refresh ─────────────────────────────────────────────────────

  it("refreshTokens exchanges refresh token and updates both state and storage", async () => {
    localStorage.setItem("toqui_refresh_token", "old-rt");

    mockRefreshToken.mockResolvedValueOnce({
      accessToken: "fresh-at",
      refreshToken: "fresh-rt",
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    let newToken: string | null = null;
    await act(async () => {
      newToken = await result.current.refreshTokens();
    });

    expect(newToken).toBe("fresh-at");
    expect(result.current.accessToken).toBe("fresh-at");
    expect(result.current.refreshToken).toBe("fresh-rt");

    // Storage is also updated
    expect(localStorage.getItem("toqui_access_token")).toBe("fresh-at");
    expect(localStorage.getItem("toqui_refresh_token")).toBe("fresh-rt");
  });

  describe("a session that ends", () => {
    const refused = new ConnectError("invalid refresh token", Code.Unauthenticated);

    it("names whose it was when the server refuses the token, until the next sign-in", async () => {
      signedInWithTravelData();
      mockRefreshToken.mockRejectedValue(refused);
      const { result } = renderHook(() => useAuth(), { wrapper });
      await waitFor(() => expect(result.current.user?.id).toBe("u-1"));
      expect(result.current.endedUserId).toBeNull();

      await act(async () => {
        await result.current.refreshTokens();
      });
      expect(result.current.endedUserId).toBe("u-1");
      expect(travelDataLeft()).toEqual(NOTHING);

      mockEmailLogin.mockResolvedValue({ accessToken: "at-2", refreshToken: "rt-2", user: { id: "u-1", email: "a@b", name: "A" } });
      await act(async () => {
        await result.current.loginWithEmail("a@b", "pw");
      });
      expect(result.current.endedUserId).toBeNull();
    });

    it.each([
      ["the network fails", ConnectError.from(new TypeError("Failed to fetch"))],
      ["the server faults", new ConnectError("internal error", Code.Internal)],
    ])("is not one where %s", async (_, failure) => {
      signedInWithTravelData();
      mockRefreshToken.mockRejectedValue(failure);
      const { result } = renderHook(() => useAuth(), { wrapper });
      await waitFor(() => expect(result.current.user?.id).toBe("u-1"));
      await act(async () => {
        await result.current.refreshTokens();
      });
      expect(result.current.endedUserId).toBeNull();
      expect(result.current.accessToken).toBe("at");
      expect(travelDataLeft()).toEqual(EVERYTHING);
    });

    it("is not one the person signed out of here", async () => {
      signedInWithTravelData();
      const { result } = renderHook(() => useAuth(), { wrapper });
      await waitFor(() => expect(result.current.user?.id).toBe("u-1"));
      await act(async () => {
        await result.current.logout();
      });
      expect(result.current.endedUserId).toBeNull();
    });

    it("ends in the other tabs too", async () => {
      signedInWithTravelData();
      const { result } = renderHook(() => useAuth(), { wrapper });
      await waitFor(() => expect(result.current.user?.id).toBe("u-1"));
      await act(async () => {
        window.dispatchEvent(new StorageEvent("storage", { key: "toqui_user", newValue: null, storageArea: localStorage }));
      });
      expect(result.current.endedUserId).toBe("u-1");
    });

    it.each([
      ["straight after the last person", false],
      ["after a sign-out", true],
    ])("is over once someone signs in from another tab %s", async (_, signedOutFirst) => {
      signedInWithTravelData();
      const { result } = renderHook(() => useAuth(), { wrapper });
      await waitFor(() => expect(result.current.user?.id).toBe("u-1"));
      const inAnotherTab = (newValue: string | null) =>
        act(async () => {
          window.dispatchEvent(new StorageEvent("storage", { key: "toqui_user", newValue, storageArea: localStorage }));
        });
      if (signedOutFirst) await inAnotherTab(null);
      await inAnotherTab(JSON.stringify({ id: "u-2", email: "c@d", name: "C" }));
      expect(result.current.user?.id).toBe("u-2");
      expect(result.current.endedUserId).toBeNull();
    });
  });

  describe("tabs renewing at once", () => {
    // The part of the Web Locks API the app uses: one holder, the rest in line.
    function fakeLocks() {
      let last: Promise<unknown> = Promise.resolve();
      return {
        request: vi.fn((_: string, { signal }: { signal: AbortSignal }, run: () => Promise<unknown>) => {
          const aborted = new Promise<never>((_, reject) =>
            signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError"))),
          );
          const held = Promise.race([last, aborted]).then(run);
          last = held.catch(() => undefined);
          return held;
        }),
      };
    }
    const renewed = (n: number) => ({
      accessToken: `at-${n}`,
      refreshToken: `rt-${n}`,
      user: { id: "u-1", email: "a@b", name: "A" },
    });

    afterEach(() => {
      vi.useRealTimers();
      Reflect.deleteProperty(navigator, "locks");
    });

    async function twoTabs(locks: object) {
      Object.defineProperty(navigator, "locks", { value: locks, configurable: true });
      signedInWithTravelData();
      const tabs = [renderHook(() => useAuth(), { wrapper }), renderHook(() => useAuth(), { wrapper })];
      for (const tab of tabs) await waitFor(() => expect(tab.result.current.user?.id).toBe("u-1"));
      return tabs;
    }

    it("sends one request, and the tab that waited uses the token it brought", async () => {
      let calls = 0;
      mockRefreshToken.mockImplementation(async () => renewed(++calls + 1));
      const tabs = await twoTabs(fakeLocks());
      let tokens: (string | null)[] = [];
      await act(async () => {
        tokens = await Promise.all(tabs.map((tab) => tab.result.current.refreshTokens()));
      });
      expect(mockRefreshToken).toHaveBeenCalledTimes(1);
      expect(tokens).toEqual(["at-2", "at-2"]);
      for (const tab of tabs) {
        expect(tab.result.current.accessToken).toBe("at-2");
        expect(tab.result.current.refreshToken).toBe("rt-2");
      }
    });

    it("lets the tab that waited try for itself when the first one's request failed", async () => {
      mockRefreshToken
        .mockRejectedValueOnce(ConnectError.from(new TypeError("Failed to fetch")))
        .mockResolvedValueOnce(renewed(2));
      const tabs = await twoTabs(fakeLocks());
      let tokens: (string | null)[] = [];
      await act(async () => {
        tokens = await Promise.all(tabs.map((tab) => tab.result.current.refreshTokens()));
      });
      expect(tokens).toEqual([null, "at-2"]);
    });

    it("does not answer one person's request with the token of the next", async () => {
      const next = JSON.stringify({ id: "u-2", email: "c@d", name: "C" });
      const locks = {
        request: async (_: string, __: object, run: () => Promise<unknown>) => {
          localStorage.setItem("toqui_user", next);
          localStorage.setItem("toqui_access_token", "at-other");
          localStorage.setItem("toqui_refresh_token", "rt-other");
          // Heard of while waiting, so that what is stored now matches who is signed in.
          window.dispatchEvent(new StorageEvent("storage", { key: "toqui_user", newValue: next, storageArea: localStorage }));
          return run();
        },
      };
      const [tab] = await twoTabs(locks);
      let token: string | null = "unset";
      await act(async () => {
        token = await tab.result.current.refreshTokens();
      });
      expect(tab.result.current.user?.id).toBe("u-2");
      expect(token).toBeNull();
      expect(mockRefreshToken).not.toHaveBeenCalled();
    });

    it("does not take up a token stored for someone else", async () => {
      const locks = {
        request: async (_: string, __: object, run: () => Promise<unknown>) => {
          localStorage.setItem("toqui_user", JSON.stringify({ id: "u-2", email: "c@d", name: "C" }));
          localStorage.setItem("toqui_access_token", "at-other");
          localStorage.setItem("toqui_refresh_token", "rt-other");
          return run();
        },
      };
      mockRefreshToken.mockResolvedValue({ ...renewed(3), user: { id: "u-2", email: "c@d", name: "C" } });
      const [tab] = await twoTabs(locks);
      await act(async () => {
        await tab.result.current.refreshTokens();
      });
      expect(mockRefreshToken).toHaveBeenCalledWith({ refreshToken: "rt-other" });
      expect(tab.result.current.user?.id).toBe("u-2");
      expect(travelDataLeft()).toEqual(NOTHING);
    });

    it("keeps what another tab stored while its own answer was on the way", async () => {
      let answer: (value: object) => void = () => {};
      mockRefreshToken.mockReturnValue(new Promise((resolve) => (answer = resolve)));
      const [tab] = await twoTabs(fakeLocks());
      let token: string | null = null;
      await act(async () => {
        const renewal = tab.result.current.refreshTokens();
        await vi.waitFor(() => expect(mockRefreshToken).toHaveBeenCalled());
        localStorage.setItem("toqui_access_token", "at-3");
        localStorage.setItem("toqui_refresh_token", "rt-3");
        answer(renewed(2));
        token = await renewal;
      });
      expect(token).toBe("at-3");
      expect(tab.result.current.refreshToken).toBe("rt-3");
      expect(localStorage.getItem("toqui_refresh_token")).toBe("rt-3");
      expect(localStorage.getItem("toqui_access_token")).toBe("at-3");
    });

    it("stops waiting for a tab that never lets go", async () => {
      mockRefreshToken.mockResolvedValue(renewed(2));
      const stuck = fakeLocks();
      const [tab] = await twoTabs(stuck);
      void stuck.request("", { signal: new AbortController().signal }, () => new Promise(() => {}));
      vi.useFakeTimers();
      let token: string | null = null;
      await act(async () => {
        const renewal = tab.result.current.refreshTokens();
        await vi.advanceTimersByTimeAsync(10_000);
        token = await renewal;
      });
      expect(token).toBe("at-2");
    });
  });

  it("refreshTokens reads refresh token from storage, not from state", async () => {
    // This is important: refreshTokens reads from tokenStorage.get, not
    // from the React state `refreshToken`. This means even if React state
    // is stale (e.g., due to a concurrent update), the storage value is
    // the source of truth.
    localStorage.setItem("toqui_refresh_token", "storage-rt");

    mockRefreshToken.mockResolvedValueOnce({
      accessToken: "at",
      refreshToken: "rt",
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.refreshTokens();
    });

    // The RPC should have been called with the storage value
    expect(mockRefreshToken).toHaveBeenCalledWith({
      refreshToken: "storage-rt",
    });
  });

  it("refreshTokens returns null and clears tokens when no refresh token exists", async () => {
    // No refresh token in storage
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    let newToken: string | null = "should-be-null";
    await act(async () => {
      newToken = await result.current.refreshTokens();
    });

    expect(newToken).toBeNull();
    expect(mockRefreshToken).not.toHaveBeenCalled();
  });

  it("refreshTokens syncs the user snapshot from the response", async () => {
    localStorage.setItem("toqui_refresh_token", "old-rt");
    localStorage.setItem(
      "toqui_user",
      JSON.stringify({ id: "u5", email: "e@f.com", name: "Eve" }),
    );

    mockRefreshToken.mockResolvedValueOnce({
      accessToken: "fresh-at",
      refreshToken: "fresh-rt",
      user: {
        id: "u5",
        email: "e@f.com",
        name: "Eve Renamed",
      },
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.refreshTokens();
    });

    expect(result.current.user?.name).toBe("Eve Renamed");
    const stored = JSON.parse(localStorage.getItem("toqui_user")!);
    expect(stored.name).toBe("Eve Renamed");
  });

  it("refreshTokens ends the session, and clears the device, when the server refuses the token", async () => {
    signedInWithTravelData();
    mockRefreshToken.mockRejectedValueOnce(
      new ConnectError("invalid refresh token", Code.Unauthenticated),
    );
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    let newToken: string | null = "should-be-null";
    await act(async () => {
      newToken = await result.current.refreshTokens();
    });

    expect(newToken).toBeNull();
    expect(result.current.accessToken).toBeNull();
    expect(result.current.refreshToken).toBeNull();
    expect(result.current.user).toBeNull();
    expect(localStorage.getItem("toqui_access_token")).toBeNull();
    expect(localStorage.getItem("toqui_refresh_token")).toBeNull();
    expect(localStorage.getItem("toqui_user")).toBeNull();
    expect(travelDataLeft()).toEqual(NOTHING);

    spy.mockRestore();
  });

  it.each([
    // What connect-web makes of a fetch that never reached the server.
    ["the network is down", ConnectError.from(new TypeError("Failed to fetch"))],
    ["the request is cut off", new TypeError("Network request failed")],
    ["the server is failing", new ConnectError("internal", Code.Internal)],
    ["a gateway cannot reach the server", new ConnectError("bad gateway", Code.Unavailable)],
    ["the server is limiting attempts", new ConnectError("too many", Code.ResourceExhausted)],
  ])("refreshTokens keeps the session when %s", async (_, failure) => {
    signedInWithTravelData();
    mockRefreshToken.mockRejectedValueOnce(failure);
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    let newToken: string | null = "should-be-null";
    await act(async () => {
      newToken = await result.current.refreshTokens();
    });

    expect(newToken).toBeNull();
    expect(result.current.accessToken).toBe("at");
    expect(result.current.refreshToken).toBe("rt");
    expect(result.current.user?.id).toBe("u-1");
    expect(localStorage.getItem("toqui_access_token")).toBe("at");
    expect(localStorage.getItem("toqui_refresh_token")).toBe("rt");
    expect(localStorage.getItem("toqui_user")).not.toBeNull();
    expect(travelDataLeft()).toEqual(EVERYTHING);

    spy.mockRestore();
  });

  it("a renewal answered after sign-out does not sign the person back in", async () => {
    signedInWithTravelData();
    let answer!: (res: unknown) => void;
    mockRefreshToken.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    let renewal!: Promise<string | null>;
    await act(async () => {
      renewal = result.current.refreshTokens();
    });
    await waitFor(() => expect(mockRefreshToken).toHaveBeenCalled());
    await act(async () => {
      await result.current.logout();
      answer({ accessToken: "at-2", refreshToken: "rt-2", user: { id: "u-1", email: "a@b", name: "A" } });
      expect(await renewal).toBeNull();
    });

    expect(result.current.accessToken).toBeNull();
    expect(result.current.user).toBeNull();
    expect(localStorage.getItem("toqui_access_token")).toBeNull();
    expect(localStorage.getItem("toqui_refresh_token")).toBeNull();
    expect(localStorage.getItem("toqui_user")).toBeNull();
  });

  it("a renewal answered while a sign-in as someone else is clearing the device hands back no token", async () => {
    signedInWithTravelData("u-1");
    let answer!: (res: unknown) => void;
    mockRefreshToken.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
    mockEmailLogin.mockResolvedValueOnce({
      accessToken: "at-2",
      refreshToken: "rt-2",
      user: { id: "u-2", email: "c@d", name: "C" },
    });
    let cleared!: () => void;
    const clearing = vi
      .spyOn(offlineStorage, "clear")
      .mockReturnValueOnce(new Promise((resolve) => (cleared = resolve)));
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    let renewal!: Promise<string | null>;
    await act(async () => {
      renewal = result.current.refreshTokens();
    });
    await waitFor(() => expect(mockRefreshToken).toHaveBeenCalled());
    await act(async () => {
      const signIn = result.current.loginWithEmail("c@d", "pw");
      await waitFor(() => expect(clearing).toHaveBeenCalled());
      answer({ accessToken: "at-1b", refreshToken: "rt-1b", user: { id: "u-1", email: "a@b", name: "A" } });
      // A request retried with this token would put the last person's trips back in the cache.
      expect(await renewal).toBeNull();
      cleared();
      await signIn;
    });

    expect(result.current.accessToken).toBe("at-2");
    expect(result.current.user?.id).toBe("u-2");
    expect(localStorage.getItem("toqui_refresh_token")).toBe("rt-2");
    clearing.mockRestore();
  });

  it("a renewal asked for while a sign-in is clearing the device renews for the person signing in", async () => {
    signedInWithTravelData("u-1");
    mockEmailLogin.mockResolvedValueOnce({
      accessToken: "at-2",
      refreshToken: "rt-2",
      user: { id: "u-2", email: "c@d", name: "C" },
    });
    // What the server would answer for either token, each for its own person.
    mockRefreshToken.mockImplementation(async ({ refreshToken }: { refreshToken: string }) =>
      refreshToken === "rt-2"
        ? { accessToken: "at-3", refreshToken: "rt-3", user: { id: "u-2", email: "c@d", name: "C" } }
        : { accessToken: "at-1b", refreshToken: "rt-1b", user: { id: "u-1", email: "a@b", name: "A" } },
    );
    let cleared!: () => void;
    const clearing = vi
      .spyOn(offlineStorage, "clear")
      .mockReturnValueOnce(new Promise((resolve) => (cleared = resolve)));
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      const signIn = result.current.loginWithEmail("c@d", "pw");
      await waitFor(() => expect(clearing).toHaveBeenCalled());
      const renewal = result.current.refreshTokens();
      await new Promise((resolve) => setTimeout(resolve, 0));
      cleared();
      await signIn;
      expect(await renewal).toBe("at-3");
    });

    expect(mockRefreshToken.mock.calls).toEqual([[{ refreshToken: "rt-2" }]]);
    expect(result.current.user?.id).toBe("u-2");
    expect(localStorage.getItem("toqui_refresh_token")).toBe("rt-3");
    clearing.mockRestore();
  });

  it("a sign-out while a renewal that came back as someone else is clearing the device stands", async () => {
    signedInWithTravelData("u-1");
    mockRefreshToken.mockResolvedValueOnce({
      accessToken: "at-2",
      refreshToken: "rt-2",
      user: { id: "u-2", email: "c@d", name: "C" },
    });
    let cleared!: () => void;
    const clearing = vi
      .spyOn(offlineStorage, "clear")
      .mockReturnValueOnce(new Promise((resolve) => (cleared = resolve)));
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      const renewal = result.current.refreshTokens();
      await waitFor(() => expect(clearing).toHaveBeenCalled());
      await result.current.logout();
      cleared();
      expect(await renewal).toBeNull();
    });

    expect(result.current.accessToken).toBeNull();
    expect(result.current.user).toBeNull();
    expect(localStorage.getItem("toqui_refresh_token")).toBeNull();
    clearing.mockRestore();
  });

  it("a refusal answered after someone else signed in does not end their session", async () => {
    signedInWithTravelData("u-1");
    let refuse!: (err: unknown) => void;
    mockRefreshToken.mockReturnValueOnce(new Promise((_, reject) => (refuse = reject)));
    mockEmailLogin.mockResolvedValueOnce({
      accessToken: "at-2",
      refreshToken: "rt-2",
      user: { id: "u-2", email: "c@d", name: "C" },
    });
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    let renewal!: Promise<string | null>;
    await act(async () => {
      renewal = result.current.refreshTokens();
    });
    await waitFor(() => expect(mockRefreshToken).toHaveBeenCalled());
    await act(async () => {
      await result.current.loginWithEmail("c@d", "pw");
      refuse(new ConnectError("invalid refresh token", Code.Unauthenticated));
      expect(await renewal).toBeNull();
    });

    expect(result.current.accessToken).toBe("at-2");
    expect(result.current.user?.id).toBe("u-2");
    expect(localStorage.getItem("toqui_refresh_token")).toBe("rt-2");
    spy.mockRestore();
  });

  it("renewals asked for at the same moment share one request", async () => {
    signedInWithTravelData();
    mockRefreshToken.mockResolvedValue({ accessToken: "at-2", refreshToken: "rt-2" });
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    let tokens: (string | null)[] = [];
    await act(async () => {
      tokens = await Promise.all([result.current.refreshTokens(), result.current.refreshTokens()]);
    });
    expect(tokens).toEqual(["at-2", "at-2"]);
    expect(mockRefreshToken).toHaveBeenCalledTimes(1);

    await act(async () => {
      await result.current.refreshTokens();
    });
    expect(mockRefreshToken).toHaveBeenCalledTimes(2);
  });

  it("a renewal that comes back as someone else leaves them none of the last person's travel data", async () => {
    signedInWithTravelData("u-1");
    mockRefreshToken.mockResolvedValue({
      accessToken: "at-2",
      refreshToken: "rt-2",
      user: { id: "u-2", email: "c@d", name: "C" },
    });
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.refreshTokens();
    });
    expect(result.current.user?.id).toBe("u-2");
    expect(travelDataLeft()).toEqual(NOTHING);

    // What that person then reads is theirs, and their own next renewal keeps it.
    queryClient.setQueryData(["trips"], [{ id: "trip-2" }]);
    await act(async () => {
      await result.current.refreshTokens();
    });
    expect(travelDataLeft().cached).toBe(1);
  });

  // ── Another tab of the same browser ───────────────────────────────────

  describe("when another tab changes who is signed in", () => {
    // What the browser tells every other tab after a write to the shared storage.
    const fromAnotherTab = (key: string | null, newValue: string | null) =>
      act(async () => {
        window.dispatchEvent(new StorageEvent("storage", { key, newValue, storageArea: localStorage }));
      });
    const start = async () => {
      signedInWithTravelData("u-1");
      const hook = renderHook(() => useAuth(), { wrapper });
      await waitFor(() => expect(hook.result.current.isLoading).toBe(false));
      return hook;
    };

    it("follows a sign-out there, and keeps nothing of the person here", async () => {
      const { result } = await start();

      await fromAnotherTab("toqui_access_token", null);
      await fromAnotherTab("toqui_refresh_token", null);
      await fromAnotherTab("toqui_user", null);

      expect(result.current.accessToken).toBeNull();
      expect(result.current.refreshToken).toBeNull();
      expect(result.current.user).toBeNull();
      expect(travelDataLeft()).toEqual(NOTHING);
    });

    it("holds no token between learning of the next person and getting theirs", async () => {
      const { result } = await start();

      await fromAnotherTab("toqui_user", JSON.stringify({ id: "u-2", email: "c@d", name: "C" }));
      expect(result.current.user?.id).toBe("u-2");
      expect(result.current.accessToken).toBeNull();
      expect(result.current.refreshToken).toBeNull();
      expect(travelDataLeft()).toEqual(NOTHING);

      await fromAnotherTab("toqui_access_token", "at-2");
      await fromAnotherTab("toqui_refresh_token", "rt-2");
      expect(result.current.accessToken).toBe("at-2");
      expect(result.current.refreshToken).toBe("rt-2");
    });

    it("takes up the same person's renewed tokens and keeps their travel data", async () => {
      const { result } = await start();

      await fromAnotherTab("toqui_user", JSON.stringify({ id: "u-1", email: "a@b", name: "A Renamed" }));
      await fromAnotherTab("toqui_access_token", "at-2");
      await fromAnotherTab("toqui_refresh_token", "rt-2");

      expect(result.current.user?.name).toBe("A Renamed");
      expect(result.current.accessToken).toBe("at-2");
      expect(travelDataLeft()).toEqual(EVERYTHING);
    });

    it("clears once for the next person, not again on later news of them", async () => {
      const { result } = await start();
      await fromAnotherTab("toqui_user", JSON.stringify({ id: "u-2", email: "c@d", name: "C" }));
      expect(travelDataLeft()).toEqual(NOTHING);
      signedInWithTravelData("u-2");

      await fromAnotherTab("toqui_user", JSON.stringify({ id: "u-2", email: "c@d", name: "C Renamed" }));

      expect(result.current.user?.name).toBe("C Renamed");
      expect(travelDataLeft()).toEqual(EVERYTHING);
    });

    it("a renewal answered after a sign-out there does not sign this tab back in", async () => {
      let answer!: (res: unknown) => void;
      mockRefreshToken.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
      const { result } = await start();
      let renewal!: Promise<string | null>;
      await act(async () => {
        renewal = result.current.refreshTokens();
      });
      await waitFor(() => expect(mockRefreshToken).toHaveBeenCalled());

      // The other tab's sign-out, as this tab's storage shows it afterwards.
      localStorage.removeItem("toqui_access_token");
      localStorage.removeItem("toqui_refresh_token");
      localStorage.removeItem("toqui_user");
      await fromAnotherTab("toqui_user", null);
      await act(async () => {
        answer({ accessToken: "at-2", refreshToken: "rt-2", user: { id: "u-1", email: "a@b", name: "A" } });
        expect(await renewal).toBeNull();
      });

      expect(result.current.accessToken).toBeNull();
      expect(result.current.user).toBeNull();
      expect(localStorage.getItem("toqui_refresh_token")).toBeNull();
    });

    it("treats the whole storage being cleared as a sign-out", async () => {
      const { result } = await start();
      await fromAnotherTab(null, null);
      expect(result.current.user).toBeNull();
      expect(result.current.accessToken).toBeNull();
      expect(travelDataLeft()).toEqual(NOTHING);
    });

    it("ignores other keys and other storage", async () => {
      const { result } = await start();
      await fromAnotherTab("toqui_theme", "light");
      await act(async () => {
        window.dispatchEvent(new StorageEvent("storage", { key: "toqui_user", newValue: null, storageArea: sessionStorage }));
      });
      expect(result.current.user?.id).toBe("u-1");
      expect(result.current.accessToken).toBe("at");
      expect(travelDataLeft()).toEqual(EVERYTHING);
    });
  });

  // ── setTokensManually ─────────────────────────────────────────────────

  it("setTokensManually updates state and persists to storage", async () => {
    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.setTokensManually("manual-at", "manual-rt");
    });

    expect(result.current.accessToken).toBe("manual-at");
    expect(result.current.refreshToken).toBe("manual-rt");
    expect(localStorage.getItem("toqui_access_token")).toBe("manual-at");
    expect(localStorage.getItem("toqui_refresh_token")).toBe("manual-rt");
  });

  // ── Context memoization ───────────────────────────────────────────────

  it("context value is referentially stable when nothing changes", async () => {
    const { result, rerender } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    const first = result.current;
    rerender();
    const second = result.current;

    // useMemo should keep the same reference since deps haven't changed
    expect(first.login).toBe(second.login);
    expect(first.logout).toBe(second.logout);
    expect(first.refreshTokens).toBe(second.refreshTokens);
  });

  // ── Email login / register ────────────────────────────────────────────

  it("loginWithEmail calls emailLogin RPC and persists tokens + user", async () => {
    mockEmailLogin.mockResolvedValueOnce({
      accessToken: "email-at",
      refreshToken: "email-rt",
      user: { id: "u-em", email: "x@y.com", name: "Xavier" },
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.loginWithEmail("x@y.com", "supersecret123");
    });

    expect(mockEmailLogin).toHaveBeenCalledWith({
      email: "x@y.com",
      password: "supersecret123",
    });
    expect(result.current.accessToken).toBe("email-at");
    expect(result.current.user).toEqual({
      id: "u-em",
      email: "x@y.com",
      name: "Xavier",
    });
    expect(localStorage.getItem("toqui_access_token")).toBe("email-at");
  });

  it("loginWithEmail propagates RPC errors to the caller", async () => {
    mockEmailLogin.mockRejectedValueOnce(new Error("unauthenticated"));

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await expect(
      act(async () => {
        await result.current.loginWithEmail("a@b.com", "wrong-password");
      }),
    ).rejects.toThrow("unauthenticated");

    expect(result.current.accessToken).toBeNull();
  });

  it("registerWithEmail calls emailRegister RPC and persists tokens + user", async () => {
    mockEmailRegister.mockResolvedValueOnce({
      accessToken: "reg-at",
      refreshToken: "reg-rt",
      user: { id: "u-new", email: "new@x.com", name: "Newt" },
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.registerWithEmail("new@x.com", "supersecret123", "Newt");
    });

    expect(mockEmailRegister).toHaveBeenCalledWith({
      email: "new@x.com",
      password: "supersecret123",
      name: "Newt",
    });
    expect(result.current.accessToken).toBe("reg-at");
    expect(result.current.user).toEqual({
      id: "u-new",
      email: "new@x.com",
      name: "Newt",
    });
    expect(localStorage.getItem("toqui_refresh_token")).toBe("reg-rt");
  });

  it("registerWithEmail propagates RPC errors to the caller", async () => {
    mockEmailRegister.mockRejectedValueOnce(new Error("already exists"));

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await expect(
      act(async () => {
        await result.current.registerWithEmail("dup@x.com", "supersecret123", "Dup");
      }),
    ).rejects.toThrow("already exists");

    expect(result.current.accessToken).toBeNull();
  });

  // ── Passkeys ──────────────────────────────────────────────────────────

  it("loginWithPasskey answers the server's challenge and persists the session", async () => {
    mockBeginPasskeyLogin.mockResolvedValueOnce({ ceremonyId: "c-1", optionsJson: "{\"challenge\":\"x\"}" });
    mockGetPasskey.mockResolvedValueOnce("{\"id\":\"cred\"}");
    mockFinishPasskeyLogin.mockResolvedValueOnce({
      accessToken: "pk-at",
      refreshToken: "pk-rt",
      user: { id: "u-pk", email: "pk@x.com", name: "Pk" },
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.loginWithPasskey();
    });

    expect(mockGetPasskey).toHaveBeenCalledWith("{\"challenge\":\"x\"}");
    expect(mockFinishPasskeyLogin).toHaveBeenCalledWith({ ceremonyId: "c-1", credentialJson: "{\"id\":\"cred\"}" });
    expect(result.current.accessToken).toBe("pk-at");
    expect(result.current.user).toEqual({ id: "u-pk", email: "pk@x.com", name: "Pk" });
    expect(localStorage.getItem("toqui_refresh_token")).toBe("pk-rt");
  });

  it("loginWithPasskey leaves the user signed out when the prompt is dismissed", async () => {
    mockBeginPasskeyLogin.mockResolvedValueOnce({ ceremonyId: "c-2", optionsJson: "{}" });
    mockGetPasskey.mockRejectedValueOnce(new Error("passkey cancelled"));

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await expect(
      act(async () => {
        await result.current.loginWithPasskey();
      }),
    ).rejects.toThrow("passkey cancelled");

    expect(mockFinishPasskeyLogin).not.toHaveBeenCalled();
    expect(result.current.accessToken).toBeNull();
  });

  it("registerWithPasskey creates the passkey for the new account and names it after the device", async () => {
    mockBeginPasskeySignup.mockResolvedValueOnce({ ceremonyId: "c-3", optionsJson: "{\"rp\":{}}" });
    mockCreatePasskey.mockResolvedValueOnce("{\"id\":\"new\"}");
    mockFinishPasskeySignup.mockResolvedValueOnce({
      accessToken: "su-at",
      refreshToken: "su-rt",
      user: { id: "u-su", email: "su@x.com", name: "Su" },
    });

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.registerWithPasskey("su@x.com", "Su");
    });

    expect(mockBeginPasskeySignup).toHaveBeenCalledWith({ email: "su@x.com", name: "Su" });
    expect(mockCreatePasskey).toHaveBeenCalledWith("{\"rp\":{}}");
    expect(mockFinishPasskeySignup).toHaveBeenCalledWith({
      ceremonyId: "c-3",
      credentialJson: "{\"id\":\"new\"}",
      passkeyName: "Chrome on Linux",
    });
    expect(result.current.accessToken).toBe("su-at");
  });

  it("registerWithPasskey marks a server refusal of the finished passkey as rejected, keeping the cause", async () => {
    const refusal = new Error("the passkey could not be verified");
    mockBeginPasskeySignup.mockResolvedValueOnce({ ceremonyId: "c-4", optionsJson: "{}" });
    mockCreatePasskey.mockResolvedValueOnce("{}");
    mockFinishPasskeySignup.mockRejectedValueOnce(refusal);

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    let caught: unknown;
    await act(async () => {
      await result.current.registerWithPasskey("su@x.com", "Su").catch((err: unknown) => {
        caught = err;
      });
    });

    expect(caught).toMatchObject({ name: "PasskeyError", reason: "rejected", cause: refusal });
    expect(result.current.accessToken).toBeNull();
  });

  it("registerWithPasskey passes a refusal of the name or email through untouched", async () => {
    const refusal = new Error("email already registered");
    mockBeginPasskeySignup.mockRejectedValueOnce(refusal);

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await expect(
      act(async () => {
        await result.current.registerWithPasskey("dup@x.com", "Dup");
      }),
    ).rejects.toBe(refusal);
    expect(mockCreatePasskey).not.toHaveBeenCalled();
  });

  // ── Login propagation error ───────────────────────────────────────────

  it("login propagates RPC errors to the caller", async () => {
    mockGoogleLogin.mockRejectedValueOnce(new Error("network down"));

    const { result } = renderHook(() => useAuth(), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await expect(
      act(async () => {
        await result.current.login("bad-code");
      }),
    ).rejects.toThrow("network down");

    // State should remain clean — no partial writes
    expect(result.current.accessToken).toBeNull();
    expect(localStorage.getItem("toqui_access_token")).toBeNull();
  });
});
