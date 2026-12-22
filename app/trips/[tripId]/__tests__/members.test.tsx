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

const state = {
  userId: "owner-1",
  trip: { id: "trip-1", title: "Mexico", userId: "owner-1" } as
    | { id: string; title: string; userId: string }
    | undefined,
  tripLoading: false,
  people: [] as {
    id: string;
    email: string;
    role: string;
    acceptedAt: string | null;
  }[],
  listLoading: false,
  listFailed: false,
  listRead: true,
  listHidden: false,
};
const refetch = vi.fn();
const invite = { mutateAsync: vi.fn(), isPending: false };
const remove = {
  mutate: vi.fn(),
  isPending: false,
};
const mockConfirm = vi.fn();

vi.mock("expo-router", () => ({
  useLocalSearchParams: () => ({ tripId: "trip-1" }),
}));
vi.mock("lucide-react-native", () => ({
  AlertCircle: () => null,
  CheckCircle: () => null,
  ChevronRight: () => null,
  Copy: () => null,
  Send: () => null,
  X: () => null,
}));
vi.mock("expo-clipboard", () => ({ setStringAsync: vi.fn() }));
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ user: { id: state.userId, email: "me@example.test" } }),
}));
vi.mock("@/lib/hooks/useTrips", () => ({
  useTrip: () => ({ trip: state.trip, isLoading: state.tripLoading }),
}));
vi.mock("@/lib/hooks/useCollaborators", () => ({
  useCollaborators: () => ({
    collaborators: state.people,
    isLoading: state.listLoading,
    hasData: state.listRead,
    isError: state.listFailed || state.listHidden,
    isForbidden: state.listHidden,
    refetch,
  }),
  useRemoveCollaborator: () => remove,
  useInviteCollaborator: () => invite,
  HttpError: class extends Error {},
}));
vi.mock("@/lib/confirm", () => ({
  confirmDestructive: (opts: unknown) => mockConfirm(opts),
}));

import TripMembersScreen from "../members";

const guest = {
  id: "c-1",
  email: "guest@example.test",
  role: "viewer",
  acceptedAt: null,
};
const editor = {
  id: "c-2",
  email: "editor@example.test",
  role: "editor",
  acceptedAt: "2026-12-01T00:00:00Z",
};

beforeEach(() => {
  vi.clearAllMocks();
  state.userId = "owner-1";
  state.trip = { id: "trip-1", title: "Mexico", userId: "owner-1" };
  state.tripLoading = false;
  state.people = [];
  state.listLoading = false;
  state.listFailed = false;
  state.listRead = true;
  state.listHidden = false;
  remove.isPending = false;
});

const tenGuests = Array.from({ length: 10 }, (_, i) => ({
  ...guest,
  id: `g-${i}`,
  email: `guest${i}@example.test`,
}));

function rowIds() {
  return screen
    .getAllByTestId(/^member-(?!remove-)/)
    .map((row) => row.getAttribute("data-testid"));
}

