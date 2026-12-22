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
  token: "tok-1" as string | undefined,
  accessToken: "access" as string | null,
};
const mockReplace = vi.fn();
const mockAccept = vi.fn();

vi.mock("expo-router", () => ({
  useLocalSearchParams: () => ({ token: state.token }),
  useRouter: () => ({ replace: mockReplace }),
}));
vi.mock("lucide-react-native", () => ({
  AlertCircle: () => null,
  CheckCircle: () => null,
}));
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ accessToken: state.accessToken }),
}));
vi.mock("@/lib/hooks/useCollaborators", () => ({
  useAcceptInvite: () => ({ acceptInvite: mockAccept }),
}));

import AcceptInviteScreen from "../invite";

async function accept() {
  await act(async () => {
    fireEvent.click(screen.getByTestId("invite-accept"));
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  state.token = "tok-1";
  state.accessToken = "access";
});

describe("AcceptInviteScreen", () => {
  it("says the link is incomplete when it carries no code", () => {
    state.token = undefined;
    render(createElement(AcceptInviteScreen));
    expect(
      screen.getByRole("heading", { name: "This link is incomplete" }),
    ).toBeInTheDocument();
    expect(screen.queryByTestId("invite-accept")).toBeNull();
    fireEvent.click(screen.getByTestId("invite-home"));
    expect(mockReplace).toHaveBeenCalledWith("/(tabs)");
  });

  it("asks a signed-out visitor to sign in, and accepts nothing", () => {
    state.accessToken = null;
    render(createElement(AcceptInviteScreen));
    expect(
      screen.getByText("Sign in to accept this invite and join the trip."),
    ).toBeInTheDocument();
    expect(screen.queryByTestId("invite-accept")).toBeNull();
    fireEvent.click(screen.getByTestId("invite-sign-in"));
    expect(mockReplace).toHaveBeenCalledWith("/(tabs)");
    expect(mockAccept).not.toHaveBeenCalled();
  });

  it("joins the trip and offers to open it", async () => {
    mockAccept.mockResolvedValueOnce({
      trip: { id: "trip-9", title: "Lisbon" },
    });
    render(createElement(AcceptInviteScreen));
    await accept();
    expect(mockAccept).toHaveBeenCalledWith("tok-1");
    await waitFor(() =>
      expect(screen.getByText('You\'ve joined "Lisbon".')).toBeInTheDocument(),
    );
    fireEvent.click(screen.getByTestId("invite-open-trip"));
    expect(mockReplace).toHaveBeenCalledWith("/trips/trip-9");
  });

  it.each([
    ["expired", "This invite has expired. Ask the trip owner for a new one."],
    ["already_accepted", "You've already accepted this invite."],
    [
      "wrong_account",
      "This invite was sent to a different email address than the one you're signed in with.",
    ],
    [
      "not_found",
      "This invite link isn't valid any more. Ask the trip's owner for a new one.",
    ],
    ["anything else", "Something went wrong. Please try again."],
  ])(
    "explains a refusal (%s) and lets them try again",
    async (reason, text) => {
      mockAccept.mockRejectedValueOnce(new Error(reason));
      render(createElement(AcceptInviteScreen));
      await accept();
      await waitFor(() =>
        expect(screen.getByTestId("invite-error")).toHaveTextContent(text),
      );
      expect(screen.getByTestId("invite-accept")).not.toBeDisabled();
    },
  );

  it("cannot be accepted twice while the first answer is out", async () => {
    mockAccept.mockReturnValue(new Promise(() => {}));
    render(createElement(AcceptInviteScreen));
    const button = screen.getByTestId("invite-accept");
    // Both presses land before the button has re-rendered as disabled.
    await act(async () => {
      fireEvent.click(button);
      fireEvent.click(button);
    });
    expect(mockAccept).toHaveBeenCalledTimes(1);
    expect(button).toBeDisabled();
    expect(button).toHaveTextContent("Joining…");
  });
});
