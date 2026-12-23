import { describe, it, expect, vi, beforeEach } from "vitest";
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

let mockUser: { id: string } | null = { id: "me" };
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ user: mockUser }),
}));

let mockIsConnected = true;
vi.mock("@/lib/hooks/useNetworkStatus", () => ({
  useNetworkStatus: () => ({
    isConnected: mockIsConnected,
    isInternetReachable: mockIsConnected,
  }),
}));

import { useOfflineTrip } from "../useOfflineTrip";

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

const save = (savedBy: string | undefined) =>
  localStorage.setItem(
    "toqui_offline_bundle_trip-1",
    JSON.stringify({
      savedBy,
      trip: { id: "trip-1", title: "Cached Trip", start_date: "2024-06-01" },
      itinerary: [{ day_number: 1, items: [{ id: "item-1", title: "Visit Beach" }] }],
      bookings: [{ id: "b-1", type: "hotel", title: "Hotel Booking", confirmation_code: "ABC123" }],
      chat_messages: [{ id: "m-1", role: "assistant", content: "Welcome to your trip!" }],
    }),
  );

const read = async (tripId: string | undefined = "trip-1") => {
  const hook = renderHook(() => useOfflineTrip(tripId));
  await waitFor(() => {
    expect(hook.result.current.isLoadingCache).toBe(false);
  });
  return hook;
};

beforeEach(() => {
  mockIsConnected = true;
  mockUser = { id: "me" };
  localStorage.clear();
});

describe("useOfflineTrip", () => {
  it("has no saved copy when the device holds none", async () => {
    const { result } = await read();
    expect(result.current.saved).toBeNull();
  });

  it("reads the copy this person saved, in the shapes the screens use", async () => {
    save("me");
    const { result } = await read();
    expect(result.current.saved?.trip.title).toBe("Cached Trip");
    expect(result.current.saved?.trip.startDate).toBe("2024-06-01");
    expect(result.current.saved?.itinerary.days[0].items[0].title).toBe("Visit Beach");
    expect(result.current.saved?.bookings[0].confirmationCode).toBe("ABC123");
    expect(result.current.saved?.messages[0].content).toBe("Welcome to your trip!");
  });

  it.each([
    ["someone else", "them"],
    ["nobody on record", undefined],
  ])("has no saved copy when it was saved by %s", async (_, savedBy) => {
    save(savedBy);
    const { result } = await read();
    expect(result.current.saved).toBeNull();
  });

  it("goes by who saved the copy, not by the record kept beside it", async () => {
    save("them");
    localStorage.setItem(
      "toqui_offline_sync_meta_trip-1",
      JSON.stringify({ lastSyncedAt: "x", lastModified: "y", savedBy: "me" }),
    );
    const { result } = await read();
    expect(result.current.saved).toBeNull();
  });

  it("lets go of the copy when its saver is no longer the one signed in", async () => {
    save("me");
    const { result, rerender } = await read();
    expect(result.current.saved).not.toBeNull();

    mockUser = { id: "them" };
    rerender();
    expect(result.current.saved).toBeNull();

    mockUser = null;
    rerender();
    expect(result.current.saved).toBeNull();
  });

  it("reports isOffline based on network status", async () => {
    mockIsConnected = false;
    const { result } = await read();
    expect(result.current.isOffline).toBe(true);
  });

  it("reports online when connected", async () => {
    const { result } = await read();
    expect(result.current.isOffline).toBe(false);
  });

  it("has no saved copy when tripId is undefined", async () => {
    const { result } = await read(undefined);
    expect(result.current.saved).toBeNull();
  });

  it("loads lastSyncedAt from sync metadata", async () => {
    localStorage.setItem(
      "toqui_offline_sync_meta_trip-1",
      JSON.stringify({
        lastSyncedAt: "2024-06-01T15:00:00Z",
        lastModified: "2024-06-01T12:00:00Z",
      }),
    );
    const { result } = await read();
    expect(result.current.lastSyncedAt).toBe("2024-06-01T15:00:00Z");
  });
});