describe("TripMembersScreen", () => {
  it("lists the owner first, by their own address, and never as waiting to join", () => {
    state.people = [guest, editor];
    render(createElement(TripMembersScreen));
    expect(
      screen.getByRole("heading", { name: "On this trip" }),
    ).toBeInTheDocument();
    expect(rowIds()).toEqual(["member-owner", "member-c-1", "member-c-2"]);
    const owner = screen.getByTestId("member-owner");
    expect(owner).toHaveTextContent("me@example.test");
    expect(owner).toHaveTextContent("Owner");
    expect(owner).not.toHaveTextContent("Hasn't joined yet");
  });

  it("does not put someone else's address on the owner's row", () => {
    state.userId = "someone-else";
    render(createElement(TripMembersScreen));
    const owner = screen.getByTestId("member-owner");
    expect(owner).toHaveTextContent("The trip's owner");
    expect(owner).not.toHaveTextContent("me@example.test");
  });

  it("shows each person's role and who has not joined yet", () => {
    state.people = [guest, editor];
    render(createElement(TripMembersScreen));
    const invited = screen.getByTestId("member-c-1");
    expect(invited).toHaveTextContent("guest@example.test");
    expect(invited).toHaveTextContent("Viewer");
    expect(invited).toHaveTextContent("Hasn't joined yet");
    const joined = screen.getByTestId("member-c-2");
    expect(joined).toHaveTextContent("Editor");
    expect(joined).not.toHaveTextContent("Hasn't joined yet");
  });

  it("lets the owner invite, and remove anyone but themselves", () => {
    state.people = [guest];
    render(createElement(TripMembersScreen));
    expect(screen.getByTestId("invite-email")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Remove guest@example.test" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Remove me@example.test" }),
    ).toBeNull();
  });

  it("shows an editor the list and nothing to change it with", () => {
    state.userId = "someone-else";
    state.people = [guest];
    render(createElement(TripMembersScreen));
    expect(screen.getByTestId("member-c-1")).toBeInTheDocument();
    expect(screen.queryByTestId("invite-email")).toBeNull();
    expect(screen.queryByRole("button", { name: /^Remove/ })).toBeNull();
    expect(
      screen.getByText("Only the trip's owner can invite or remove people."),
    ).toBeInTheDocument();
  });

  it("tells a viewer the list is not theirs to see, and calls it no failure", () => {
    state.userId = "someone-else";
    state.listHidden = true;
    render(createElement(TripMembersScreen));
    expect(screen.getByTestId("members-hidden")).toHaveTextContent(
      "Only the trip's owner and editors can see who is on this trip.",
    );
    expect(screen.queryByTestId("members-load-error")).toBeNull();
    expect(screen.queryByTestId("member-owner")).toBeNull();
    expect(
      screen.queryByText("Only the trip's owner can invite or remove people."),
    ).toBeNull();
  });

  it("stops showing a list read earlier once the server refuses it", () => {
    state.userId = "someone-else";
    state.people = [guest];
    state.listHidden = true;
    render(createElement(TripMembersScreen));
    expect(screen.getByTestId("members-hidden")).toBeInTheDocument();
    expect(screen.queryByTestId("member-c-1")).toBeNull();
    expect(screen.queryByTestId("member-owner")).toBeNull();
  });

  it("still offers invites with nine people invited, and not with ten", () => {
    state.people = tenGuests.slice(0, 9);
    const { rerender } = render(createElement(TripMembersScreen));
    expect(screen.getByTestId("invite-email")).toBeInTheDocument();

    state.people = tenGuests;
    rerender(createElement(TripMembersScreen));
    expect(screen.queryByTestId("invite-email")).toBeNull();
    expect(
      screen.getByText("You've invited as many people as a trip allows (10)."),
    ).toBeInTheDocument();
  });

  it("keeps the tenth invite's link on screen once the list shows the trip is full", async () => {
    const url = "https://app.example.test/trips/invite?token=abc";
    state.people = tenGuests.slice(0, 9);
    invite.mutateAsync.mockResolvedValueOnce({
      emailSent: false,
      acceptUrl: url,
      collaborator: tenGuests[9],
    });
    const { rerender } = render(createElement(TripMembersScreen));
    fireEvent.change(screen.getByTestId("invite-email"), {
      target: { value: "guest9@example.test" },
    });
    await act(async () => {
      fireEvent.click(screen.getByTestId("invite-send"));
    });

    state.people = tenGuests;
    rerender(createElement(TripMembersScreen));
    expect(screen.getByTestId("invite-link")).toHaveTextContent(url);
    expect(screen.queryByTestId("invite-email")).toBeNull();
  });

  it("removes a person only after confirmation", async () => {
    state.people = [guest];
    mockConfirm.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    render(createElement(TripMembersScreen));
    const button = screen.getByTestId("member-remove-c-1");

    await act(async () => {
      fireEvent.click(button);
    });
    expect(remove.mutate).not.toHaveBeenCalled();

    await act(async () => {
      fireEvent.click(button);
    });
    expect(remove.mutate.mock.calls[0]![0]).toEqual({
      tripId: "trip-1",
      email: "guest@example.test",
    });
  });

  it("says so when a person cannot be removed, until the next attempt", async () => {
    state.people = [guest];
    mockConfirm.mockResolvedValue(true);
    remove.mutate.mockImplementationOnce((_vars, options) => options.onError());
    render(createElement(TripMembersScreen));
    await act(async () => {
      fireEvent.click(screen.getByTestId("member-remove-c-1"));
    });
    await waitFor(() =>
      expect(screen.getByTestId("members-remove-error")).toHaveTextContent(
        "guest@example.test couldn't be removed. Please try again.",
      ),
    );

    await act(async () => {
      fireEvent.click(screen.getByTestId("member-remove-c-1"));
    });
    expect(screen.queryByTestId("members-remove-error")).toBeNull();
  });

  it("holds the remove buttons while a removal is out", () => {
    state.people = [guest];
    remove.isPending = true;
    render(createElement(TripMembersScreen));
    expect(screen.getByTestId("member-remove-c-1")).toBeDisabled();
  });

  it("says so when the list cannot be loaded, lists nobody, and offers to try again", () => {
    state.listFailed = true;
    state.listRead = false;
    render(createElement(TripMembersScreen));
    expect(screen.getByTestId("members-load-error")).toHaveTextContent(
      "The list of people couldn't be loaded.",
    );
    expect(screen.queryByTestId("member-owner")).toBeNull();
    fireEvent.click(screen.getByTestId("members-retry"));
    expect(refetch).toHaveBeenCalledTimes(1);
  });

  it("keeps the list it has when a later refetch fails", () => {
    state.people = [guest];
    state.listFailed = true;
    render(createElement(TripMembersScreen));
    expect(screen.getByTestId("member-c-1")).toBeInTheDocument();
    expect(screen.queryByTestId("members-load-error")).toBeNull();
  });

  it("waits for the trip and the list, and says so when there is no trip", () => {
    state.listLoading = true;
    const { rerender } = render(createElement(TripMembersScreen));
    expect(screen.getByRole("progressbar")).toBeInTheDocument();
    expect(screen.queryByTestId("members-list")).toBeNull();

    state.listLoading = false;
    state.trip = undefined;
    rerender(createElement(TripMembersScreen));
    expect(
      screen.getByText("This trip couldn't be loaded."),
    ).toBeInTheDocument();
  });
});
