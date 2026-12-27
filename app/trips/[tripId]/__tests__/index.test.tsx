import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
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
  userId: "owner-1",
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
  twoColumn: false,
  trip: mexico as typeof mexico | undefined,
  tripError: null as Error | null,
  tripLoading: false,
  itinerary: plan as typeof plan | undefined,
  itineraryLoading: false,
  bookings: [flightOut],
  bookingsRead: true,
  bookingsLoading: false,
  placesOnMap: 0,
  membersLoading: false,
  membersHidden: false,
  offline: false,
  stored: null as unknown,
  userId: "owner-1",
  sharing: undefined as { link: string | null } | undefined,
  isSharing: false,
  nudgeDismissed: true,
};
const share = vi.fn((_tripId: string, _title: string) => Promise.resolve());
const sharingAskedFor = vi.fn();

// The saved offline copy, as the server's bundle is kept on the device.
const savedCopy = (savedBy: string) => ({
  savedBy,
  trip: {
    id: "t1",
    title: "Greece",
    status: "planning",
    start_date: "2027-06-01",
    end_date: "2027-06-03",
  },
  itinerary: [
    {
      day_number: 1,
      items: [
        { id: "s1", title: "Acropolis at opening" },
        { id: "s2", title: "Flight to Santorini", booking_id: "b9" },
      ],
    },
  ],
  bookings: [
    {
      id: "b9",
      type: "flight",
      title: "Aegean to Santorini",
      local_start: "2027-06-01T17:30",
    },
  ],
});

const header = { options: {} as object };
vi.mock("expo-router", () => ({
  Stack: {
    Screen: ({ options }: { options: object }) => {
      header.options = options;
      return null;
    },
  },
  useRouter: () => router,
  useLocalSearchParams: () => ({ tripId: "t1" }),
}));
vi.mock("react-native-safe-area-context", () => ({
  useSafeAreaInsets: () => ({ top: 0, bottom: 0, left: 0, right: 0 }),
}));
vi.mock("@react-native-async-storage/async-storage", () => ({
  default: {
    getItem: () => Promise.resolve(state.nudgeDismissed ? "true" : null),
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
    "Car",
    "Camera",
    "CheckCircle",
    "ChevronLeft",
    "ChevronRight",
    "FileText",
    "Hotel",
    "MapPin",
    "MessageCircle",
    "MoreHorizontal",
    "Navigation",
    "Plane",
    "Bus",
    "CarTaxiFront",
    "House",
    "Ship",
    "Play",
    "Plus",
    "RefreshCw",
    "Send",
    "Settings",
    "Share2",
    "Sparkles",
    "Ticket",
    "Train",
    "Users",
    "Utensils",
  ];
  return Object.fromEntries(names.map((name) => [name, Icon]));
});
vi.mock("@/lib/hooks/useIsWide", () => ({
  useIsWide: (breakpoint?: number) =>
    breakpoint === undefined
      ? state.wide
      : breakpoint === 1200 && state.twoColumn,
}));
vi.mock("@/lib/hooks/useTrips", () => ({
  useTrip: () => ({
    trip: state.trip,
    isLoading: state.tripLoading,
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
    isLoading: state.bookingsLoading,
    error: null,
  }),
}));
vi.mock("@/lib/hooks/useCollaborators", () => ({
  useCollaborators: () => ({
    collaborators: [],
    isLoading: state.membersLoading,
    isError: state.membersHidden,
    isForbidden: state.membersHidden,
  }),
}));
vi.mock("@/lib/hooks/useWeather", () => ({
  useWeather: () => ({ weather: null, isClimate: false }),
}));
vi.mock("@/lib/hooks/useDestinationGuide", () => ({
  useDestinationGuide: () => ({ guide: null }),
}));
vi.mock("@/lib/offline", async () => {
  const { readSavedTrip } = await vi.importActual<
    typeof import("@/lib/offline/savedTrip")
  >("@/lib/offline/savedTrip");
  return {
    // As the hook does it: what the device holds, read for whoever is signed in.
    useOfflineTrip: () => ({
      isOffline: state.offline,
      saved: readSavedTrip(state.stored, state.userId),
    }),
    useOfflineSync: () => ({ lastSyncedAt: null }),
  };
});
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ accessToken: "token", user: { id: state.userId } }),
}));
vi.mock("@/lib/hooks/useTripSharing", () => ({
  useShareTrip: (tripId: string, title: string) => ({
    share: () => share(tripId, title),
    isSharing: state.isSharing,
  }),
  useTripSharing: (tripId: string, enabled: boolean) => {
    sharingAskedFor(tripId, enabled);
    return { data: enabled ? state.sharing : undefined };
  },
}));
vi.mock("@/lib/export/pdf-export", () => ({ exportItineraryPDF: vi.fn() }));
const calendar = {
  start: vi.fn(),
  isPending: false,
  problem: null as "empty" | "failed" | null,
};
const calendarAskedFor = vi.fn();
vi.mock("@/lib/hooks/useCalendarExport", () => ({
  useCalendarExport: (trip: { id: string } | undefined) => {
    calendarAskedFor(trip?.id);
    return calendar;
  },
}));
vi.mock("@/components/map/ItineraryMap", () => ({
  ItineraryMap: () => createElement("div", { "data-testid": "itinerary-map" }),
  mapMarkers: () => Array.from({ length: state.placesOnMap }),
}));
vi.mock("@/components/weather/WeatherCard", () => ({
  WeatherCard: () => null,
}));
vi.mock("@/components/share/ShareNudgeBanner", () => ({
  ShareNudgeBanner: ({ onShare }: { onShare: () => void }) =>
    createElement("button", { "data-testid": "share-nudge", onClick: onShare }),
}));

