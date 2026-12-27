import { describe, it, expect, vi, beforeEach } from "vitest";
import { act, render, screen, fireEvent } from "@testing-library/react";
import { Code, ConnectError } from "@connectrpc/connect";
import "@/lib/i18n";

const mockSend = vi.fn();
const mockUseChat = vi.fn();
const mockRefetch = vi.fn();
const mockRefreshHistory = vi.fn();
const state: {
  params: { tripId?: string };
  trips: { id: string; title: string; startDate: string; endDate: string }[];
  location: { latitude: number; longitude: number } | null;
  listFailed: boolean;
  offline: boolean;
  tripError: Error | null;
} = {
  params: {},
  trips: [],
  location: null,
  listFailed: false,
  offline: false,
  tripError: null,
};

let focus = () => {};
vi.mock("expo-router", async () => {
  const { useEffect } = await import("react");
  return {
    useLocalSearchParams: () => state.params,
    useFocusEffect: (effect: () => void) => {
      focus = effect;
      useEffect(effect, [effect]);
    },
  };
});
vi.mock("lucide-react-native", () => ({
  MapPin: () => null,
  Utensils: () => null,
  Compass: () => null,
  Globe: () => null,
  Navigation: () => null,
}));
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ accessToken: "token-1", isLoading: false }),
}));
vi.mock("@/lib/hooks/useTrips", () => ({
  useTrips: () => ({
    trips: state.trips,
    isLoading: false,
    isError: state.listFailed,
    isPending: state.offline,
    refetch: mockRefetch,
  }),
  useTrip: (id: string) => ({
    trip:
      state.tripError || state.offline
        ? undefined
        : state.trips.find((t) => t.id === id),
    isLoading: false,
    error: id ? state.tripError : null,
    refetch: mockRefetch,
  }),
}));
vi.mock("@/lib/hooks/useLocation", () => ({
  useLocation: () => ({
    location: state.location,
    isTracking: !!state.location,
    permissionState: "granted",
    startTracking: vi.fn(),
    stopTracking: vi.fn(),
  }),
}));
vi.mock("@/lib/hooks/useChat", () => ({
  useChat: (...args: unknown[]) => {
    mockUseChat(...args);
    return {
      messages: [],
      isStreaming: false,
      toolActivity: null,
      sendMessage: mockSend,
      abortStream: vi.fn(),
      refreshHistory: mockRefreshHistory,
    };
  },
}));
vi.mock("react-native-markdown-display", () => ({ default: () => null }));
vi.mock("@/components/chat/ChatInput", () => ({ ChatInput: () => null }));
vi.mock("@/components/LocationPermission", () => ({
  LocationPermission: () => null,
}));
vi.mock("@/components/feedback/FeedbackModal", () => ({ default: () => null }));

import CompanionScreen from "../companion";

const day = (offset: number) => {
  const d = new Date();
  d.setDate(d.getDate() + offset);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
};
const kyoto = {
  id: "kyoto",
  title: "Kyoto",
  startDate: day(-2),
  endDate: day(3),
};
const lisbon = {
  id: "lisbon",
  title: "Lisbon",
  startDate: day(60),
  endDate: day(66),
};

describe("CompanionScreen", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    state.params = {};
    state.trips = [lisbon, kyoto];
    state.location = null;
    state.listFailed = false;
    state.offline = false;
    state.tripError = null;
    vi.useRealTimers();
  });

  it("is about the trip under way", () => {
    render(<CompanionScreen />);
    expect(mockUseChat).toHaveBeenLastCalledWith("kyoto", "companion");
    expect(screen.getByText("About your trip: Kyoto")).toBeTruthy();
  });

  it("is about the trip it was opened from", () => {
    state.params = { tripId: "lisbon" };
    render(<CompanionScreen />);
    expect(mockUseChat).toHaveBeenLastCalledWith("lisbon", "companion");
  });

  it("says so where no trip is under way, and offers no next activity", () => {
    state.trips = [lisbon];
    state.location = { latitude: 35.0037, longitude: 135.7788 };
    render(<CompanionScreen />);
    expect(mockUseChat).toHaveBeenLastCalledWith(undefined, "companion");
    expect(screen.getByText(/No trip is under way/)).toBeTruthy();
    expect(screen.queryByText("Navigate to next activity")).toBeNull();
  });

  it("does not take a failed load for no trip, or for another one", () => {
    state.trips = [];
    state.listFailed = true;
    const { unmount } = render(<CompanionScreen />);
    expect(screen.queryByText(/No trip is under way/)).toBeNull();
    fireEvent.click(screen.getByText("Try Again"));
    expect(mockRefetch).toHaveBeenCalled();
    unmount();

    state.trips = [lisbon, kyoto];
    state.listFailed = false;
    state.params = { tripId: "lisbon" };
    state.tripError = new ConnectError("down", Code.Unavailable);
    render(<CompanionScreen />);
    expect(mockUseChat).not.toHaveBeenCalledWith("kyoto", "companion");
    expect(screen.getByText("Try Again")).toBeTruthy();
  });

  it("does not say that there is no trip while offline", () => {
    state.trips = [];
    state.offline = true;
    const { unmount } = render(<CompanionScreen />);
    expect(screen.queryByText(/No trip is under way/)).toBeNull();
    expect(screen.getByText("Try Again")).toBeTruthy();
    unmount();
    state.params = { tripId: "lisbon" };
    render(<CompanionScreen />);
    expect(screen.getByText("Try Again")).toBeTruthy();
  });

  it("goes to the trip under way when the one it was opened from is gone", () => {
    state.params = { tripId: "deleted" };
    state.tripError = new ConnectError("gone", Code.NotFound);
    render(<CompanionScreen />);
    expect(mockUseChat).toHaveBeenLastCalledWith("kyoto", "companion");
  });

  it("keeps its trip past midnight, until it is opened again", () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date(2026, 11, 31, 23, 59, 50));
    state.trips = [
      { ...kyoto, startDate: "2026-12-25", endDate: "2026-12-31" },
    ];
    const { rerender } = render(<CompanionScreen />);
    vi.setSystemTime(new Date(2027, 0, 1, 0, 0, 5));
    rerender(<CompanionScreen />);
    expect(mockUseChat).toHaveBeenLastCalledWith("kyoto", "companion");
    act(() => focus());
    expect(mockUseChat).toHaveBeenLastCalledWith(undefined, "companion");
  });

  it("reads the conversation again when it is come back to", () => {
    render(<CompanionScreen />);
    expect(mockRefreshHistory).not.toHaveBeenCalled();
    act(() => focus());
    expect(mockRefreshHistory).toHaveBeenCalledTimes(1);
  });

  it("sends the location beside the message, not in it", () => {
    state.location = { latitude: 35.0037, longitude: 135.7788 };
    render(<CompanionScreen />);
    fireEvent.click(screen.getByText("What's nearby?"));
    expect(mockSend).toHaveBeenCalledWith(
      "What's nearby?",
      undefined,
      state.location,
    );
  });
});
