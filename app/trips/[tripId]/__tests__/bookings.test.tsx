import { describe, it, expect, vi, beforeEach } from "vitest";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { createElement } from "react";
import "@/lib/i18n";

type Row = {
  id: string;
  type: number;
  title: string;
  provider: string;
  confirmationCode: string;
  addedByOther?: boolean;
};
const hotel: Row = {
  id: "b-1",
  type: 2,
  title: "Hyatt Regency",
  provider: "Hyatt",
  confirmationCode: "40023B",
};
const flight: Row = {
  id: "b-2",
  type: 1,
  title: "",
  provider: "Air Canada",
  confirmationCode: "",
};
// A booking as the server's bundle carries it (bundleBooking in bundle.go).
const savedHotel = {
  id: "b-1",
  type: "hotel",
  title: "Hyatt Regency",
  confirmation_code: "40023B",
  start_time: "2027-03-20T21:00:00Z",
};
const state = {
  params: { tripId: "trip-1" } as { tripId: string; add?: string },
  bookings: [] as Row[],
  hasData: true,
  error: null as Error | null,
  offline: false,
  bundle: null as { bookings?: unknown[] } | null,
  bundleLoading: false,
  savedBy: "me" as string | null,
  user: { id: "me" } as { id: string } | null,
  token: "tok" as string | null,
  readingSession: false,
};
const refetch = vi.fn();
const router = { push: vi.fn() };
const remove = { mutate: vi.fn(), isPending: false };
const mockConfirm = vi.fn();
const mockForm = vi.fn();

vi.mock("expo-router", () => ({
  useLocalSearchParams: () => state.params,
  useRouter: () => router,
}));
vi.mock("lucide-react-native", () => {
  const Icon = () => null;
  return Object.fromEntries(
    [
      "AlertCircle",
      "Car",
      "CheckCircle",
      "Hotel",
      "MoreHorizontal",
      "Plane",
      "Bus",
      "CarTaxiFront",
      "House",
      "Ship",
      "ChevronRight",
      "RefreshCw",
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
}));
vi.mock("@/lib/offline", async () => {
  const { readSavedTrip } = await vi.importActual<
    typeof import("@/lib/offline/savedTrip")
  >("@/lib/offline/savedTrip");
  return {
    // As the hook does it: what the device holds, read for whoever is signed in.
    useOfflineTrip: () => ({
      isOffline: state.offline,
      saved: readSavedTrip(
        state.bundle && {
          trip: { id: "trip-1" },
          ...state.bundle,
          savedBy: state.savedBy,
        },
        state.user?.id,
      ),
      isLoadingCache: state.bundleLoading,
    }),
  };
});
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({
    user: state.user,
    accessToken: state.token,
    isLoading: state.readingSession,
  }),
}));
vi.mock("@/lib/confirm", () => ({
  confirmDestructive: (opts: unknown) => mockConfirm(opts),
}));
vi.mock("@/components/bookings/AddBookingForm", () => ({
  AddBookingForm: (props: Record<string, unknown>) => {
    mockForm(props);
    return createElement("div", { "data-testid": "add-form" });
  },
}));

import BookingsScreen from "../bookings";

const titles = () =>
  screen.getAllByTestId("booking-row").map((row) => row.textContent);

beforeEach(() => {
  vi.clearAllMocks();
  state.params = { tripId: "trip-1" };
  state.bookings = [];
  state.hasData = true;
  state.error = null;
  state.offline = false;
  state.bundle = null;
  state.bundleLoading = false;
  state.savedBy = "me";
  state.user = { id: "me" };
  state.token = "tok";
  state.readingSession = false;
  remove.isPending = false;
});