import TripDetailScreen from "@/app/trips/[tripId]/index";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date(2026, 11, 21, 12));
  vi.clearAllMocks();
  router.canGoBack.mockReturnValue(true);
  Object.assign(calendar, { isPending: false, problem: null });
  Object.assign(state, {
    wide: false,
    twoColumn: false,
    trip: mexico,
    tripError: null,
    tripLoading: false,
    itinerary: plan,
    itineraryLoading: false,
    bookings: [flightOut],
    bookingsRead: true,
    bookingsLoading: false,
    placesOnMap: 0,
    membersLoading: false,
    membersHidden: false,
    offline: false,
    stored: null,
    userId: "owner-1",
    sharing: undefined,
    isSharing: false,
    nudgeDismissed: true,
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
    expect(screen.getByText("Export PDF")).toBeTruthy();
    expect(screen.getByText("Export Calendar")).toBeTruthy();
  });

  describe("exporting the calendar", () => {
    const button = () =>
      screen.getByRole("button", { name: "Export Calendar" });

    it("starts the export of this trip when pressed", () => {
      show();
      expect(calendarAskedFor).toHaveBeenLastCalledWith("t1");
      expect(screen.queryByRole("alert")).toBeNull();
      fireEvent.click(button());
      expect(calendar.start).toHaveBeenCalledTimes(1);
    });

    it("cannot be pressed again while an export is under way", () => {
      calendar.isPending = true;
      show();
      expect(button().getAttribute("aria-disabled")).toBe("true");
      fireEvent.click(button());
      expect(calendar.start).not.toHaveBeenCalled();
    });

    it.each([
      [
        "empty",
        "Nothing on this trip has a date yet, so there is nothing to put in a calendar.",
      ],
      ["failed", "The calendar couldn't be prepared. Please try again."],
    ] as const)("says why no file was saved: %s", (problem, words) => {
      calendar.problem = problem;
      show();
      expect(screen.getByRole("alert").textContent).toBe(words);
    });

    it("says it after the row of buttons, so none of them moves", () => {
      calendar.problem = "failed";
      show();
      const after = (label: string) =>
        screen
          .getByRole("button", { name: label })
          .compareDocumentPosition(screen.getByRole("alert")) &
        Node.DOCUMENT_POSITION_FOLLOWING;
      expect(after("Export Calendar")).toBeTruthy();
      expect(after("Start Trip")).toBeTruthy();
    });

    it("keeps an old export's message off a plan that no longer offers one", () => {
      calendar.problem = "empty";
      state.itinerary = create(ItinerarySchema, { days: [] });
      show();
      expect(screen.queryByText("Export Calendar")).toBeNull();
      expect(screen.queryByRole("alert")).toBeNull();
    });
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

  it("does not offer a viewer the list of people", () => {
    state.membersHidden = true;
    show();
    expect(screen.queryByTestId("trip-members")).toBeNull();
    expect(screen.getByRole("button", { name: "Settings" })).toBeInTheDocument();
  });

  it("links to the chat, adding a booking, the members and the settings", () => {
    show();
    fireEvent.click(screen.getByRole("button", { name: "Plan in chat" }));
    fireEvent.click(screen.getByRole("button", { name: "Add booking" }));
    fireEvent.click(screen.getByRole("button", { name: "People" }));
    fireEvent.click(screen.getByRole("button", { name: "Settings" }));
    expect(router.push.mock.calls.map(([to]) => to)).toEqual([
      "/trips/t1/chat",
      { pathname: "/trips/t1/bookings", params: { add: "1" } },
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
    expect(screen.getByRole("tab", { name: "Bookings" })).toBeTruthy();
    expect(screen.getByText(/2027 · 9 days$/)).toBeTruthy();
  });

  it("swaps the plan for the bookings or the map by tab", () => {
    state.placesOnMap = 2;
    show();
    expect(
      screen
        .getByRole("tab", { name: "Itinerary" })
        .getAttribute("aria-selected"),
    ).toBe("true");
    expect(screen.getByRole("tabpanel", { name: "Itinerary" })).toBeTruthy();
    expect(screen.queryByTestId("booking-row")).toBeNull();

    fireEvent.click(screen.getByRole("tab", { name: "Bookings, 1" }));
    expect(screen.getByRole("tabpanel", { name: "Bookings" })).toBeTruthy();
    expect(screen.getAllByTestId("booking-row")).toHaveLength(1);
    expect(
      screen.queryByRole("heading", { level: 2, name: "Day by day" }),
    ).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Manage bookings" }));
    expect(router.push).toHaveBeenCalledWith("/trips/t1/bookings");

    fireEvent.click(screen.getByRole("tab", { name: "Map" }));
    expect(screen.getByTestId("itinerary-map")).toBeTruthy();
    expect(screen.queryByTestId("booking-row")).toBeNull();
  });

  it("says so on the bookings tab when nothing is booked or the bookings cannot be read", () => {
    state.bookings = [];
    const none = show();
    fireEvent.click(screen.getByRole("tab", { name: "Bookings, 0" }));
    expect(screen.getByText("Nothing booked yet")).toBeTruthy();
    none.unmount();

    state.bookingsRead = false;
    state.bookingsLoading = true;
    const loading = show();
    fireEvent.click(screen.getByRole("tab", { name: "Bookings" }));
    expect(screen.queryByText("Nothing booked yet")).toBeNull();
    expect(
      screen.queryByText("The bookings for this trip could not be loaded."),
    ).toBeNull();
    loading.unmount();

    state.bookingsLoading = false;
    show();
    fireEvent.click(screen.getByRole("tab", { name: "Bookings" }));
    expect(
      screen.getByText("The bookings for this trip could not be loaded."),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Try Again" }));
    expect(invalidateQueries).toHaveBeenCalledWith({
      queryKey: ["bookings", "t1"],
    });
  });

  it("does not call the map empty while the plan is unread", () => {
    state.itineraryLoading = true;
    state.itinerary = undefined;
    const loading = show();
    fireEvent.click(screen.getByRole("tab", { name: "Map" }));
    expect(screen.queryByText("Nothing to put on the map yet.")).toBeNull();
    loading.unmount();

    state.itineraryLoading = false;
    show();
    fireEvent.click(screen.getByRole("tab", { name: "Map" }));
    expect(screen.queryByText("Nothing to put on the map yet.")).toBeNull();
    expect(
      screen.getByText("The plan for this trip could not be loaded."),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Try Again" }));
    expect(invalidateQueries).toHaveBeenCalledWith({
      queryKey: ["itinerary", "t1"],
    });
  });

  it("has nothing for the map before there is a plan", () => {
    state.itinerary = nothingPlanned;
    show();
    fireEvent.click(screen.getByRole("tab", { name: "Map" }));
    expect(screen.getByText("Nothing to put on the map yet.")).toBeTruthy();
    expect(screen.queryByTestId("itinerary-map")).toBeNull();
  });

  it("keeps the side cards for a window with room for two columns", () => {
    show();
    expect(screen.queryByTestId("ask-card")).toBeNull();
    expect(screen.queryByTestId("bookings-card")).toBeNull();
  });

  it("offers questions about the open days and the bookings beside the plan", () => {
    state.twoColumn = true;
    show();
    expect(
      screen.getByText("8 days of this trip are still open."),
    ).toBeTruthy();
    fireEvent.click(
      screen.getByRole("button", {
        name: /^Ideas for Sun, Mar 21 to Sun, Mar 28$/,
      }),
    );
    expect(router.push).toHaveBeenCalledWith({
      pathname: "/trips/t1/chat",
      params: { suggestedPrompt: "Suggest things to do on days 2 to 9." },
    });
    fireEvent.click(screen.getByRole("button", { name: "Open the chat" }));
    expect(router.push).toHaveBeenLastCalledWith("/trips/t1/chat");

    // One booking is already all of them: nothing more to see.
    expect(screen.getAllByTestId("booking-row")).toHaveLength(1);
    expect(screen.queryByRole("button", { name: /^See all/ })).toBeNull();
  });

  it("shows the first four bookings beside the plan and opens the rest in their tab", () => {
    state.twoColumn = true;
    state.bookings = ["b1", "b2", "b3", "b4", "b5", "b6"].map((id) =>
      create(BookingSchema, { id, type: BookingType.HOTEL, title: id }),
    );
    show();
    expect(screen.getAllByTestId("booking-row")).toHaveLength(4);
    fireEvent.click(screen.getByRole("button", { name: "See all 6 bookings" }));
    const tab = screen.getByRole("tab", { name: "Bookings, 6" });
    expect(tab.getAttribute("aria-selected")).toBe("true");
    expect(document.activeElement).toBe(tab);
    expect(screen.queryByTestId("bookings-card")).toBeNull();
    expect(screen.getAllByTestId("booking-row")).toHaveLength(6);
  });

  it("shows the map beside the plan once a place has a position, and opens it in its tab", () => {
    state.twoColumn = true;
    const none = show();
    expect(screen.queryByTestId("map-card")).toBeNull();
    none.unmount();

    state.placesOnMap = 3;
    show();
    expect(screen.getByTestId("map-card")).toBeTruthy();
    expect(
      screen.getByText("3 places of this plan are on the map."),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Open map" }));
    expect(
      screen.getByRole("tab", { name: "Map" }).getAttribute("aria-selected"),
    ).toBe("true");
    expect(screen.queryByTestId("map-card")).toBeNull();
    expect(screen.getAllByTestId("itinerary-map")).toHaveLength(1);
  });

  it("has no map card on a narrower window", () => {
    state.placesOnMap = 3;
    show();
    expect(screen.queryByTestId("map-card")).toBeNull();
  });

  it("says so on the map tab when the plan has nothing with a position", () => {
    show();
    fireEvent.click(screen.getByRole("tab", { name: "Map" }));
    expect(screen.getByText("Nothing to put on the map yet.")).toBeTruthy();
    expect(screen.queryByTestId("itinerary-map")).toBeNull();
  });

  it("counts a single place in the singular", () => {
    state.twoColumn = true;
    state.placesOnMap = 1;
    show();
    expect(
      screen.getByText("One place of this plan is on the map."),
    ).toBeTruthy();
  });

  it("has no bookings card when nothing is booked", () => {
    state.twoColumn = true;
    state.bookings = [];
    show();
    expect(screen.getByTestId("ask-card")).toBeTruthy();
    expect(screen.queryByTestId("bookings-card")).toBeNull();
  });

  it("offers a question for the first two runs of open days only", () => {
    state.twoColumn = true;
    const on = (dayNumber: number) =>
      create(ItineraryDaySchema, {
        dayNumber,
        items: [
          create(ItineraryItemSchema, {
            id: `i${dayNumber}`,
            type: "activity",
            title: `Thing ${dayNumber}`,
          }),
        ],
      });
    state.itinerary = create(ItinerarySchema, { days: [on(1), on(3), on(5)] });
    show();
    expect(
      screen.getByText("6 days of this trip are still open."),
    ).toBeTruthy();
    expect(
      screen
        .getAllByRole("button", { name: /^Ideas for / })
        .map((button) => button.textContent),
    ).toEqual(["Ideas for Sun, Mar 21", "Ideas for Tue, Mar 23"]);
  });

  it("does not guess at open days while the plan is unread", () => {
    state.twoColumn = true;
    state.itinerary = undefined;
    show();
    expect(
      screen.getByText("The chat knows your plan and your bookings."),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: /^Ideas for / })).toBeNull();
    expect(
      screen.getByRole("button", {
        name: "What is still missing from this plan?",
      }),
    ).toBeTruthy();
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
    expect(screen.getByText("Export PDF")).toBeTruthy();
    expect(screen.queryByText("Export Calendar")).toBeNull();
  });

  it("offers the calendar for an undated trip when something on the plan has its own time", () => {
    state.trip = create(TripSchema, {
      id: "t1",
      title: "Someday",
      status: TripStatus.PLANNING,
    });
    state.itinerary = create(ItinerarySchema, {
      days: [
        create(ItineraryDaySchema, {
          dayNumber: 0,
          items: [
            create(ItineraryItemSchema, {
              id: "f1",
              type: "flight",
              title: "Flight out",
              startTime: timestampFromDate(new Date("2027-05-10T10:00:00Z")),
              endTime: timestampFromDate(new Date("2027-05-10T12:00:00Z")),
            }),
          ],
        }),
      ],
    });
    show();
    expect(screen.getByText("Export Calendar")).toBeTruthy();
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

  describe("with nothing read from the server", () => {
    beforeEach(() => {
      state.trip = undefined;
      state.itinerary = undefined;
      state.bookingsRead = false;
    });

    it("shows the copy this person saved while offline, though the read failed", () => {
      state.offline = true;
      state.tripError = new Error("Failed to fetch");
      state.stored = savedCopy("owner-1");
      show();
      expect(
        screen.getByRole("heading", { level: 1, name: "Greece" }),
      ).toBeTruthy();
      expect(screen.getByText(/2027 · 3 days$/)).toBeTruthy();
      expect(screen.getByText("Acropolis at opening")).toBeTruthy();
      expect(screen.getByText("2 open days")).toBeTruthy();
      expect(screen.queryByText("Couldn't load this trip")).toBeNull();
    });

    it("lists the saved bookings, and opens one from the plan", () => {
      state.offline = true;
      state.tripError = new Error("Failed to fetch");
      state.stored = savedCopy("owner-1");
      show();
      expect(screen.getAllByTestId("plan-item-open")).toHaveLength(1);
      fireEvent.click(screen.getByRole("link", { name: /Flight to Santorini/ }));
      expect(router.push).toHaveBeenLastCalledWith("/trips/t1/booking/b9");
      fireEvent.click(screen.getByRole("tab", { name: /Bookings/ }));
      fireEvent.click(
        screen.getByRole("link", { name: /Aegean to Santorini/ }),
      );
      expect(router.push).toHaveBeenCalledTimes(2);
    });

    it("offers no sharing from the saved copy: a link is made and read on the server", () => {
      state.offline = true;
      state.tripError = new Error("Failed to fetch");
      state.stored = savedCopy("owner-1");
      state.nudgeDismissed = false;
      state.sharing = { link: null };
      show();
      expect(screen.getByText("Acropolis at opening")).toBeTruthy();
      expect(screen.queryByTestId("trip-share")).toBeNull();
      expect(screen.queryByTestId("share-nudge")).toBeNull();
      expect(sharingAskedFor).toHaveBeenLastCalledWith("t1", false);
    });

    it("offers the PDF from the saved copy but not the calendar, which the server writes", () => {
      state.offline = true;
      state.tripError = new Error("Failed to fetch");
      state.stored = savedCopy("owner-1");
      show();
      expect(screen.getByText("Acropolis at opening")).toBeTruthy();
      expect(screen.getByText("Export PDF")).toBeTruthy();
      expect(screen.queryByText("Export Calendar")).toBeNull();
    });

    it("shows nothing of a copy someone else saved on the device", () => {
      state.offline = true;
      state.tripError = new Error("Failed to fetch");
      state.stored = savedCopy("them");
      show();
      expect(screen.getByText("Couldn't load this trip")).toBeTruthy();
      expect(screen.queryByText("Greece")).toBeNull();
      expect(screen.queryByText("Acropolis at opening")).toBeNull();
    });

    it("does not fall back to the saved copy while online", () => {
      state.tripError = new Error("503");
      state.stored = savedCopy("owner-1");
      show();
      expect(screen.getByText("Couldn't load this trip")).toBeTruthy();
      expect(screen.queryByText("Greece")).toBeNull();
    });

    it.each([
      ["is being read", () => (state.tripLoading = true)],
      ["could not be read", () => (state.tripError = new Error("503"))],
    ])(
      "leaves the header's back button to the layout while the trip %s",
      (_, arrange) => {
        arrange();
        show();
        expect(header.options).toMatchObject({ headerShown: true });
        expect(header.options).not.toHaveProperty("headerLeft");
      },
    );
  });

  it("offers sharing to the owner, through the flow that asks first", () => {
    show();
    fireEvent.click(screen.getByTestId("trip-share"));
    expect(share).toHaveBeenCalledWith("t1", "Mexico");
    expect(sharingAskedFor).toHaveBeenLastCalledWith("t1", true);
  });

  it("holds the share button while a share is under way", () => {
    state.isSharing = true;
    show();
    expect(screen.getByTestId("trip-share")).toBeDisabled();
  });

  it("offers sharing to nobody but the owner, and does not ask the server about it", () => {
    state.userId = "editor-1";
    state.nudgeDismissed = false;
    state.sharing = { link: null };
    show();
    expect(screen.queryByTestId("trip-share")).toBeNull();
    expect(screen.queryByTestId("share-nudge")).toBeNull();
    expect(sharingAskedFor).toHaveBeenLastCalledWith("t1", false);
    // The other actions are still there.
    expect(screen.getByTestId("trip-settings")).toBeTruthy();
  });

  it("nudges the owner to share only a planned trip known to have no link", () => {
    state.nudgeDismissed = false;
    const view = show();
    expect(screen.queryByTestId("share-nudge")).toBeNull();

    state.sharing = { link: "https://app.test/shared/tok123" };
    view.rerender(createElement(TripDetailScreen));
    expect(screen.queryByTestId("share-nudge")).toBeNull();

    state.sharing = { link: null };
    state.itinerary = nothingPlanned;
    view.rerender(createElement(TripDetailScreen));
    expect(screen.queryByTestId("share-nudge")).toBeNull();

    state.itinerary = plan;
    view.rerender(createElement(TripDetailScreen));
    fireEvent.click(screen.getByTestId("share-nudge"));
    expect(share).toHaveBeenCalledWith("t1", "Mexico");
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
