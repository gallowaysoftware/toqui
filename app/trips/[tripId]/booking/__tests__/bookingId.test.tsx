import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { create, type MessageInitShape } from "@bufbuild/protobuf";
import "@/lib/i18n";
import {
  BookingSchema,
  BookingType,
  type Booking,
} from "@gen/toqui/v1/booking_pb";

const state = {
  bookings: [] as Booking[],
  hasData: true,
  error: null as Error | null,
  offline: false,
  saved: null as { bookings: Booking[] } | null,
  token: "tok" as string | null,
};
const remove = { mutate: vi.fn(), isPending: false };
const router = { replace: vi.fn() };
const refetch = vi.fn();
const confirm = vi.fn();
const openURL = vi.fn((_url: string) => Promise.resolve(true));
const copy = vi.fn((_text: string) => Promise.resolve(true));

vi.mock("expo-router", () => ({
  useLocalSearchParams: () => ({ tripId: "t1", bookingId: "b-1" }),
  useRouter: () => router,
}));
vi.mock("expo-clipboard", () => ({
  setStringAsync: (text: string) => copy(text),
}));
vi.mock("react-native", async (original) => ({
  ...(await original<typeof import("react-native")>()),
  Linking: { openURL: (url: string) => openURL(url) },
}));
vi.mock("lucide-react-native", () => {
  const Icon = () => null;
  return Object.fromEntries(
    [
      "AlertCircle",
      "Bus",
      "Car",
      "CarTaxiFront",
      "Check",
      "CheckCircle",
      "Copy",
      "Hotel",
      "House",
      "MapPin",
      "MoreHorizontal",
      "Pencil",
      "Phone",
      "Plane",
      "RefreshCw",
      "Ship",
      "Ticket",
      "Train",
      "Trash2",
      "Utensils",
    ].map((name) => [name, Icon]),
  );
});
vi.mock("@/lib/hooks/useBookings", () => ({
  useBookings: () => ({
    bookings: state.bookings,
    hasData: state.hasData,
    error: state.error,
    refetch,
  }),
  useDeleteBooking: () => remove,
  useUpdateBooking: () => ({ mutate: vi.fn(), isPending: false }),
}));
vi.mock("@/lib/offline", () => ({
  useOfflineTrip: () => ({
    isOffline: state.offline,
    saved: state.saved,
    isLoadingCache: false,
  }),
}));
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ accessToken: state.token, isLoading: false }),
}));
vi.mock("@/lib/confirm", () => ({
  confirmDestructive: (options: unknown) => confirm(options),
}));

import BookingScreen from "../[bookingId]";

const hotel = (init: MessageInitShape<typeof BookingSchema> = {}) =>
  create(BookingSchema, {
    id: "b-1",
    type: BookingType.HOTEL,
    title: "Hyatt Regency",
    provider: "Expedia",
    confirmationCode: "40023B",
    address: "Campos Elíseos 204",
    localStart: "2027-03-20T15:00",
    localEnd: "2027-03-23",
    timesEditable: true,
    priceCents: 41250n,
    currency: "USD",
    rawSource: "Dear guest",
    bookingDetails: {
      case: "hotelDetails",
      value: { roomType: "King", numGuests: 2, phone: "+52 (55) 5083-1234" },
    },
    ...init,
  });
const open = (booking: Booking) => {
  state.bookings = [booking];
  render(createElement(BookingScreen));
};
const text = (testID: string) => screen.getByTestId(testID).textContent;

beforeEach(() => {
  vi.clearAllMocks();
  Object.assign(state, {
    bookings: [],
    hasData: true,
    error: null,
    offline: false,
    saved: null,
    token: "tok",
  });
});