describe("BookingsScreen", () => {
  it("opens a booking, and its bin does not", () => {
    state.bookings = [hotel];
    render(createElement(BookingsScreen));
    fireEvent.click(screen.getByTestId("booking-delete-b-1"));
    expect(router.push).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("link", { name: /Hyatt Regency/ }));
    expect(router.push).toHaveBeenCalledWith("/trips/trip-1/booking/b-1");
  });

  it("offers the form and says there is nothing yet on a trip with no bookings", () => {
    render(createElement(BookingsScreen));
    expect(mockForm).toHaveBeenLastCalledWith({
      tripId: "trip-1",
      autoFocus: false,
      disabled: false,
    });
    expect(
      screen.getByRole("heading", { name: "No bookings yet" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText("Paste a confirmation above to add the first."),
    ).toBeInTheDocument();
    expect(screen.queryByTestId("booking-row")).toBeNull();
    expect(screen.queryByTestId("bookings-offline-notice")).toBeNull();
  });

  it("puts the cursor in the form when opened to add", () => {
    state.params = { tripId: "trip-1", add: "1" };
    render(createElement(BookingsScreen));
    expect(mockForm.mock.lastCall![0].autoFocus).toBe(true);
  });

  it("lists the bookings with a count and a delete control each", () => {
    state.bookings = [hotel, flight];
    render(createElement(BookingsScreen));
    expect(
      screen.getByRole("heading", { name: "2 bookings" }),
    ).toBeInTheDocument();
    expect(titles()).toEqual(["Hyatt RegencyHotel40023B", "Air CanadaFlight"]);
    expect(
      screen.getByRole("button", { name: "Delete Hyatt Regency" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Delete Air Canada" }),
    ).toBeInTheDocument();
  });

  it("marks someone else's booking and offers no delete for it", () => {
    state.bookings = [hotel, { ...flight, addedByOther: true }];
    render(createElement(BookingsScreen));
    expect(titles()).toEqual([
      "Hyatt RegencyHotel40023B",
      "Air CanadaFlight · added by someone else",
    ]);
    expect(screen.getByTestId("booking-delete-b-1")).toBeInTheDocument();
    expect(screen.queryByTestId("booking-delete-b-2")).toBeNull();
  });

  it("counts one booking as one", () => {
    state.bookings = [hotel];
    render(createElement(BookingsScreen));
    expect(
      screen.getByRole("heading", { name: "1 booking" }),
    ).toBeInTheDocument();
  });

  it("deletes a booking only after a confirmation that names it", async () => {
    state.bookings = [hotel];
    mockConfirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    render(createElement(BookingsScreen));
    const button = screen.getByTestId("booking-delete-b-1");

    await act(async () => {
      fireEvent.click(button);
    });
    expect(mockConfirm.mock.calls[0]![0].message).toBe(
      'Delete "Hyatt Regency"? It comes off your plan too. This cannot be undone.',
    );
    expect(remove.mutate).not.toHaveBeenCalled();

    await act(async () => {
      fireEvent.click(button);
    });
    expect(remove.mutate.mock.calls[0]![0]).toEqual({
      id: "b-1",
      tripId: "trip-1",
    });
  });

  it("says so when a booking cannot be deleted, until the next attempt", async () => {
    state.bookings = [hotel];
    mockConfirm.mockResolvedValue(true);
    remove.mutate.mockImplementationOnce((_vars, options) => options.onError());
    render(createElement(BookingsScreen));
    await act(async () => {
      fireEvent.click(screen.getByTestId("booking-delete-b-1"));
    });
    await waitFor(() =>
      expect(screen.getByTestId("bookings-delete-error")).toHaveTextContent(
        '"Hyatt Regency" couldn\'t be deleted. Please try again.',
      ),
    );

    await act(async () => {
      fireEvent.click(screen.getByTestId("booking-delete-b-1"));
    });
    expect(screen.queryByTestId("bookings-delete-error")).toBeNull();
  });

  it("asks once when delete is pressed twice before the first answer", async () => {
    state.bookings = [hotel];
    mockConfirm.mockReturnValue(new Promise(() => {}));
    render(createElement(BookingsScreen));
    await act(async () => {
      fireEvent.click(screen.getByTestId("booking-delete-b-1"));
      fireEvent.click(screen.getByTestId("booking-delete-b-1"));
    });
    expect(mockConfirm).toHaveBeenCalledTimes(1);
  });

  it("holds the delete controls while a deletion is out", () => {
    state.bookings = [hotel];
    remove.isPending = true;
    render(createElement(BookingsScreen));
    expect(screen.getByTestId("booking-delete-b-1")).toBeDisabled();
  });

  it("waits for the list without calling it a failure, and keeps the form", () => {
    state.hasData = false;
    render(createElement(BookingsScreen));
    expect(screen.getByRole("progressbar")).toBeInTheDocument();
    expect(screen.queryByTestId("bookings-load-error")).toBeNull();
    expect(screen.getByTestId("add-form")).toBeInTheDocument();
    expect(
      screen.queryByRole("heading", { name: "No bookings yet" }),
    ).toBeNull();
  });

  it("offers to try again when the bookings cannot be loaded, and keeps the form", () => {
    state.hasData = false;
    state.error = new Error("down");
    render(createElement(BookingsScreen));
    expect(screen.getByTestId("bookings-load-error")).toHaveTextContent(
      "The bookings couldn't be loaded. Check your connection and try again.",
    );
    expect(screen.getByTestId("add-form")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("bookings-retry"));
    expect(refetch).toHaveBeenCalledTimes(1);
  });

  it("keeps the list it has when a later refetch fails", () => {
    state.bookings = [hotel];
    state.error = new Error("down");
    render(createElement(BookingsScreen));
    expect(titles()).toEqual(["Hyatt RegencyHotel40023B"]);
    expect(screen.queryByTestId("bookings-load-error")).toBeNull();
  });

  it("asks a signed-out visitor to sign in, once the session has been read", () => {
    state.hasData = false;
    state.user = null;
    state.token = null;
    state.readingSession = true;
    const { rerender } = render(createElement(BookingsScreen));
    expect(screen.getByRole("progressbar")).toBeInTheDocument();
    expect(screen.queryByTestId("bookings-signed-out")).toBeNull();

    state.readingSession = false;
    state.error = new Error("unauthenticated");
    rerender(createElement(BookingsScreen));
    expect(screen.getByTestId("bookings-signed-out")).toHaveTextContent(
      "Sign in to see this trip's bookings.",
    );
    expect(screen.queryByRole("progressbar")).toBeNull();
    expect(screen.queryByTestId("bookings-load-error")).toBeNull();
    expect(mockForm.mock.lastCall![0].disabled).toBe(true);
  });

  it("shows a signed-out visitor nothing read earlier in the session, online or off", () => {
    state.bookings = [hotel];
    state.user = null;
    state.token = null;
    const { rerender } = render(createElement(BookingsScreen));
    expect(screen.getByTestId("bookings-signed-out")).toBeInTheDocument();
    expect(screen.queryByTestId("booking-row")).toBeNull();
    expect(screen.queryByText("40023B")).toBeNull();

    state.offline = true;
    rerender(createElement(BookingsScreen));
    expect(screen.getByTestId("bookings-signed-out")).toBeInTheDocument();
    expect(screen.queryByTestId("bookings-not-saved")).toBeNull();
    expect(screen.queryByTestId("booking-row")).toBeNull();

    state.offline = false;
    rerender(createElement(BookingsScreen));
    expect(refetch).not.toHaveBeenCalled();
  });

  it("loads again when the connection comes back, and not otherwise", () => {
    const { rerender } = render(createElement(BookingsScreen));
    rerender(createElement(BookingsScreen));
    expect(refetch).not.toHaveBeenCalled();

    state.offline = true;
    rerender(createElement(BookingsScreen));
    expect(refetch).not.toHaveBeenCalled();

    state.offline = false;
    rerender(createElement(BookingsScreen));
    expect(refetch).toHaveBeenCalledTimes(1);
  });

  describe("offline", () => {
    it("shows the bookings saved on the device, and lets nothing be added or deleted", () => {
      state.offline = true;
      state.hasData = false;
      state.bundle = { bookings: [savedHotel] };
      render(createElement(BookingsScreen));
      expect(screen.getByTestId("bookings-offline-notice")).toHaveTextContent(
        "You're offline. Adding, changing and deleting bookings need a connection.",
      );
      expect(titles()).toEqual(["Hyatt RegencyHotel40023B"]);
      expect(
        screen.getByText("As last saved on this device."),
      ).toBeInTheDocument();
      expect(mockForm.mock.lastCall![0].disabled).toBe(true);
      expect(screen.getByTestId("booking-delete-b-1")).toBeDisabled();
    });

    it.each([
      ["someone else saved it", { savedBy: "them" }],
      ["nobody is recorded as saving it", { savedBy: null }],
      ["nobody is signed in", { user: null, token: null }],
      ["the session has no person in it", { user: null }],
      ["its saver is on record but not signed in", { token: null }],
    ])("keeps the saved copy and its codes back when %s", (_, change) => {
      state.offline = true;
      state.hasData = false;
      state.bundle = { bookings: [savedHotel] };
      Object.assign(state, change);
      render(createElement(BookingsScreen));
      expect(screen.queryByTestId("booking-row")).toBeNull();
      expect(screen.queryByText("40023B")).toBeNull();
      expect(screen.queryByText("Hyatt Regency")).toBeNull();
      expect(
        screen.queryByText("As last saved on this device."),
      ).toBeNull();
    });

    it("shows a saved trip with no bookings as having none, without telling them to paste", () => {
      state.offline = true;
      state.hasData = false;
      state.bundle = {};
      render(createElement(BookingsScreen));
      expect(
        screen.getByRole("heading", { name: "No bookings yet" }),
      ).toBeInTheDocument();
      expect(
        screen.queryByText("Paste a confirmation above to add the first."),
      ).toBeNull();
    });

    it("prefers what was read from the server to the saved copy, and does not call it saved", () => {
      state.offline = true;
      state.bookings = [flight];
      state.bundle = { bookings: [savedHotel] };
      render(createElement(BookingsScreen));
      expect(titles()).toEqual(["Air CanadaFlight"]);
      expect(
        screen.queryByText("As last saved on this device."),
      ).toBeNull();
    });

    it("waits for the saved copy and the session to be read before saying there is none", () => {
      state.offline = true;
      state.hasData = false;
      state.bundleLoading = true;
      const { rerender } = render(createElement(BookingsScreen));
      expect(screen.getByRole("progressbar")).toBeInTheDocument();
      expect(screen.queryByTestId("bookings-not-saved")).toBeNull();

      state.bundleLoading = false;
      state.readingSession = true;
      rerender(createElement(BookingsScreen));
      expect(screen.getByRole("progressbar")).toBeInTheDocument();
      expect(screen.queryByTestId("bookings-not-saved")).toBeNull();

      state.readingSession = false;
      rerender(createElement(BookingsScreen));
      expect(screen.getByTestId("bookings-not-saved")).toHaveTextContent(
        "This trip's bookings aren't saved on this device.",
      );
      expect(screen.queryByRole("progressbar")).toBeNull();
    });

    it("says nothing is saved, without a retry that cannot work, even after a failed load", () => {
      state.offline = true;
      state.hasData = false;
      state.error = new Error("down");
      render(createElement(BookingsScreen));
      expect(screen.getByTestId("bookings-not-saved")).toBeInTheDocument();
      expect(screen.queryByTestId("bookings-retry")).toBeNull();
    });
  });

  it("does not show a saved copy while online", () => {
    state.hasData = false;
    state.bundle = { bookings: [savedHotel] };
    render(createElement(BookingsScreen));
    expect(screen.queryByTestId("booking-row")).toBeNull();
    expect(screen.getByRole("progressbar")).toBeInTheDocument();
  });
});
