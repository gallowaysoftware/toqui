import { describe, it, expect, vi, beforeEach } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import "@/lib/i18n";

const ingest = { mutateAsync: vi.fn(), isPending: false };
vi.mock("@/lib/hooks/useBookings", () => ({
  useIngestBooking: () => ingest,
}));
vi.mock("lucide-react-native", () => ({
  AlertCircle: () => null,
  CheckCircle: () => null,
  Plus: () => null,
}));

import { AddBookingForm } from "../AddBookingForm";

const form = (props: { disabled?: boolean; autoFocus?: boolean } = {}) =>
  createElement(AddBookingForm, { tripId: "trip-1", ...props });
const paste = (text: string) =>
  fireEvent.change(screen.getByTestId("booking-text"), {
    target: { value: text },
  });
const press = async () => {
  await act(async () => {
    fireEvent.click(screen.getByTestId("booking-add"));
  });
};
const answer = (
  booking: { title?: string; provider?: string; closedToMails?: boolean },
  extra: {
    wasUpdated?: boolean;
    matchedExisting?: boolean;
    conflicts?: { message: string }[];
  } = {},
) => ({
  ingested: [
    {
      booking,
      wasUpdated: extra.wasUpdated ?? false,
      matchedExisting: extra.matchedExisting ?? false,
    },
  ],
  conflicts: extra.conflicts ?? [],
});

beforeEach(() => {
  vi.clearAllMocks();
  ingest.isPending = false;
});

