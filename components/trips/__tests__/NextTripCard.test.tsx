import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { create } from "@bufbuild/protobuf";
import { TripSchema } from "@gen/toqui/v1/trip_pb";
import {
  BookingSchema,
  BookingType,
  FlightDetailsSchema,
  FlightLegSchema,
} from "@gen/toqui/v1/booking_pb";
import "@/lib/i18n";

const state = {
  wide: true,
  bookings: [] as unknown[],
  bookingsLoading: false,
  bookingsError: null as Error | null,
  coveredDays: 0,
  collaborators: [] as unknown[],
  collaboratorsError: false,
  collaboratorsLoading: false,
  bookingsCached: true,
  itineraryCached: true,
};

vi.mock("react-native-svg", () => ({
  default: () => createElement("span"),
  Circle: () => null,
  Path: () => null,
  Text: () => null,
}));
vi.mock("@/lib/hooks/useIsWide", () => ({ useIsWide: () => state.wide }));
vi.mock("@/lib/hooks/useBookings", () => ({
  useBookings: () => ({
    bookings: state.bookings,
    // A query that is loading has no data yet.
    hasData: state.bookingsCached && !state.bookingsLoading,
    isLoading: state.bookingsLoading,
    error: state.bookingsError,
  }),
}));
vi.mock("@/lib/hooks/useItinerary", () => ({
  useItinerary: () => ({
    itinerary: state.itineraryCached ? {} : undefined,
    coveredDays: state.coveredDays,
    isLoading: false,
  }),
}));
vi.mock("@/lib/hooks/useCollaborators", () => ({
  useCollaborators: () => ({
    collaborators: state.collaborators,
    isLoading: state.collaboratorsLoading,
    isError: state.collaboratorsError,
  }),
}));

import { NextTripCard } from "@/components/trips/NextTripCard";

const mexico = create(TripSchema, {
  id: "t1",
  title: "Mexico",
  startDate: "2027-03-20",
  endDate: "2027-03-28",
});

const flight = create(BookingSchema, {
  id: "b1",
  type: BookingType.FLIGHT,
  confirmationCode: "ABC123",
  numGuests: 2,
  bookingDetails: {
    case: "flightDetails",
    value: create(FlightDetailsSchema, {
      legs: [
        create(FlightLegSchema, {
          departureAirport: "YYG",
          arrivalAirport: "MEX",
          departureTime: "2027-03-20T05:00:00",
          arrivalTime: "2027-03-20T13:00:00",
        }),
      ],
    }),
  },
});
const hotel = create(BookingSchema, {
  id: "b2",
  type: BookingType.HOTEL,
  confirmationCode: "",
  numGuests: 2,
});

function show(today = "2026-12-21") {
  const onOpen = vi.fn();
  const onPlan = vi.fn();
  render(createElement(NextTripCard, { trip: mexico, today, onOpen, onPlan }));
  return { onOpen, onPlan };
}

beforeEach(() => {
  state.wide = true;
  state.bookings = [flight, hotel];
  state.bookingsLoading = false;
  state.bookingsError = null;
  state.coveredDays = 4;
  state.collaborators = [];
  state.collaboratorsError = false;
  state.collaboratorsLoading = false;
  state.bookingsCached = true;
  state.itineraryCached = true;
});

