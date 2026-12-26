import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";

// ---------------------------------------------------------------------------
// Mocks
// ---------------------------------------------------------------------------

vi.mock("react-native", async () => {
  const actual = await vi.importActual<typeof import("react-native")>("react-native");
  return {
    ...actual,
    Platform: { OS: "web" },
  };
});

vi.mock("@react-native-async-storage/async-storage", () => ({
  default: {
    getItem: vi.fn(),
    setItem: vi.fn(),
    removeItem: vi.fn(),
  },
}));

const mockAccessToken = "test-token";
let mockUser: { id: string } | null = { id: "me" };
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ accessToken: mockAccessToken, user: mockUser }),
}));

let mockIsConnected = true;
vi.mock("@/lib/hooks/useNetworkStatus", () => ({
  useNetworkStatus: () => ({
    isConnected: mockIsConnected,
    isInternetReachable: mockIsConnected,
  }),
}));

vi.mock("@/lib/config", () => ({
  getConfig: () => ({ apiUrl: "http://localhost:8090" }),
}));

const mockFetch = vi.fn();
vi.mock("@/lib/authFetch", () => ({
  authFetch: (...args: unknown[]) => mockFetch(...args),
}));

import { useOfflineSync } from "../useOfflineSync";
import { offlineStorage } from "../offlineStorage";

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