describe("AddBookingForm", () => {
  it("has nothing to add until something is pasted", () => {
    render(form());
    expect(screen.getByTestId("booking-add")).toBeDisabled();
    paste("   ");
    expect(screen.getByTestId("booking-add")).toBeDisabled();
    paste("Hyatt confirmation");
    expect(screen.getByTestId("booking-add")).not.toBeDisabled();
  });

  it("sends the trimmed text for the server to work out the kind, then names what was added", async () => {
    ingest.mutateAsync.mockResolvedValueOnce(
      answer({ title: "Hyatt Regency" }),
    );
    render(form());
    paste("  Hyatt confirmation 40023B \n");
    await press();

    expect(ingest.mutateAsync.mock.calls).toEqual([
      [{ tripId: "trip-1", type: 0, rawText: "Hyatt confirmation 40023B" }],
    ]);
    expect(screen.getByTestId("booking-added")).toHaveTextContent(
      "Added: Hyatt Regency.",
    );
    expect(screen.getByTestId("booking-text")).toHaveValue("");
  });

  it("names every booking of a text that confirms several", async () => {
    ingest.mutateAsync.mockResolvedValueOnce({
      ingested: [
        ...answer({ title: "Flight YOW → CUN" }).ingested,
        ...answer({ title: "Hacienda" }, { matchedExisting: true }).ingested,
      ],
      conflicts: [],
    });
    render(form());
    paste("Your package");
    await press();
    expect(
      screen.getAllByTestId("booking-added").map((n) => n.textContent),
    ).toEqual([
      "Added: Flight YOW → CUN.",
      "You already have this booking: Hacienda. It was left as it is.",
    ]);
  });

  it("says so when the text matched a booking already there", async () => {
    ingest.mutateAsync.mockResolvedValueOnce(
      answer(
        { title: "", provider: "Air Canada" },
        { wasUpdated: true, matchedExisting: true },
      ),
    );
    render(form());
    paste("AC 1234");
    await press();
    expect(screen.getByTestId("booking-added")).toHaveTextContent(
      "Updated a booking you already had: Air Canada.",
    );
  });

  it("says a booking was left alone when the text matched one the server would not overwrite", async () => {
    ingest.mutateAsync.mockResolvedValueOnce(
      answer({ title: "Hyatt" }, { matchedExisting: true }),
    );
    render(form());
    paste("Hyatt");
    await press();
    expect(screen.getByTestId("booking-added")).toHaveTextContent(
      "You already have this booking: Hyatt. It was left as it is.",
    );
  });

  it("names a booking with neither title nor provider", async () => {
    ingest.mutateAsync.mockResolvedValueOnce(answer({}));
    render(form());
    paste("something");
    await press();
    expect(screen.getByTestId("booking-added")).toHaveTextContent(
      "Added: Untitled booking.",
    );
  });

  it("passes on what the server noticed about the trip", async () => {
    ingest.mutateAsync.mockResolvedValueOnce(
      answer(
        { title: "Hyatt" },
        {
          wasUpdated: true,
          conflicts: [
            { message: "Check-in is before your flight lands." },
            { message: "" },
            { message: "Check-in is before your flight lands." },
          ],
        },
      ),
    );
    render(form());
    paste("Hyatt");
    await press();
    const warnings = screen.getAllByTestId("booking-conflict");
    expect(warnings).toHaveLength(1);
    expect(warnings[0]).toHaveTextContent(
      "Check-in is before your flight lands.",
    );
  });

  it.each([
    [
      new ConnectError("editor access required", Code.PermissionDenied),
      "Only the trip's owner and editors can add bookings.",
    ],
    [
      new ConnectError("no booking found in the text", Code.InvalidArgument),
      "There's no booking in that text, so nothing was added.",
    ],
    [
      new ConnectError("an error occurred", Code.Unavailable),
      "That couldn't be read as a booking. Check the text, or try again in a moment.",
    ],
    [
      new ConnectError("too many requests", Code.ResourceExhausted),
      "The booking couldn't be added. Please try again.",
    ],
    [
      new TypeError("Failed to fetch"),
      "The booking couldn't be added. Please try again.",
    ],
  ])(
    "explains a failure in its own words and keeps the text (%#)",
    async (err, text) => {
      ingest.mutateAsync.mockRejectedValueOnce(err);
      render(form());
      paste("Hyatt confirmation");
      await press();
      expect(screen.getByTestId("booking-add-error").textContent).toBe(text);
      expect(screen.getByTestId("booking-text")).toHaveValue(
        "Hyatt confirmation",
      );
      expect(screen.queryByTestId("booking-added")).toBeNull();
    },
  );

  it("clears the last outcome when another goes out", async () => {
    ingest.mutateAsync.mockResolvedValueOnce(answer({ title: "Hyatt" }));
    render(form());
    paste("Hyatt");
    await press();
    expect(screen.getByTestId("booking-added")).toBeInTheDocument();

    ingest.mutateAsync.mockReturnValueOnce(new Promise(() => {}));
    paste("Air Canada");
    await press();
    expect(screen.queryByTestId("booking-added")).toBeNull();
  });

  it("adds once when pressed twice before the first answer", async () => {
    ingest.mutateAsync.mockReturnValue(new Promise(() => {}));
    render(form());
    paste("Hyatt");
    await act(async () => {
      fireEvent.click(screen.getByTestId("booking-add"));
      fireEvent.click(screen.getByTestId("booking-add"));
    });
    expect(ingest.mutateAsync).toHaveBeenCalledTimes(1);
  });

  it("holds the text and the button while the server reads", () => {
    const { rerender } = render(form());
    paste("Hyatt");
    ingest.isPending = true;
    rerender(form());
    expect(screen.getByTestId("booking-text")).toHaveAttribute("readonly");
    expect(screen.getByTestId("booking-add")).toBeDisabled();
    expect(screen.getByTestId("booking-add")).toHaveTextContent("Reading…");
  });

  it("sends nothing when told it cannot", async () => {
    render(form({ disabled: true }));
    paste("Hyatt");
    expect(screen.getByTestId("booking-add")).toBeDisabled();
    await press();
    expect(ingest.mutateAsync).not.toHaveBeenCalled();
  });

  it("stops at the length the server takes, and says so when the text reaches it", () => {
    render(form());
    expect(screen.getByTestId("booking-text")).toHaveAttribute(
      "maxlength",
      "50000",
    );
    paste("x".repeat(49999));
    expect(screen.queryByText(/as much text as fits/)).toBeNull();
    paste("x".repeat(50000));
    expect(screen.getByText(/as much text as fits/)).toBeInTheDocument();
  });

  it("takes the cursor only when asked", () => {
    const { unmount } = render(form());
    expect(screen.getByTestId("booking-text")).not.toHaveFocus();
    unmount();
    render(form({ autoFocus: true }));
    expect(screen.getByTestId("booking-text")).toHaveFocus();
  });

  it("says why a booking whose times the person set was left alone", async () => {
    ingest.mutateAsync.mockResolvedValueOnce(
      answer(
        { title: "Hyatt Regency", closedToMails: true },
        { matchedExisting: true },
      ),
    );
    render(form());
    paste("Hyatt changed");
    await press();
    expect(screen.getByTestId("booking-added")).toHaveTextContent(
      "You set the times of Hyatt Regency yourself, so this email changed nothing.",
    );
  });
});
