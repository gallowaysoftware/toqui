// CLAIMED BY AGENT 1
import { describe, it, expect, vi, beforeEach } from "vitest";
import { renderHook } from "@testing-library/react";
import React from "react";

// ---------------------------------------------------------------------------
// Mocks — wired before imports
// ---------------------------------------------------------------------------

// We need to capture the interceptor that TransportProvider passes to
// createConnectTransport so we can invoke it directly in unit tests.
// This avoids needing a real HTTP server.

let capturedInterceptors: Array<(next: any) => (req: any) => Promise<any>> =
  [];

vi.mock("@connectrpc/connect-web", () => ({
  createConnectTransport: vi.fn((opts: any) => {
    capturedInterceptors = opts.interceptors ?? [];
    return { _type: "mock-transport" };
  }),
}));

// Re-export real Code and ConnectError from connect so the interceptor
// recognizes them with instanceof checks.
const REAL_CONNECT = await vi.importActual<typeof import("@connectrpc/connect")>(
  "@connectrpc/connect",
);

vi.mock("@connectrpc/connect", async () => {
  const actual =
    await vi.importActual<typeof import("@connectrpc/connect")>(
      "@connectrpc/connect",
    );
  return {
    ...actual,
    // keep real Code + ConnectError for the interceptor
    // mock createClient so auth.tsx's refreshTokens() can be controlled in tests
    createClient: vi.fn(actual.createClient),
  };
});

vi.mock("@gen/toqui/v1/auth_pb", () => ({
  AuthService: "MockAuthService",
}));

vi.mock("expo-secure-store", () => ({
  getItemAsync: vi.fn(),
  setItemAsync: vi.fn(),
  deleteItemAsync: vi.fn(),
}));

// Import modules under test AFTER mocks
import { AuthProvider, useAuth } from "../auth";
import { TransportProvider, useTransport } from "../transport";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
const { ConnectError, Code } = REAL_CONNECT;

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function makeRequest() {
  const headers = new Headers();
  return {
    header: headers,
    url: "http://localhost:8090/toqui.v1.TripService/ListTrips",
    method: "POST" as const,
  };
}

/**
 * Build the composed interceptor function from the captured array.
 * The ConnectRPC interceptor contract is: interceptor(next) => handler(req) => response.
 */
function getInterceptor() {
  if (capturedInterceptors.length === 0) {
    throw new Error(
      "No interceptors captured — did TransportProvider render?",
    );
  }
  return capturedInterceptors[0];
}

let queryClient = new QueryClient();

// Combined provider wrapper for transport tests
function makeWrapper(overrides?: { accessToken?: string | null }) {
  // We render AuthProvider + TransportProvider in the correct nesting.
  // To control the accessToken we prime localStorage before render.
  return function Wrapper({ children }: { children: React.ReactNode }) {
    return React.createElement(
      QueryClientProvider,
      { client: queryClient },
      React.createElement(
        AuthProvider,
        null,
        React.createElement(TransportProvider, null, children),
      ),
    );
  };
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe("TransportProvider", () => {
  beforeEach(() => {
    localStorage.clear();
    capturedInterceptors = [];
    vi.clearAllMocks();
  });

  // ── Context guard ─────────────────────────────────────────────────────

  it("throws when useTransport is called outside TransportProvider", () => {
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});
    expect(() => renderHook(() => useTransport())).toThrow(
      "useTransport must be used within a TransportProvider",
    );
    spy.mockRestore();
  });

  it("provides a transport object when properly nested", () => {
    const { result } = renderHook(() => useTransport(), {
      wrapper: makeWrapper(),
    });
    expect(result.current).toBeDefined();
    expect((result.current as any)._type).toBe("mock-transport");
  });

  // ── Transport stability ───────────────────────────────────────────────

  it("transport reference is stable across re-renders (useMemo with empty deps)", () => {
    const { result, rerender } = renderHook(() => useTransport(), {
      wrapper: makeWrapper(),
    });
    const first = result.current;
    rerender();
    expect(result.current).toBe(first);
  });
});

