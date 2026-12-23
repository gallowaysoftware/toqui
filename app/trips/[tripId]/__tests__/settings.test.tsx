import { describe, it, expect, vi, beforeEach } from "vitest";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { createElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import "@/lib/i18n";

type TripStub = {
  id: string;
  userId: string;
  title: string;
  description: string;
  startDate: string;
  endDate: string;
};
const mexico: TripStub = {
  id: "trip-1",
  userId: "owner-1",
  title: "Mexico",
  description: "Spring break",
  startDate: "2027-03-20",
  endDate: "2027-03-28",
};
const state = {
  userId: "owner-1",
  trip: mexico as TripStub | undefined,
  loading: false,
  error: null as Error | null,
  people: [] as { role: string; acceptedAt: string | null }[],
  peopleLoading: false,
  peopleFailed: false,
  peopleHidden: false,
};
const update = { mutate: vi.fn(), isPending: false };
const remove = { mutateAsync: vi.fn(), isPending: false, isError: false };
const mockConfirm = vi.fn();
const mockPush = vi.fn();
const mockReplace = vi.fn();

vi.mock("expo-router", () => ({
  useLocalSearchParams: () => ({ tripId: "trip-1" }),
  useRouter: () => ({ push: mockPush, replace: mockReplace }),
}));
vi.mock("lucide-react-native", () => ({
  AlertCircle: () => null,
  CheckCircle: () => null,
  ChevronRight: () => null,
  RefreshCw: () => null,
}));
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ user: { id: state.userId, email: "me@example.test" } }),
}));
vi.mock("@/lib/hooks/useTrips", () => ({
  useTrip: () => ({
    trip: state.trip,
    isLoading: state.loading,
    error: state.error,
  }),
  useUpdateTrip: () => update,
  useDeleteTrip: () => remove,
}));
vi.mock("@/lib/hooks/useCollaborators", () => ({
  useCollaborators: () => ({
    collaborators: state.people,
    isLoading: state.peopleLoading,
    isError: state.peopleFailed || state.peopleHidden,
    isForbidden: state.peopleHidden,
  }),
}));
vi.mock("@/lib/confirm", () => ({
  confirmDestructive: (opts: unknown) => mockConfirm(opts),
}));
vi.mock("@/components/trips/TripSharingSection", () => ({
  TripSharingSection: ({ tripId }: { tripId: string }) =>
    createElement("div", { "data-testid": "trip-sharing" }, tripId),
}));

import TripSettingsScreen from "../settings";

const queryClient = new QueryClient();
const invalidate = vi.spyOn(queryClient, "invalidateQueries");
const tree = () =>
  createElement(
    QueryClientProvider,
    { client: queryClient },
    createElement(TripSettingsScreen),
  );

function change(testID: string, value: string) {
  fireEvent.change(screen.getByTestId(testID), { target: { value } });
}

beforeEach(() => {
  vi.clearAllMocks();
  state.userId = "owner-1";
  state.trip = mexico;
  state.loading = false;
  state.error = null;
  state.people = [];
  state.peopleLoading = false;
  state.peopleFailed = false;
  state.peopleHidden = false;
  update.isPending = false;
  remove.isPending = false;
  remove.isError = false;
});