describe("NextTripCard", () => {
  it("counts down to a trip that has not started", () => {
    show();
    expect(screen.getByText("Next up, in 89 days")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Mexico" })).toBeTruthy();
  });

  it("says tomorrow the day before, and names the day once under way", () => {
    show("2027-03-19");
    expect(screen.getByText("Next up, tomorrow")).toBeTruthy();
    show("2027-03-22");
    expect(screen.getByText("Under way, day 3 of 9")).toBeTruthy();
  });

  it("shows what is confirmed, what is open and who is going", () => {
    show();
    expect(screen.getByText("1")).toBeTruthy();
    expect(screen.getByText("booking confirmed")).toBeTruthy();
    expect(screen.getByText("5 of 9")).toBeTruthy();
    expect(screen.getByText("days still open")).toBeTruthy();
    expect(screen.getByText("2")).toBeTruthy();
    expect(screen.getByText("travellers")).toBeTruthy();
  });

  it("shows the route from the flights, with the drawing on a wide screen only", () => {
    show();
    expect(screen.getByLabelText("Route: YYG, MEX")).toBeTruthy();
    expect(screen.getByTestId("route-art")).toBeTruthy();
  });

  it("leaves the drawing out on a phone", () => {
    state.wide = false;
    show();
    expect(screen.getByLabelText("Route: YYG, MEX")).toBeTruthy();
    expect(screen.queryByTestId("route-art")).toBeNull();
  });

  it("has no route to show without flights", () => {
    state.bookings = [hotel];
    show();
    expect(screen.queryByTestId("route-strip")).toBeNull();
    expect(screen.queryByTestId("route-art")).toBeNull();
  });

  it("opens the trip and offers to plan while days are open", () => {
    const { onOpen, onPlan } = show();
    fireEvent.click(screen.getByTestId("next-trip-open"));
    fireEvent.click(screen.getByTestId("next-trip-plan"));
    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(onPlan).toHaveBeenCalledTimes(1);
  });

  it("does not offer to plan a trip with every day planned", () => {
    state.coveredDays = 9;
    show();
    expect(screen.getByText("0 of 9")).toBeTruthy();
    expect(screen.queryByTestId("next-trip-plan")).toBeNull();
  });

  it("holds the booking figures back until the bookings have loaded", () => {
    state.bookings = [];
    state.bookingsLoading = true;
    show();
    expect(screen.getAllByText("–")).toHaveLength(2);
    expect(screen.getByText("5 of 9")).toBeTruthy();
  });

  it("shows a failed request as unknown, never as nothing booked or nothing planned", () => {
    state.bookings = [];
    state.bookingsError = new Error("offline");
    state.bookingsCached = false;
    state.coveredDays = 0;
    state.itineraryCached = false;
    show();
    expect(screen.queryByText("0")).toBeNull();
    expect(screen.queryByText("9 of 9")).toBeNull();
    expect(screen.queryByText("1")).toBeNull();
    expect(screen.getAllByText("–")).toHaveLength(3);
    expect(screen.queryByTestId("next-trip-plan")).toBeNull();
  });

  it("keeps the figures it already had when a refresh fails", () => {
    state.bookingsError = new Error("offline");
    show();
    expect(screen.getByText("5 of 9")).toBeTruthy();
    expect(screen.getByText("booking confirmed")).toBeTruthy();
    expect(screen.getByText("2")).toBeTruthy();
    expect(screen.queryByText("–")).toBeNull();
  });

  it("waits for the members before giving a head count", () => {
    state.collaboratorsLoading = true;
    show();
    expect(screen.getAllByText("–")).toHaveLength(1);
    expect(screen.getByText("travellers")).toBeTruthy();
  });

  it("counts the owner along with the people who accepted an invitation", () => {
    state.bookings = [];
    state.collaborators = [
      { role: "editor", acceptedAt: "2026-12-01T00:00:00Z" },
      { role: "viewer", acceptedAt: null },
    ];
    show();
    expect(screen.getByText("2")).toBeTruthy();
    expect(screen.getByText("travellers")).toBeTruthy();
  });

  it("leaves the head count out when nothing says how many are going", () => {
    state.bookings = [];
    state.collaboratorsError = true;
    show();
    expect(screen.queryByText("travellers")).toBeNull();
    expect(screen.queryByText("traveller")).toBeNull();
  });

  it("writes one date for a one-day trip", () => {
    const dayTrip = create(TripSchema, {
      id: "d",
      title: "Halifax",
      startDate: "2027-04-02",
      endDate: "2027-04-02",
    });
    render(
      createElement(NextTripCard, {
        trip: dayTrip,
        today: "2027-04-01",
        onOpen: () => {},
        onPlan: () => {},
      }),
    );
    expect(screen.getByText(/Apr 2, 2027/)).toBeTruthy();
    expect(screen.queryByText(/ to /)).toBeNull();
  });
});