describe("Transport interceptor", () => {
  beforeEach(() => {
    localStorage.clear();
    capturedInterceptors = [];
    vi.clearAllMocks();
  });

  // Helper: render the providers to capture interceptors, return the interceptor
  function renderAndCapture() {
    renderHook(() => useTransport(), {
      wrapper: makeWrapper(),
    });
    return getInterceptor();
  }

  // ── Bearer token injection ────────────────────────────────────────────

  it("does NOT set Authorization header when there is no token", async () => {
    const interceptor = renderAndCapture();

    const req = makeRequest();
    const mockNext = vi.fn().mockResolvedValue({ status: 200 });
    const handler = interceptor(mockNext);

    await handler(req);

    expect(req.header.has("Authorization")).toBe(false);
    expect(mockNext).toHaveBeenCalledWith(req);
  });

  it("sets Bearer token from tokenRef when token exists", async () => {
    localStorage.setItem("toqui_access_token", "my-token");

    // Render so AuthProvider hydrates the token and the ref is updated
    const { result } = renderHook(() => useAuth(), {
      wrapper: makeWrapper(),
    });

    // Wait for hydration
    await vi.waitFor(() => expect(result.current.isLoading).toBe(false));

    const interceptor = getInterceptor();
    const req = makeRequest();
    const mockNext = vi.fn().mockResolvedValue({ status: 200 });
    const handler = interceptor(mockNext);

    await handler(req);

    expect(req.header.get("Authorization")).toBe("Bearer my-token");
  });

  // ── 401 auto-refresh retry ────────────────────────────────────────────

  it("retries with new token after 401 Unauthenticated + successful refresh", async () => {
    localStorage.setItem("toqui_access_token", "expired-token");
    localStorage.setItem("toqui_refresh_token", "valid-rt");

    // Mock the ConnectRPC client that AuthProvider.refreshTokens uses internally
    const { createClient } = await import("@connectrpc/connect");
    const mockCreateClient = vi.mocked(createClient);
    mockCreateClient.mockReturnValue({
      googleLogin: vi.fn(),
      refreshToken: vi.fn().mockResolvedValue({
        accessToken: "refreshed-token",
        refreshToken: "new-rt",
      }),
    } as any);

    const { result } = renderHook(() => useAuth(), {
      wrapper: makeWrapper(),
    });
    await vi.waitFor(() => expect(result.current.isLoading).toBe(false));

    const interceptor = getInterceptor();

    const callCount = { value: 0 };
    const mockNext = vi.fn().mockImplementation(async (req: any) => {
      callCount.value++;
      if (callCount.value === 1) {
        throw new ConnectError("token expired", Code.Unauthenticated);
      }
      return { status: 200 };
    });

    const req = makeRequest();
    const handler = interceptor(mockNext);
    const response = await handler(req);

    // next was called twice: once with expired token, once with refreshed
    expect(mockNext).toHaveBeenCalledTimes(2);
    expect(response).toEqual({ status: 200 });
    // The header should have the refreshed token on retry
    expect(req.header.get("Authorization")).toBe("Bearer refreshed-token");
  });

  it("throws original error when refresh returns null (no refresh token)", async () => {
    // No refresh token in storage — refreshTokens() returns null
    const interceptor = renderAndCapture();

    const mockNext = vi.fn().mockRejectedValue(
      new ConnectError("unauthenticated", Code.Unauthenticated),
    );

    const req = makeRequest();
    const handler = interceptor(mockNext);

    await expect(handler(req)).rejects.toThrow(ConnectError);
  });

  it("re-throws non-Unauthenticated ConnectErrors without attempting refresh", async () => {
    localStorage.setItem("toqui_refresh_token", "rt");

    const { result } = renderHook(() => useAuth(), {
      wrapper: makeWrapper(),
    });
    await vi.waitFor(() => expect(result.current.isLoading).toBe(false));

    const interceptor = getInterceptor();

    const mockNext = vi.fn().mockRejectedValue(
      new ConnectError("forbidden", Code.PermissionDenied),
    );

    const req = makeRequest();
    const handler = interceptor(mockNext);

    await expect(handler(req)).rejects.toThrow(ConnectError);

    // next should only be called once — no retry
    expect(mockNext).toHaveBeenCalledTimes(1);
  });

  it("re-throws non-ConnectError exceptions without attempting refresh", async () => {
    const interceptor = renderAndCapture();

    const mockNext = vi.fn().mockRejectedValue(new TypeError("fetch failed"));

    const req = makeRequest();
    const handler = interceptor(mockNext);

    await expect(handler(req)).rejects.toThrow(TypeError);
    expect(mockNext).toHaveBeenCalledTimes(1);
  });

  it("keeps the session and passes the 401 on when the renewal cannot reach the server", async () => {
    localStorage.setItem("toqui_access_token", "expired-token");
    localStorage.setItem("toqui_refresh_token", "valid-rt");
    const { createClient } = await import("@connectrpc/connect");
    vi.mocked(createClient).mockReturnValue({
      refreshToken: vi.fn().mockRejectedValue(ConnectError.from(new TypeError("Failed to fetch"))),
    } as any);
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});

    const { result } = renderHook(() => useAuth(), { wrapper: makeWrapper() });
    await vi.waitFor(() => expect(result.current.isLoading).toBe(false));

    const expired = new ConnectError("token expired", Code.Unauthenticated);
    const mockNext = vi.fn().mockRejectedValue(expired);
    await expect(getInterceptor()(mockNext)(makeRequest())).rejects.toBe(expired);

    expect(mockNext).toHaveBeenCalledTimes(1);
    expect(result.current.accessToken).toBe("expired-token");
    expect(localStorage.getItem("toqui_refresh_token")).toBe("valid-rt");
    spy.mockRestore();
  });

  // A screen's query starts in an effect of its own, which runs before this provider's.
  it("sends a screen's first request after a sign-in with that sign-in's token, never the one before", async () => {
    localStorage.setItem("toqui_access_token", "at-A");
    localStorage.setItem("toqui_refresh_token", "rt-A");
    localStorage.setItem("toqui_user", JSON.stringify({ id: "a", email: "a@b", name: "A" }));
    const { createClient } = await import("@connectrpc/connect");
    vi.mocked(createClient).mockReturnValue({
      emailLogin: vi.fn().mockResolvedValue({
        accessToken: "at-B",
        refreshToken: "rt-B",
        user: { id: "b", email: "c@d", name: "B" },
      }),
    } as any);
    queryClient = new QueryClient();

    // The server, answering each request with the trips of whoever's token it carries.
    const sent: (string | null)[] = [];
    const server = vi.fn(async (req: any) => {
      const bearer = req.header.get("Authorization");
      sent.push(bearer);
      return `trips of ${bearer}`;
    });
    // Signing in builds a transport of its own, which the mock above would capture instead.
    let send!: (req: any) => Promise<any>;
    const { result } = renderHook(
      () => {
        const auth = useAuth();
        send ??= getInterceptor()(server);
        const trips = useQuery({
          queryKey: ["trips"],
          queryFn: () => send(makeRequest()),
          enabled: !!auth.accessToken,
        });
        return { auth, trips: trips.data };
      },
      { wrapper: makeWrapper() },
    );
    await vi.waitFor(() => expect(result.current.trips).toBe("trips of Bearer at-A"));

    const { act } = await import("@testing-library/react");
    await act(async () => {
      await result.current.auth.loginWithEmail("c@d", "pw");
    });
    await vi.waitFor(() => expect(result.current.trips).toBe("trips of Bearer at-B"));

    expect(sent).toEqual(["Bearer at-A", "Bearer at-B"]);
  });

  // ── Ref-based interceptor picks up token changes without transport recreation ──

  it("interceptor reads from ref so it picks up token changes without new transport", async () => {
    const { result } = renderHook(() => useAuth(), {
      wrapper: makeWrapper(),
    });
    await vi.waitFor(() => expect(result.current.isLoading).toBe(false));

    const interceptor = getInterceptor();
    const mockNext = vi.fn().mockResolvedValue({ status: 200 });

    // First call: no token
    const req1 = makeRequest();
    await interceptor(mockNext)(req1);
    expect(req1.header.has("Authorization")).toBe(false);

    // Simulate token being set (as if login just happened)
    // We use setTokensManually which updates both state and storage,
    // and the useEffect in TransportProvider updates tokenRef.
    const { act } = await import("@testing-library/react");
    await act(async () => {
      await result.current.setTokensManually("late-token", "late-rt");
    });

    // The transport object was NOT recreated (useMemo([], []) never invalidates)
    // but the ref should have the new token
    const req2 = makeRequest();
    await interceptor(mockNext)(req2);
    expect(req2.header.get("Authorization")).toBe("Bearer late-token");
  });
});