describe("TripSettingsScreen", () => {
  it("starts from the trip as it is", () => {
    render(tree());
    expect(screen.getByTestId("trip-settings-title")).toHaveValue("Mexico");
    expect(screen.getByTestId("trip-settings-description")).toHaveValue(
      "Spring break",
    );
    expect(screen.getByLabelText("Start date")).toHaveValue("2027-03-20");
    expect(screen.getByLabelText("End date")).toHaveValue("2027-03-28");
  });

  it("saves the trimmed details and says so until the next edit", async () => {
    update.mutate.mockImplementationOnce((_vars, options) =>
      options.onSuccess(),
    );
    render(tree());
    change("trip-settings-title", "  Mexico 2027 ");
    change("trip-settings-description", " Tulum ");
    fireEvent.change(screen.getByLabelText("End date"), {
      target: { value: "2027-03-30" },
    });
    await act(async () => {
      fireEvent.click(screen.getByTestId("trip-settings-save"));
    });

    expect(update.mutate.mock.calls[0]![0]).toEqual({
      id: "trip-1",
      title: "Mexico 2027",
      description: "Tulum",
      startDate: "2027-03-20",
      endDate: "2027-03-30",
    });
    expect(screen.getByTestId("trip-settings-saved")).toHaveTextContent(
      "Changes saved",
    );

    change("trip-settings-title", "Mexico 2028");
    expect(screen.queryByTestId("trip-settings-saved")).toBeNull();
  });

  it("shows what the server kept after a save, not what was typed", async () => {
    update.mutate.mockImplementationOnce((_vars, options) =>
      options.onSuccess({ ...mexico, title: "Mexico 2027" }),
    );
    render(tree());
    change("trip-settings-title", "Mexico 2027");
    change("trip-settings-description", "");
    await act(async () => {
      fireEvent.click(screen.getByTestId("trip-settings-save"));
    });
    expect(screen.getByTestId("trip-settings-title")).toHaveValue(
      "Mexico 2027",
    );
    expect(screen.getByTestId("trip-settings-description")).toHaveValue(
      "Spring break",
    );
  });

  it("keeps what was typed while the save was out", async () => {
    let finish: (saved: TripStub) => void = () => {};
    update.mutate.mockImplementationOnce(
      (_vars, options) => (finish = options.onSuccess),
    );
    render(tree());
    change("trip-settings-title", "Mexico 2027");
    fireEvent.click(screen.getByTestId("trip-settings-save"));
    change("trip-settings-description", "Typed during the save");
    await act(async () => finish({ ...mexico, title: "Mexico 2027" }));
    expect(screen.getByTestId("trip-settings-description")).toHaveValue(
      "Typed during the save",
    );
    expect(screen.getByTestId("trip-settings-title")).toHaveValue(
      "Mexico 2027",
    );
    expect(screen.queryByTestId("trip-settings-saved")).toBeNull();
  });

  it("says so when the save fails", async () => {
    update.mutate.mockImplementationOnce((_vars, options) => options.onError());
    render(tree());
    await act(async () => {
      fireEvent.click(screen.getByTestId("trip-settings-save"));
    });
    expect(screen.getByTestId("trip-settings-save-error")).toHaveTextContent(
      "Your changes couldn't be saved. Please try again.",
    );
  });

  it("will not save an empty title or an end before the start", () => {
    render(tree());
    change("trip-settings-title", "   ");
    expect(screen.getByTestId("trip-settings-save")).toBeDisabled();

    change("trip-settings-title", "Mexico");
    expect(screen.getByTestId("trip-settings-save")).not.toBeDisabled();

    fireEvent.change(screen.getByLabelText("End date"), {
      target: { value: "2027-03-19" },
    });
    expect(screen.getByTestId("trip-settings-dates-error")).toHaveTextContent(
      "The end date is before the start date.",
    );
    expect(screen.getByTestId("trip-settings-save")).toBeDisabled();
    fireEvent.click(screen.getByTestId("trip-settings-save"));
    expect(update.mutate).not.toHaveBeenCalled();
  });

  it("saves a trip that starts and ends on one day", () => {
    render(tree());
    fireEvent.change(screen.getByLabelText("End date"), {
      target: { value: "2027-03-20" },
    });
    expect(screen.queryByTestId("trip-settings-dates-error")).toBeNull();
    expect(screen.getByTestId("trip-settings-save")).not.toBeDisabled();
  });

  it("measures an end date against the start the server will keep when the field is emptied", () => {
    render(tree());
    fireEvent.change(screen.getByLabelText("Start date"), {
      target: { value: "" },
    });
    fireEvent.change(screen.getByLabelText("End date"), {
      target: { value: "2027-03-19" },
    });
    expect(screen.getByTestId("trip-settings-dates-error")).toBeInTheDocument();
    expect(screen.getByTestId("trip-settings-save")).toBeDisabled();
  });

  it("measures a start date against the end the server will keep when the field is emptied", () => {
    render(tree());
    fireEvent.change(screen.getByLabelText("End date"), {
      target: { value: "" },
    });
    fireEvent.change(screen.getByLabelText("Start date"), {
      target: { value: "2027-03-29" },
    });
    expect(screen.getByTestId("trip-settings-dates-error")).toBeInTheDocument();
  });

  it("holds the title and description to the lengths the server takes", () => {
    render(tree());
    expect(screen.getByTestId("trip-settings-title")).toHaveAttribute(
      "maxlength",
      "512",
    );
    expect(screen.getByTestId("trip-settings-description")).toHaveAttribute(
      "maxlength",
      "5000",
    );
  });

  it("holds the save button while a save is out", () => {
    update.isPending = true;
    render(tree());
    const button = screen.getByTestId("trip-settings-save");
    expect(button).toBeDisabled();
    expect(button).toHaveTextContent("Saving…");
  });

  it("keeps what is typed when the trip refetches, even when the refetch fails", () => {
    const { rerender } = render(tree());
    change("trip-settings-title", "Half typed");
    state.trip = { ...mexico, title: "Renamed elsewhere" };
    rerender(tree());
    expect(screen.getByTestId("trip-settings-title")).toHaveValue("Half typed");

    state.error = new Error("offline");
    rerender(tree());
    expect(screen.getByTestId("trip-settings-title")).toHaveValue("Half typed");
    expect(screen.queryByTestId("trip-settings-retry")).toBeNull();
  });

  // The server sets a trip's dates from its bookings until a save changes one:
  // that date is the person's, and the bookings no longer move it.
  it("shows the dates the trip has now, and sends them only once the person edits one", async () => {
    const { rerender } = render(tree());
    state.trip = { ...mexico, startDate: "2027-03-18", endDate: "2027-03-29" };
    rerender(tree());
    expect(screen.getByLabelText("Start date")).toHaveValue("2027-03-18");
    expect(screen.getByLabelText("End date")).toHaveValue("2027-03-29");

    change("trip-settings-description", "Tulum");
    fireEvent.click(screen.getByTestId("trip-settings-save"));
    expect(update.mutate.mock.calls[0]![0]).toMatchObject({
      startDate: "",
      endDate: "",
    });

    fireEvent.change(screen.getByLabelText("Start date"), {
      target: { value: "2027-03-17" },
    });
    state.trip = { ...mexico, startDate: "2027-03-16", endDate: "2027-03-30" };
    rerender(tree());
    expect(screen.getByLabelText("Start date")).toHaveValue("2027-03-17");
    expect(screen.getByLabelText("End date")).toHaveValue("2027-03-30");

    update.mutate.mockImplementationOnce((_vars, options) =>
      options.onSuccess({ ...state.trip, startDate: "2027-03-17" }),
    );
    await act(async () => {
      fireEvent.click(screen.getByTestId("trip-settings-save"));
    });
    expect(update.mutate.mock.calls[1]![0]).toMatchObject({
      startDate: "2027-03-17",
      endDate: "2027-03-30",
    });

    // Saved, the date is the trip's again and follows it.
    state.trip = { ...mexico, startDate: "2027-03-15", endDate: "2027-03-30" };
    rerender(tree());
    expect(screen.getByLabelText("Start date")).toHaveValue("2027-03-15");
  });

  it("lets a date it has saved follow the trip again", async () => {
    update.mutate.mockImplementationOnce((_vars, options) =>
      options.onSuccess({ ...mexico, endDate: "2027-03-30" }),
    );
    const { rerender } = render(tree());
    fireEvent.change(screen.getByLabelText("End date"), {
      target: { value: "2027-03-30" },
    });
    await act(async () => {
      fireEvent.click(screen.getByTestId("trip-settings-save"));
    });
    state.trip = { ...mexico, startDate: "2027-03-18", endDate: "2027-04-02" };
    rerender(tree());
    expect(screen.getByLabelText("Start date")).toHaveValue("2027-03-18");
    expect(screen.getByLabelText("End date")).toHaveValue("2027-04-02");
  });

  it("keeps a date edited while a save was out", async () => {
    let finish: (saved: unknown) => void = () => {};
    update.mutate.mockImplementationOnce((_vars, options) => {
      finish = options.onSuccess;
    });
    render(tree());
    const pick = (label: string, value: string) =>
      fireEvent.change(screen.getByLabelText(label), { target: { value } });
    pick("Start date", "2027-03-18");
    pick("End date", "2027-03-30");
    fireEvent.click(screen.getByTestId("trip-settings-save"));
    pick("Start date", "2027-03-17");
    pick("End date", "2027-03-31");
    await act(async () =>
      finish({ ...mexico, startDate: "2027-03-18", endDate: "2027-03-30" }),
    );
    expect(screen.getByLabelText("Start date")).toHaveValue("2027-03-17");
    expect(screen.getByLabelText("End date")).toHaveValue("2027-03-31");
  });

  it("does not count a date put back to the trip's as edited", () => {
    render(tree());
    for (const value of ["2027-03-19", "2027-03-20"]) {
      fireEvent.change(screen.getByLabelText("Start date"), {
        target: { value },
      });
    }
    fireEvent.click(screen.getByTestId("trip-settings-save"));
    expect(update.mutate.mock.calls[0]![0]).toMatchObject({
      startDate: "",
      endDate: "",
    });
  });

  it("starts over for another trip", () => {
    const { rerender } = render(tree());
    change("trip-settings-title", "Half typed");
    state.trip = { ...mexico, id: "trip-2", title: "Lisbon" };
    rerender(tree());
    expect(screen.getByTestId("trip-settings-title")).toHaveValue("Lisbon");
  });

  it("counts the owner with the people who have joined, and links to them", () => {
    state.people = [
      { role: "editor", acceptedAt: "2026-12-01T00:00:00Z" },
      { role: "viewer", acceptedAt: null },
    ];
    render(tree());
    expect(
      screen.getByText("2 people have joined this trip."),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("trip-settings-people"));
    expect(mockPush).toHaveBeenCalledWith("/trips/trip-1/members");
  });

  it("does not send a viewer to a list they are not shown", () => {
    state.userId = "someone-else";
    state.peopleHidden = true;
    render(tree());
    expect(screen.queryByTestId("trip-settings-people")).toBeNull();
    expect(screen.getByTestId("trip-settings-title")).toBeInTheDocument();
  });

  it("says nobody else has joined only once the list says so", () => {
    state.peopleLoading = true;
    const { rerender } = render(tree());
    expect(screen.queryByText("Nobody else has joined yet.")).toBeNull();

    state.peopleLoading = false;
    state.peopleFailed = true;
    rerender(tree());
    expect(screen.queryByText("Nobody else has joined yet.")).toBeNull();

    state.peopleFailed = false;
    rerender(tree());
    expect(screen.getByText("Nobody else has joined yet.")).toBeInTheDocument();
  });

  it("gives the owner the trip's sharing, and nobody else", () => {
    const view = render(tree());
    expect(screen.getByTestId("trip-sharing")).toHaveTextContent("trip-1");

    state.userId = "someone-else";
    view.rerender(tree());
    expect(screen.queryByTestId("trip-sharing")).toBeNull();
  });

  it("shows someone who is not the owner the details, with nothing to change or delete", () => {
    state.userId = "someone-else";
    render(tree());
    expect(
      screen.getByText("Only the trip's owner can change these."),
    ).toBeInTheDocument();
    expect(screen.getByTestId("trip-settings-title")).toHaveAttribute(
      "readonly",
    );
    expect(screen.getByTestId("trip-settings-description")).toHaveAttribute(
      "readonly",
    );
    expect(screen.getByText("2027-03-20 → 2027-03-28")).toBeInTheDocument();
    expect(screen.queryByTestId("trip-settings-save")).toBeNull();
    expect(screen.queryByTestId("trip-settings-delete")).toBeNull();
    expect(screen.getByText("See who is on this trip")).toBeInTheDocument();
  });

  describe("deleting", () => {
    async function pressDelete() {
      await act(async () => {
        fireEvent.click(screen.getByTestId("trip-settings-delete"));
      });
    }

    it("deletes nothing when the confirmation is declined, and asks again next time", async () => {
      mockConfirm.mockResolvedValueOnce(false).mockResolvedValueOnce(false);
      render(tree());
      await pressDelete();
      await pressDelete();
      expect(mockConfirm).toHaveBeenCalledTimes(2);
      expect(remove.mutateAsync).not.toHaveBeenCalled();
    });

    it("deletes the trip and goes back to the trips once confirmed", async () => {
      mockConfirm.mockResolvedValueOnce(true);
      remove.mutateAsync.mockResolvedValueOnce("trip-1");
      render(tree());
      await pressDelete();
      expect(remove.mutateAsync).toHaveBeenCalledWith("trip-1");
      await waitFor(() => expect(mockReplace).toHaveBeenCalledWith("/(tabs)"));
    });

    it("stays put when the deletion fails, and says so", async () => {
      mockConfirm.mockResolvedValueOnce(true);
      remove.mutateAsync.mockRejectedValueOnce(new Error("no"));
      const { rerender } = render(tree());
      await pressDelete();
      expect(mockReplace).not.toHaveBeenCalled();

      remove.isError = true;
      rerender(tree());
      expect(
        screen.getByTestId("trip-settings-delete-error"),
      ).toHaveTextContent("The trip couldn't be deleted. Please try again.");
    });

    it("asks once when pressed twice before the first answer", async () => {
      let answer!: (confirmed: boolean) => void;
      mockConfirm.mockReturnValueOnce(
        new Promise<boolean>((resolve) => (answer = resolve)),
      );
      remove.mutateAsync.mockResolvedValueOnce("trip-1");
      render(tree());
      await pressDelete();
      await pressDelete();
      expect(mockConfirm).toHaveBeenCalledTimes(1);
      await act(async () => answer(true));
      await waitFor(() => expect(remove.mutateAsync).toHaveBeenCalledTimes(1));
    });
  });

  it("offers to try again when the trip cannot be loaded", () => {
    state.trip = undefined;
    state.error = new Error("down");
    render(tree());
    expect(
      screen.getByRole("heading", { name: "Couldn't load trip settings" }),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("trip-settings-retry"));
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["trip", "trip-1"] });
  });
});
