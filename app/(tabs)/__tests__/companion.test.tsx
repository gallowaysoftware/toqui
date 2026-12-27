import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";
import "@/lib/i18n";

const mockSend = vi.fn();
const mockUseChat = vi.fn();
const state: {
  params: { tripId?: string };
  trips: { id: string; title: string; startDate: string; endDate: string }[];
  location: { latitude: number; longitude: number } | null;
} = { params: {}, trips: [], location: null };

vi.mock("expo-router", () => ({ useLocalSearchParams: () => state.params }));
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
  useTrips: () => ({ trips: state.trips, isLoading: false }),
  useTrip: (id: string) => ({
    trip: state.trips.find((t) => t.id === id),
    isLoading: false,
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
const kyoto = { id: "kyoto", title: "Kyoto", startDate: day(-2), endDate: day(3) };
const lisbon = { id: "lisbon", title: "Lisbon", startDate: day(60), endDate: day(66) };

describe("CompanionScreen", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    state.params = {};
    state.trips = [lisbon, kyoto];
    state.location = null;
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
