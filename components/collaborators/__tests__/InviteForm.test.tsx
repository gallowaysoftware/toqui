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

const { HttpError } = vi.hoisted(() => ({
  HttpError: class extends Error {
    constructor(
      message: string,
      readonly status: number,
    ) {
      super(message);
    }
  },
}));
const invite = { mutateAsync: vi.fn(), isPending: false };
vi.mock("@/lib/hooks/useCollaborators", () => ({
  useInviteCollaborator: () => invite,
  HttpError,
}));
vi.mock("lucide-react-native", () => ({
  AlertCircle: () => null,
  CheckCircle: () => null,
  Copy: () => null,
  Send: () => null,
}));
const nativeCopy = vi.fn();
vi.mock("expo-clipboard", () => ({
  setStringAsync: (text: string) => nativeCopy(text),
}));

import { Platform } from "react-native";
import { InviteForm } from "../InviteForm";

const form = (full = false) =>
  createElement(InviteForm, { tripId: "trip-1", full });
const sentTo = (email: string) => ({
  emailSent: true,
  collaborator: { email },
});
const unsent = (acceptUrl?: string) => ({
  emailSent: false,
  acceptUrl,
  collaborator: { email: "ada@example.test" },
});

const writeText = vi.fn();

function type(address: string) {
  fireEvent.change(screen.getByTestId("invite-email"), {
    target: { value: address },
  });
}
async function send() {
  await act(async () => {
    fireEvent.click(screen.getByTestId("invite-send"));
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  invite.isPending = false;
  Object.assign(navigator, { clipboard: { writeText } });
});

describe("InviteForm", () => {
  it("refuses something that is not an email address without asking the server", async () => {
    render(form());
    type("not an address");
    await send();
    expect(screen.getByTestId("invite-error")).toHaveTextContent(
      "Enter an email address like name@example.com.",
    );
    expect(invite.mutateAsync).not.toHaveBeenCalled();
  });

  it("invites the trimmed address with the chosen role and says who it went to", async () => {
    invite.mutateAsync.mockResolvedValueOnce(sentTo("ada@example.test"));
    render(form());
    type("  Ada@Example.test ");
    fireEvent.click(screen.getByTestId("invite-role-viewer"));
    expect(
      screen.getByText("Viewers can read the plan but not change it."),
    ).toBeInTheDocument();
    await send();

    expect(invite.mutateAsync.mock.calls).toEqual([
      [{ tripId: "trip-1", email: "Ada@Example.test", role: "viewer" }],
    ]);
    await waitFor(() =>
      expect(screen.getByTestId("invite-sent")).toHaveTextContent(
        "Invite sent to ada@example.test.",
      ),
    );
    expect(screen.getByTestId("invite-email")).toHaveValue("");
  });

  it("invites as an editor unless told otherwise", async () => {
    invite.mutateAsync.mockResolvedValueOnce(sentTo("ada@example.test"));
    render(form());
    type("ada@example.test");
    await send();
    expect(invite.mutateAsync.mock.calls[0]![0].role).toBe("editor");
  });

  it("shows the link to pass on, and copies it, when no email went out", async () => {
    const url = "https://app.example.test/trips/invite?token=abc";
    invite.mutateAsync.mockResolvedValueOnce(unsent(url));
    render(form());
    type("ada@example.test");
    await send();

    await waitFor(() =>
      expect(screen.getByTestId("invite-link")).toHaveTextContent(url),
    );
    expect(screen.queryByTestId("invite-sent")).toBeNull();
    await act(async () => {
      fireEvent.click(screen.getByTestId("invite-copy"));
    });
    expect(writeText).toHaveBeenCalledWith(url);
    expect(screen.getByTestId("invite-copy")).toHaveTextContent("Link copied");
  });

  it("does not claim the invite was sent when no email went out and no link came back", async () => {
    invite.mutateAsync.mockResolvedValueOnce(unsent());
    render(form());
    type("ada@example.test");
    await send();
    await waitFor(() =>
      expect(screen.getByTestId("invite-unsent")).toHaveTextContent(
        "The invite is ready, but its email couldn't be sent.",
      ),
    );
    expect(screen.queryByTestId("invite-sent")).toBeNull();
    expect(screen.queryByTestId("invite-link")).toBeNull();
  });

  it("shows the server's reason when the invite is refused, and keeps the address", async () => {
    invite.mutateAsync.mockRejectedValueOnce(
      new HttpError("this email has already been invited to this trip", 409),
    );
    render(form());
    type("ada@example.test");
    await send();
    await waitFor(() =>
      expect(screen.getByTestId("invite-error")).toHaveTextContent(
        "this email has already been invited to this trip",
      ),
    );
    expect(screen.getByTestId("invite-email")).toHaveValue("ada@example.test");
  });

  it("sends on Enter, but not while an invite is already out", async () => {
    invite.mutateAsync.mockResolvedValue(sentTo("ada@example.test"));
    const { rerender } = render(form());
    type("ada@example.test");
    invite.isPending = true;
    rerender(form());
    fireEvent.keyDown(screen.getByTestId("invite-email"), { key: "Enter" });
    expect(invite.mutateAsync).not.toHaveBeenCalled();
    expect(screen.getByTestId("invite-send")).toBeDisabled();

    invite.isPending = false;
    rerender(form());
    await act(async () => {
      fireEvent.keyDown(screen.getByTestId("invite-email"), { key: "Enter" });
    });
    expect(invite.mutateAsync).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["a network failure", new TypeError("Failed to fetch")],
    ["a server fault", new HttpError("internal error", 500)],
    ["a proxy's page", new HttpError("<html>Bad Gateway</html>", 502)],
  ])("puts %s in its own words, not the transport's", async (_what, err) => {
    invite.mutateAsync.mockRejectedValueOnce(err);
    render(form());
    type("ada@example.test");
    await send();
    await waitFor(() =>
      expect(screen.getByTestId("invite-error")).toHaveTextContent(
        /^The invite couldn't be sent\. Please try again\.$/,
      ),
    );
  });

  it("says to wait when invites are being sent too fast", async () => {
    invite.mutateAsync.mockRejectedValueOnce(
      new HttpError("rate limit exceeded", 429),
    );
    render(form());
    type("ada@example.test");
    await send();
    await waitFor(() =>
      expect(screen.getByTestId("invite-error")).toHaveTextContent(
        "Too many invites in a short time. Try again in a few minutes.",
      ),
    );
  });

  it("clears the last outcome, and the copied mark, when another invite goes out", async () => {
    invite.mutateAsync
      .mockResolvedValueOnce(unsent("https://app.example.test/one"))
      .mockResolvedValueOnce(unsent("https://app.example.test/two"));
    render(form());
    type("ada@example.test");
    await send();
    await act(async () => {
      fireEvent.click(screen.getByTestId("invite-copy"));
    });
    expect(screen.getByTestId("invite-copy")).toHaveTextContent("Link copied");

    type("bob@example.test");
    await send();
    expect(screen.getByTestId("invite-link")).toHaveTextContent(
      "https://app.example.test/two",
    );
    expect(screen.getByTestId("invite-copy")).toHaveTextContent("Copy link");

    let finish: (value: unknown) => void = () => {};
    invite.mutateAsync.mockReturnValueOnce(
      new Promise((resolve) => (finish = resolve)),
    );
    type("cy@example.test");
    await send();
    expect(screen.queryByTestId("invite-unsent")).toBeNull();
    await act(async () => finish(sentTo("cy@example.test")));
  });

  it("sends once when asked twice before the first answer", async () => {
    let finish: (value: unknown) => void = () => {};
    invite.mutateAsync.mockReturnValueOnce(
      new Promise((resolve) => (finish = resolve)),
    );
    render(form());
    type("ada@example.test");
    await act(async () => {
      fireEvent.click(screen.getByTestId("invite-send"));
      fireEvent.click(screen.getByTestId("invite-send"));
    });
    expect(invite.mutateAsync).toHaveBeenCalledTimes(1);
    await act(async () => finish(sentTo("ada@example.test")));
  });

  it("holds the address and the role while an invite is out", () => {
    invite.isPending = true;
    render(form());
    expect(screen.getByTestId("invite-email")).toHaveAttribute("readonly");
    expect(screen.getByTestId("invite-role-viewer")).toHaveAttribute(
      "aria-disabled",
      "true",
    );
  });

  it("says so when the link cannot be copied", async () => {
    invite.mutateAsync.mockResolvedValueOnce(
      unsent("https://app.example.test/x"),
    );
    Object.assign(navigator, { clipboard: undefined });
    render(form());
    type("ada@example.test");
    await send();
    await act(async () => {
      fireEvent.click(screen.getByTestId("invite-copy"));
    });
    expect(screen.getByTestId("invite-copy")).toHaveTextContent(
      "Couldn't copy: select the link above",
    );
  });

  it("copies through the phone's clipboard off the web", async () => {
    const url = "https://app.example.test/x";
    invite.mutateAsync.mockResolvedValueOnce(unsent(url));
    const web = Platform.OS;
    Platform.OS = "ios";
    try {
      render(form());
      type("ada@example.test");
      await send();
      await act(async () => {
        fireEvent.click(screen.getByTestId("invite-copy"));
      });
      expect(nativeCopy).toHaveBeenCalledWith(url);
      expect(writeText).not.toHaveBeenCalled();
    } finally {
      Platform.OS = web;
    }
  });

  it("drops the fields when the trip is full but keeps the outcome", async () => {
    invite.mutateAsync.mockResolvedValueOnce(
      unsent("https://app.example.test/x"),
    );
    const { rerender } = render(form());
    type("ada@example.test");
    await send();
    rerender(form(true));
    expect(screen.queryByTestId("invite-email")).toBeNull();
    expect(screen.queryByTestId("invite-send")).toBeNull();
    expect(screen.getByTestId("invite-link")).toBeInTheDocument();
    expect(
      screen.getByText("You've invited as many people as a trip allows (10)."),
    ).toBeInTheDocument();
  });

  it("drops a complaint about the address once there is no address field", async () => {
    const { rerender } = render(form());
    type("not an address");
    await send();
    expect(screen.getByTestId("invite-error")).toBeInTheDocument();
    rerender(form(true));
    expect(screen.queryByTestId("invite-error")).toBeNull();
  });
});
