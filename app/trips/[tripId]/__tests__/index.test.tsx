import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { create } from "@bufbuild/protobuf";
import {
  BookingSchema,
  BookingType,
  FlightDetailsSchema,
  FlightLegSchema,
} from "@gen/toqui/v1/booking_pb";
import {
  ItineraryDaySchema,
  ItineraryItemSchema,
  ItinerarySchema,
  TripSchema,
  TripStatus,
} from "@gen/toqui/v1/trip_pb";
import "@/lib/i18n";

const router = {
  push: vi.fn(),
  replace: vi.fn(),
  back: vi.fn(),
  canGoBack: vi.fn(() => true),
};
const invalidateQueries = vi.fn();

const mexico = create(TripSchema, {
  id: "t1",
  title: "Mexico",
  status: TripStatus.PLANNING,
  startDate: "2027-03-20",
  endDate: "2027-03-28",
});
const flightOut = create(BookingSchema, {
  id: "b1",
  type: BookingType.FLIGHT,
  numGuests: 2,
  bookingDetails: {
    case: "flightDetails",
    value: create(FlightDetailsSchema, {
      legs: [
        create(FlightLegSchema, {
          flightNumber: "AC 991",
          departureAirport: "YYG",
          arrivalAirport: "MEX",
          departureTime: "2027-03-20T05:00:00",
          arrivalTime: "2027-03-20T13:25:00",
        }),
      ],
    }),
  },
});
const plan = create(ItinerarySchema, {
  days: [
    create(ItineraryDaySchema, {
      dayNumber: 1,
      summary: "Day 1",
      items: [
        create(ItineraryItemSchema, {
          id: "i1",
          type: "flight",
          title: "Air Canada to Mexico City",
        }),
      ],
    }),
  ],
});
const nothingPlanned = create(ItinerarySchema, { days: [] });

const state = {
  wide: false,
  trip: mexico as typeof mexico | undefined,
  tripError: null as Error | null,
  itinerary: plan as typeof plan | undefined,
  itineraryLoading: false,
  bookings: [flightOut],
  bookingsRead: true,
  membersLoading: false,
};

vi.mock("expo-router", () => ({
  Stack: { Screen: () => null },
  useRouter: () => router,
  useLocalSearchParams: () => ({ tripId: "t1" }),
}));
vi.mock("react-native-safe-area-context", () => ({
  useSafeAreaInsets: () => ({ top: 0, bottom: 0, left: 0, right: 0 }),
}));
vi.mock("@react-native-async-storage/async-storage", () => ({
  default: {
    getItem: () => Promise.resolve("true"),
    setItem: () => Promise.resolve(),
  },
}));
vi.mock("@tanstack/react-query", () => ({
  useQueryClient: () => ({ invalidateQueries }),
}));
vi.mock("lucide-react-native", () => {
  const Icon = () => null;
  const names = [
    "AlertCircle",
    "CalendarDays",
    "Camera",
    "CheckCircle",
    "ChevronLeft",
    "ChevronRight",
    "FileText",
    "Hotel",
    "MapPin",
    "MessageCircle",
    "Navigation",
    "Plane",
    "Play",
    "RefreshCw",
    "Send",
    "Settings",
    "Share2",
    "Sparkles",
    "Ticket",
    "Users",
    "Utensils",
  ];
  return Object.fromEntries(names.map((name) => [name, Icon]));
});
vi.mock("@/lib/hooks/useIsWide", () => ({ useIsWide: () => state.wide }));
vi.mock("@/lib/hooks/useTrips", () => ({
  useTrip: () => ({
    trip: state.trip,
    isLoading: false,
    error: state.tripError,
  }),
  useUpdateTrip: () => ({ mutate: vi.fn(), isPending: false }),
}));
vi.mock("@/lib/hooks/useItinerary", () => ({
  useItinerary: () => ({
    itinerary: state.itinerary,
    isLoading: state.itineraryLoading,
    coveredDays: 0,
  }),
}));
vi.mock("@/lib/hooks/useBookings", () => ({
  useBookings: () => ({
    bookings: state.bookingsRead ? state.bookings : [],
    hasData: state.bookingsRead,
    isLoading: false,
    error: null,
  }),
}));
vi.mock("@/lib/hooks/useCollaborators", () => ({
  useCollaborators: () => ({
    collaborators: [],
    isLoading: state.membersLoading,
    isError: false,
  }),
}));
vi.mock("@/lib/hooks/useWeather", () => ({
  useWeather: () => ({ weather: null, isClimate: false }),
}));
vi.mock("@/lib/hooks/useDestinationGuide", () => ({
  useDestinationGuide: () => ({ guide: null }),
}));
vi.mock("@/lib/offline", () => ({
  useOfflineTrip: () => ({
    isOffline: false,
    bundle: null,
    hasCachedData: false,
  }),
  useOfflineSync: () => ({ lastSyncedAt: null }),
}));
vi.mock("@/lib/auth", () => ({ useAuth: () => ({ accessToken: "token" }) }));
vi.mock("@/lib/authFetch", () => ({ authFetch: vi.fn() }));
vi.mock("@/lib/export/pdf-export", () => ({ exportItineraryPDF: vi.fn() }));
vi.mock("@/lib/export/calendar-export", () => ({
  exportItineraryICal: vi.fn(),
}));
vi.mock("@/components/map/ItineraryMap", () => ({ ItineraryMap: () => null }));
vi.mock("@/components/weather/WeatherCard", () => ({
  WeatherCard: () => null,
}));
vi.mock("@/components/share/ShareNudgeBanner", () => ({
  ShareNudgeBanner: () => null,
}));