describe("a booking's page", () => {
  it("says what was booked, when, where and for how much", () => {
    open(hotel());
    expect(screen.getByRole("heading", { name: "Hyatt Regency" })).toHaveTextContent(
      "Hyatt Regency",
    );
    expect(text("booking-when")).toContain(
      "Check-inSat, Mar 20, 2027 · 15:00Check-outTue, Mar 23, 2027",
    );
    for (const said of [
      "40023B",
      "Campos Elíseos 204",
      "Booked withExpedia",
      "RoomKing",
      "Guests2",
      "Price$412.50",
    ]) {
      expect(text("booking-details")).toContain(said);
    }
  });

  it("copies the code, finds the address and calls the number", async () => {
    open(hotel());
    await act(async () =>
      fireEvent.click(
        screen.getByRole("button", { name: "Copy the confirmation code" }),
      ),
    );
    expect(copy).toHaveBeenCalledWith("40023B");
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("booking-maps"));
    expect(openURL).toHaveBeenLastCalledWith(
      "https://www.google.com/maps/search/?api=1&query=Campos%20El%C3%ADseos%20204",
    );
    fireEvent.click(screen.getByRole("button", { name: /^Call/ }));
    expect(openURL).toHaveBeenLastCalledWith("tel:+525550831234");
  });

  it("lists each flight on the clocks of its airports", () => {
    open(
      create(BookingSchema, {
        id: "b-1",
        type: BookingType.FLIGHT,
        title: "Flight Ottawa → Cancun",
        localStart: "2027-03-13T08:00",
        bookingDetails: {
          case: "flightDetails",
          value: {
            seat: "12A",
            legs: [
              {
                flightNumber: "AC100",
                departureAirport: "YOW",
                arrivalAirport: "YYZ",
                departureTime: "2027-03-13T08:00:00-05:00",
                arrivalTime: "2027-03-13T09:10",
              },
              {
                flightNumber: "AC200",
                departureAirport: "YYZ",
                arrivalAirport: "CUN",
                departureTime: "2027-03-13",
              },
            ],
          },
        },
      }),
    );
    expect(
      screen.getAllByTestId("booking-leg").map((leg) => leg.textContent),
    ).toEqual([
      "AC100 · YOW → YYZDepartsSat, Mar 13, 2027 · 08:00ArrivesSat, Mar 13, 2027 · 09:10Seat12A",
      "AC200 · YYZ → CUNDepartsSat, Mar 13, 2027",
    ]);
    // The seat is the first flight's, not the whole ticket's.
    expect(screen.queryByTestId("booking-details")).toBeNull();
  });

  it("shows the mail only when asked", () => {
    open(hotel());
    expect(screen.queryByText("Dear guest")).toBeNull();
    fireEvent.click(screen.getByTestId("booking-mail-toggle"));
    expect(screen.getByText("Dear guest")).toBeInTheDocument();
  });

  it("says when later mails no longer change it", () => {
    open(hotel({ closedToMails: true }));
    expect(text("booking-when")).toContain(
      "later emails no longer change this booking",
    );
  });

  it("opens the form, and goes back from it", () => {
    open(hotel());
    fireEvent.click(screen.getByTestId("booking-edit"));
    expect(screen.getByTestId("booking-edit-form")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("edit-cancel"));
    expect(screen.getByTestId("booking-when")).toBeInTheDocument();
  });

  it("lets nobody but its person change it", () => {
    open(hotel({ addedByOther: true, rawSource: "" }));
    expect(screen.queryByTestId("booking-edit")).toBeNull();
    expect(screen.queryByTestId("booking-delete")).toBeNull();
    expect(screen.queryByTestId("booking-mail")).toBeNull();
  });

  it("deletes it once that is confirmed, and goes to the list", async () => {
    open(hotel());
    confirm.mockResolvedValueOnce(false);
    await act(async () =>
      fireEvent.click(screen.getByTestId("booking-delete")),
    );
    expect(remove.mutate).not.toHaveBeenCalled();
    confirm.mockResolvedValueOnce(true);
    await act(async () =>
      fireEvent.click(screen.getByTestId("booking-delete")),
    );
    expect(remove.mutate.mock.calls[0]![0]).toEqual({
      id: "b-1",
      tripId: "t1",
    });
    act(() => remove.mutate.mock.calls[0]![1].onSuccess());
    expect(router.replace).toHaveBeenCalledWith("/trips/t1/bookings");
  });

  it("shows the saved copy offline, and changes nothing then", () => {
    Object.assign(state, {
      hasData: false,
      offline: true,
      saved: { bookings: [hotel({ rawSource: "" })] },
    });
    render(createElement(BookingScreen));
    expect(text("booking-details")).toContain("40023B");
    expect(screen.getByTestId("booking-edit")).toBeDisabled();
    expect(screen.getByTestId("booking-delete")).toBeDisabled();
  });

  it.each([
    ["it is gone", {}, "isn't on the trip any more"],
    ["nobody is signed in", { token: null }, "Sign in to see"],
    [
      "nothing is saved",
      { hasData: false, offline: true },
      "aren't saved on this device",
    ],
    [
      "the list will not load",
      { hasData: false, error: new Error("x") },
      "couldn't be loaded",
    ],
  ])("says so when %s", (_, now, says) => {
    Object.assign(state, now);
    render(createElement(BookingScreen));
    expect(text("booking-missing")).toContain(says);
  });
});