beforeEach(() => {
  mockIsConnected = true;
  mockUser = { id: "me" };
  localStorage.clear();
  mockFetch.mockReset();
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe("useOfflineSync", () => {
  it("does not sync when offline", () => {
    mockIsConnected = false;

    renderHook(() => useOfflineSync("trip-1"));

    expect(mockFetch).not.toHaveBeenCalled();
  });

  it("does not sync when tripId is undefined", () => {
    renderHook(() => useOfflineSync(undefined));

    expect(mockFetch).not.toHaveBeenCalled();
  });

  it("gracefully handles 404 when endpoint does not exist", async () => {
    mockFetch.mockResolvedValue({
      ok: false,
      status: 404,
      text: () => Promise.resolve("404 page not found"),
    });

    const { result } = renderHook(() => useOfflineSync("trip-1"));

    await waitFor(() => {
      // Fetch was called, and no error is set for 404
      expect(mockFetch).toHaveBeenCalled();
    });

    await waitFor(() => {
      expect(result.current.isSyncing).toBe(false);
    });

    expect(result.current.syncError).toBeNull();
  });

  it.each([
    ["deletes the copy of someone who is off the trip", "me", "trip not found\n", false],
    ["leaves a copy that someone else saved", "someone-else", "trip not found\n", true],
    ["leaves the copy when a proxy says 404", "me", "<html>404 Not Found</html>", true],
  ])("%s", async (_name, savedBy, body, kept) => {
    localStorage.setItem("toqui_offline_bundle_trip-1", JSON.stringify({ savedBy }));
    localStorage.setItem("toqui_offline_sync_meta_trip-1", JSON.stringify({ lastSyncedAt: "2027-01-01T00:00:00Z", lastModified: "" }));
    mockFetch.mockResolvedValue({ ok: false, status: 404, text: () => Promise.resolve(body) });

    const { result } = renderHook(() => useOfflineSync("trip-1"));
    await waitFor(() => expect(mockFetch).toHaveBeenCalled());
    await waitFor(() => expect(result.current.isSyncing).toBe(false));

    expect(localStorage.getItem("toqui_offline_bundle_trip-1") !== null).toBe(kept);
    expect(localStorage.getItem("toqui_offline_sync_meta_trip-1") !== null).toBe(kept);
  });

  it("stores bundle and updates lastSyncedAt on successful sync", async () => {
    const bundle = {
      trip: { id: "t1", title: "Test Trip", description: "", startDate: "", endDate: "", status: 1 },
      itinerary: null,
      bookings: [],
      messages: [],
      lastModified: "2024-06-01T12:00:00Z",
    };

    mockFetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve(bundle),
    });

    const { result } = renderHook(() => useOfflineSync("trip-1"));

    await waitFor(() => {
      expect(result.current.lastSyncedAt).not.toBeNull();
    });

    // Should have stored the bundle
    const stored = localStorage.getItem("toqui_offline_bundle_trip-1");
    expect(stored).not.toBeNull();
    const parsed = JSON.parse(stored!);
    expect(parsed.trip.title).toBe("Test Trip");
    expect(parsed.savedBy).toBe("me");
    expect(mockFetch.mock.calls[0][2]).toEqual({ cache: "no-store" });
  });

  const requested = () => new URL(mockFetch.mock.calls[0][0] as string);
  const copy = () => JSON.parse(localStorage.getItem("toqui_offline_bundle_trip-1")!);
  const leaveCopy = (savedBy?: string) => {
    localStorage.setItem("toqui_offline_bundle_trip-1", JSON.stringify({ old: true, savedBy }));
    localStorage.setItem(
      "toqui_offline_sync_meta_trip-1",
      JSON.stringify({ lastSyncedAt: "x", lastModified: "2024-06-01T12:00:00Z" }),
    );
  };
  // A server could not name the saver even if it sent the field.
  const answerWithBundle = () =>
    mockFetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({ fresh: true, savedBy: "the-server" }),
    });

  it("asks only for changes when the saved copy is this person's", async () => {
    leaveCopy("me");
    answerWithBundle();
    renderHook(() => useOfflineSync("trip-1"));
    await waitFor(() => expect(mockFetch).toHaveBeenCalled());
    expect(requested().searchParams.get("last_modified")).toBe("2024-06-01T12:00:00Z");
  });

  it.each([
    ["someone else's", "them"],
    ["nobody's on record", undefined],
  ])("fetches the whole bundle over a saved copy that is %s, and takes it over", async (_, savedBy) => {
    leaveCopy(savedBy);
    answerWithBundle();
    renderHook(() => useOfflineSync("trip-1"));
    await waitFor(() => expect(copy().fresh).toBe(true));
    expect(requested().searchParams.has("last_modified")).toBe(false);
    expect(copy()).toEqual({ fresh: true, savedBy: "me" });
  });

  it("leaves the copy and whose it is alone when the server says nothing changed", async () => {
    leaveCopy("them");
    mockFetch.mockResolvedValue({ ok: false, status: 304 });
    const { result } = renderHook(() => useOfflineSync("trip-1"));
    await waitFor(() => expect(result.current.lastSyncedAt).not.toBeNull());
    expect(copy()).toEqual({ old: true, savedBy: "them" });
  });

  it("does not treat an unrecorded copy as its own when the session has no person", async () => {
    mockUser = null;
    leaveCopy(undefined);
    answerWithBundle();
    renderHook(() => useOfflineSync("trip-1"));
    await waitFor(() => expect(copy().fresh).toBe(true));
    expect(requested().searchParams.has("last_modified")).toBe(false);
    expect(copy()).toEqual({ fresh: true });
  });

  describe("when the device is cleared mid-sync", () => {
    let answer!: (res: unknown) => void;
    const start = async () => {
      mockFetch.mockReturnValue(new Promise((resolve) => (answer = resolve)));
      const hook = renderHook(() => useOfflineSync("trip-1"));
      await waitFor(() => expect(mockFetch).toHaveBeenCalled());
      return hook;
    };
    const expectNothingSaved = async ({ result }: Awaited<ReturnType<typeof start>>) => {
      await waitFor(() => expect(result.current.isSyncing).toBe(false));
      expect(Object.keys(localStorage)).toEqual([]);
      expect(result.current.lastSyncedAt).toBeNull();
    };

    it("saves nothing of a bundle still being read", async () => {
      let body!: (bundle: unknown) => void;
      const json = vi.fn(() => new Promise((resolve) => (body = resolve)));
      const hook = await start();
      answer({ ok: true, status: 200, json });
      await waitFor(() => expect(json).toHaveBeenCalled());

      await offlineStorage.clear();
      body({ fresh: true });

      await expectNothingSaved(hook);
    });

    it("records no sync for an answer of no change still on its way", async () => {
      const hook = await start();

      await offlineStorage.clear();
      answer({ ok: false, status: 304 });

      await expectNothingSaved(hook);
    });
  });

  it("sets syncError on fetch failure", async () => {
    mockFetch.mockRejectedValue(new Error("Network error"));

    const { result } = renderHook(() => useOfflineSync("trip-1"));

    await waitFor(() => {
      expect(result.current.syncError).toBe("Network error");
    });
  });

  it("provides a syncNow function", async () => {
    mockFetch.mockResolvedValue({
      ok: true,
      status: 200,
      json: () => Promise.resolve({
        trip: { id: "t1", title: "Manual", description: "", startDate: "", endDate: "", status: 1 },
        itinerary: null,
        bookings: [],
        messages: [],
        lastModified: "2024-06-01T12:00:00Z",
      }),
    });

    const { result } = renderHook(() => useOfflineSync("trip-1"));

    await waitFor(() => {
      expect(result.current.lastSyncedAt).not.toBeNull();
    });

    expect(typeof result.current.syncNow).toBe("function");
  });

  it("handles 304 not modified response", async () => {
    // First call returns a bundle, second returns 304
    mockFetch
      .mockResolvedValueOnce({
        ok: true,
        status: 200,
        json: () => Promise.resolve({
          trip: { id: "t1", title: "Test", description: "", startDate: "", endDate: "", status: 1 },
          itinerary: null,
          bookings: [],
          messages: [],
          lastModified: "2024-06-01T12:00:00Z",
        }),
      })
      .mockResolvedValueOnce({
        ok: false,
        status: 304,
      });

    const { result } = renderHook(() => useOfflineSync("trip-1"));

    await waitFor(() => {
      expect(result.current.lastSyncedAt).not.toBeNull();
    });

    // Second sync (manual)
    await result.current.syncNow();

    // Should still have lastSyncedAt set
    expect(result.current.lastSyncedAt).not.toBeNull();
    expect(result.current.syncError).toBeNull();
  });
});