import TripDetailScreen from "@/app/trips/[tripId]/index";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date(2026, 11, 21, 12));
  vi.clearAllMocks();
  router.canGoBack.mockReturnValue(true);
  Object.assign(state, {
    wide: false,
    trip: mexico,
    tripError: null,
    itinerary: plan,
    itineraryLoading: false,
    bookings: [flightOut],
    bookingsRead: true,
    membersLoading: false,
  });
});
afterEach(() => {
  vi.useRealTimers();
});

const show = () => render(createElement(TripDetailScreen));

describe("trip page", () => {
  it("heads the page with the trip, its dates, length, head count and countdown", () => {
    show();
    expect(
      screen.getByRole("heading", { level: 1, name: "Mexico" }),
    ).toBeTruthy();
    expect(screen.getByText(/2027 · 9 days · 2 travellers$/)).toBeTruthy();
    expect(screen.getByText("89 days to go")).toBeTruthy();
  });

  it("shows the route and the plan, with a slot for the days still open", () => {
    show();
    expect(screen.getByLabelText(/^Route: YYG .*, MEX /)).toBeTruthy();
    expect(screen.getByText("Air Canada to Mexico City")).toBeTruthy();
    expect(screen.getByText("8 open days")).toBeTruthy();
    expect(screen.queryByTestId("empty-trip-cta")).toBeNull();
  });

  it("opens the chat asking about the open days", () => {
    show();
    fireEvent.click(
      screen.getByRole("button", { name: /^Ask for ideas for / }),
    );
    expect(router.push).toHaveBeenCalledWith({
      pathname: "/trips/t1/chat",
      params: { suggestedPrompt: "Suggest things to do on days 2 to 9." },
    });
  });

  it("links to the chat, the bookings with their count, the members and the settings", () => {
    show();
    fireEvent.click(screen.getByRole("button", { name: "Plan in chat" }));
    fireEvent.click(screen.getByRole("button", { name: "Bookings (1)" }));
    fireEvent.click(screen.getByRole("button", { name: "Members" }));
    fireEvent.click(screen.getByRole("button", { name: "Settings" }));
    expect(router.push.mock.calls.map(([to]) => to)).toEqual([
      "/trips/t1/chat",
      "/trips/t1/bookings",
      "/trips/t1/members",
      "/trips/t1/settings",
    ]);
  });

  it("invites planning when nothing is planned, and no open-day slots", () => {
    state.itinerary = nothingPlanned;
    show();
    expect(screen.getByTestId("empty-trip-cta")).toBeTruthy();
    expect(screen.queryByTestId("open-days")).toBeNull();
    fireEvent.click(screen.getByTestId("suggestion-chip-findFlights"));
    expect(router.push).toHaveBeenCalledWith({
      pathname: "/trips/t1/chat",
      params: { suggestedPrompt: "Find flights" },
    });
  });

  it("says so when the plan could not be read, and neither invites planning nor claims open days", () => {
    state.itinerary = undefined;
    show();
    expect(
      screen.getByText("The plan for this trip could not be loaded."),
    ).toBeTruthy();
    expect(screen.queryByTestId("empty-trip-cta")).toBeNull();
    expect(screen.queryByTestId("open-days")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Try Again" }));
    expect(invalidateQueries).toHaveBeenCalledWith({
      queryKey: ["itinerary", "t1"],
    });
  });

  it("waits for the plan without guessing at it", () => {
    state.itinerary = undefined;
    state.itineraryLoading = true;
    show();
    expect(
      screen.queryByText("The plan for this trip could not be loaded."),
    ).toBeNull();
    expect(screen.queryByTestId("empty-trip-cta")).toBeNull();
    expect(screen.queryByTestId("open-days")).toBeNull();
  });

  it("gives no booking count or head count until the bookings are read", () => {
    state.bookingsRead = false;
    show();
    expect(screen.getByRole("button", { name: "Bookings" })).toBeTruthy();
    expect(screen.getByText(/2027 · 9 days$/)).toBeTruthy();
  });

  it("holds the head count back while the members are loading", () => {
    state.membersLoading = true;
    show();
    expect(screen.getByText(/2027 · 9 days$/)).toBeTruthy();
  });

  it("counts the days once the trip is under way", () => {
    vi.setSystemTime(new Date(2027, 2, 22, 12));
    show();
    expect(screen.getByText("Day 3 of 9")).toBeTruthy();
  });

  it("lists what has no day yet under its own heading, and no empty day list for an undated trip", () => {
    state.trip = create(TripSchema, {
      id: "t1",
      title: "Someday",
      status: TripStatus.PLANNING,
    });
    state.itinerary = create(ItinerarySchema, {
      days: [
        create(ItineraryDaySchema, {
          dayNumber: 0,
          summary: "Unscheduled",
          items: [
            create(ItineraryItemSchema, {
              id: "u1",
              type: "activity",
              title: "Cooking class",
            }),
          ],
        }),
      ],
    });
    show();
    expect(
      screen.getByRole("heading", { level: 2, name: "Not on a day yet" }),
    ).toBeTruthy();
    expect(screen.getByText("Cooking class")).toBeTruthy();
    expect(
      screen.queryByRole("heading", { level: 2, name: "Day by day" }),
    ).toBeNull();
    expect(screen.getByText(/^No dates yet/)).toBeTruthy();
  });

  it("shows the way back as a crumb on a wide screen and a button on a phone", () => {
    state.wide = true;
    const wide = show();
    fireEvent.click(screen.getByRole("link", { name: "Trips" }));
    expect(router.replace).toHaveBeenCalledWith("/");
    expect(screen.queryByTestId("trip-back")).toBeNull();
    wide.unmount();

    state.wide = false;
    show();
    fireEvent.click(screen.getByTestId("trip-back"));
    expect(router.back).toHaveBeenCalledTimes(1);
  });

  it("goes to the trips list when there is no page to go back to", () => {
    router.canGoBack.mockReturnValue(false);
    show();
    fireEvent.click(screen.getByTestId("trip-back"));
    expect(router.replace).toHaveBeenCalledWith("/");
    expect(router.back).not.toHaveBeenCalled();
  });

  it("offers a retry when the trip itself cannot be loaded", () => {
    state.trip = undefined;
    state.tripError = new Error("offline");
    show();
    expect(screen.getByText("Couldn't load this trip")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Try Again" }));
    expect(invalidateQueries).toHaveBeenCalledWith({
      queryKey: ["trip", "t1"],
    });
  });
});
