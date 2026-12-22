import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { create } from "@bufbuild/protobuf";
import { TripSchema, TripStatus } from "@gen/toqui/v1/trip_pb";
import "@/lib/i18n";

const state = {
  bookings: [] as unknown[],
  hasData: true,
  isLoading: false,
  error: null as Error | null,
};
vi.mock("@/lib/hooks/useBookings", () => ({
  useBookings: () => ({
    bookings: state.bookings,
    hasData: state.hasData,
    isLoading: state.isLoading,
    error: state.error,
  }),
}));

import { TripCard } from "@/components/trips/TripCard";

const lisbon = create(TripSchema, {
  id: "t2",
  title: "Lisbon",
  startDate: "2027-05-10",
  endDate: "2027-05-12",
  status: TripStatus.PLANNING,
});

beforeEach(() => {
  state.bookings = [];
  state.isLoading = false;
  state.error = null;
  state.hasData = true;
});

describe("TripCard", () => {
  it("shows the trip's dates, length, status and that nothing is booked", () => {
    render(createElement(TripCard, { trip: lisbon, onPress: () => {} }));
    expect(screen.getByText("Lisbon")).toBeTruthy();
    expect(screen.getByText(/May 10 to May 12, 2027/)).toBeTruthy();
    expect(screen.getByText("3 days · Nothing booked yet")).toBeTruthy();
    expect(screen.getByText("Planning")).toBeTruthy();
    expect(screen.queryByText("Shared")).toBeNull();
  });

  it("counts the bookings once there are some", () => {
    state.bookings = [{}, {}];
    render(createElement(TripCard, { trip: lisbon, onPress: () => {} }));
    expect(screen.getByText("3 days · 2 bookings")).toBeTruthy();
  });

  it("does not claim nothing is booked when the bookings could not be read", () => {
    state.error = new Error("offline");
    state.hasData = false;
    render(createElement(TripCard, { trip: lisbon, onPress: () => {} }));
    expect(screen.getByText("3 days")).toBeTruthy();
    expect(screen.queryByText(/Nothing booked/)).toBeNull();
  });

  it("keeps what it already knew when a refresh fails", () => {
    state.error = new Error("offline");
    render(createElement(TripCard, { trip: lisbon, onPress: () => {} }));
    expect(screen.getByText("3 days · Nothing booked yet")).toBeTruthy();
  });

  it("says so when a trip has no dates, and leaves the length out", () => {
    const someday = create(TripSchema, { id: "t3", title: "Someday" });
    render(createElement(TripCard, { trip: someday, onPress: () => {} }));
    expect(screen.getByText("No dates yet")).toBeTruthy();
    expect(screen.getByText("Nothing booked yet")).toBeTruthy();
  });

  it("marks a trip someone else owns", () => {
    render(
      createElement(TripCard, {
        trip: lisbon,
        isShared: true,
        onPress: () => {},
      }),
    );
    expect(screen.getByText("Shared")).toBeTruthy();
  });

  it("opens the trip when pressed, and is named for a screen reader", () => {
    const onPress = vi.fn();
    render(createElement(TripCard, { trip: lisbon, onPress }));
    fireEvent.click(screen.getByRole("button", { name: "Open trip: Lisbon" }));
    expect(onPress).toHaveBeenCalledTimes(1);
  });
});
