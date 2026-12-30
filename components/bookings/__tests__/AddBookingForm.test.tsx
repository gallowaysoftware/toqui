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
  ImagePlus: () => null,
  Plus: () => null,
  X: () => null,
}));
const pictureFromFile = vi.fn();
vi.mock("@/lib/pictures", async (original) => {
  const real = await original<typeof import("@/lib/pictures")>();
  return {
    ...real,
    openFiles: (files: File[], room: number) =>
      real.openEach(files, room, pictureFromFile),
  };
});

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
    leftOut?: boolean;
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
  leftOut: extra.leftOut ?? false,
});

beforeEach(() => {
  vi.clearAllMocks();
  ingest.isPending = false;
  pictureFromFile.mockImplementation(async (file: File) => ({
    name: file.name,
    data: new TextEncoder().encode(file.name),
    preview: `data:image/jpeg;base64,${btoa(file.name)}`,
  }));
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
      [{ tripId: "trip-1", type: 0, rawText: "Hyatt confirmation 40023B", pictures: [] }],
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
      "Hyatt Regency was changed by hand, so nothing about it changed.",
    );
  });

  describe("pictures", () => {
    const files = (...names: string[]) =>
      names.map((name) => new File(["x"], name, { type: "image/png" }));
    const pick = async (...names: string[]) => {
      await act(async () => {
        fireEvent.change(screen.getByTestId("booking-picture-input"), {
          target: { files: files(...names) },
        });
      });
    };
    const shown = () =>
      screen
        .queryAllByTestId(/^booking-picture-remove-/)
        .map((n) => n.getAttribute("aria-label"));
    const sent = () =>
      ingest.mutateAsync.mock.calls[0][0].pictures.map((data: Uint8Array) =>
        new TextDecoder().decode(data),
      );

    it("sends pictures without any text, then lets go of them", async () => {
      ingest.mutateAsync.mockResolvedValueOnce(answer({ title: "Museum" }));
      render(form());
      await pick("front.png", "back.png");
      expect(shown()).toEqual(["Remove front.png", "Remove back.png"]);
      await press();
      expect(sent()).toEqual(["front.png", "back.png"]);
      expect(ingest.mutateAsync.mock.calls[0][0].rawText).toBe("");
      expect(screen.getByTestId("booking-added")).toHaveTextContent("Museum");
      expect(shown()).toEqual([]);
    });

    it("leaves out one that was removed", async () => {
      ingest.mutateAsync.mockResolvedValueOnce(answer({ title: "Museum" }));
      render(form());
      await pick("a.png", "b.png");
      fireEvent.click(screen.getByTestId("booking-picture-remove-0"));
      await press();
      expect(sent()).toEqual(["b.png"]);
    });

    it("keeps five at most, and says so", async () => {
      render(form());
      await pick("1", "2", "3");
      await pick("4", "5", "6");
      expect(shown()).toHaveLength(5);
      expect(screen.getByTestId("booking-picture-problem")).toHaveTextContent(
        "5 pictures at a time is the most.",
      );
      expect(screen.getByTestId("booking-add-picture")).toBeDisabled();
    });

    it("names a file that is no picture, and keeps the others", async () => {
      pictureFromFile.mockRejectedValueOnce(new Error("cannot decode"));
      render(form());
      await pick("photo.heic", "ticket.png");
      expect(screen.getByTestId("booking-picture-problem")).toHaveTextContent(
        "This can't be used as a picture: photo.heic.",
      );
      expect(shown()).toEqual(["Remove ticket.png"]);
    });

    it("says so when files are left out, whatever else is wrong", async () => {
      pictureFromFile.mockRejectedValueOnce(new Error("cannot decode"));
      render(form());
      await pick("bad", "1", "2", "3", "4", "5", "6");
      expect(shown()).toHaveLength(5);
      const said = screen.getByTestId("booking-picture-problem");
      expect(said).toHaveTextContent("bad");
      expect(said).toHaveTextContent("5 pictures at a time");
    });

    it("holds on to a refusal until the next add, removal or send", async () => {
      const refuse = () =>
        pictureFromFile.mockRejectedValueOnce(new Error("cannot decode"));
      const problem = () => screen.queryByTestId("booking-picture-problem");
      ingest.mutateAsync.mockResolvedValue(answer({ title: "Kayak" }));
      render(form());
      refuse();
      await act(async () => {
        void give("drop", ["ticket.pdf"]);
        void give("drop", ["b.png"]);
      });
      expect(shown()).toEqual(["Remove b.png"]);
      expect(problem()).toHaveTextContent("ticket.pdf");
      await press();
      expect(problem()).toBeNull();

      refuse();
      await pick("bad", "c.png");
      expect(problem()).toHaveTextContent("bad");
      fireEvent.click(screen.getByTestId("booking-picture-remove-0"));
      expect(problem()).toBeNull();
    });

    it("keeps what is pasted while others are opening or being sent", async () => {
      let open = (_: unknown) => {};
      pictureFromFile.mockReturnValueOnce(new Promise((done) => (open = done)));
      render(form());
      await pick("a.png");
      await give("paste", ["b.png"]);
      await act(async () =>
        open({ name: "a.png", data: new Uint8Array(1), preview: "data:," }),
      );
      expect(shown()).toEqual(["Remove a.png", "Remove b.png"]);

      let reply = (_: unknown) => {};
      ingest.mutateAsync.mockReturnValueOnce(
        new Promise((done) => (reply = done)),
      );
      await press();
      await give("drop", ["c.png"]);
      await act(async () => reply(answer({ title: "Museum" })));
      expect(sent()).toHaveLength(2);
      expect(shown()).toEqual(["Remove c.png"]);
    });

    it("says that something had no booking in it, where another had", async () => {
      ingest.mutateAsync.mockResolvedValueOnce(
        answer({ title: "Kayak" }, { leftOut: true }),
      );
      render(form());
      await pick("a.png", "b.png");
      await press();
      expect(screen.getByTestId("booking-left-out")).toHaveTextContent(
        "Part of what you added had no booking in it and was left out.",
      );
    });

    it("cannot be sent before the pictures are open", async () => {
      pictureFromFile.mockReturnValue(new Promise(() => {}));
      render(form());
      paste("Museum");
      await pick("a.png");
      expect(screen.getByTestId("booking-add")).toBeDisabled();
      expect(screen.getByTestId("booking-add-picture")).toHaveTextContent(
        "Opening…",
      );
    });

    it.each([
      [Code.InvalidArgument, "No booking could be read from that"],
      [Code.Unavailable, "That couldn't be read just now."],
      [Code.FailedPrecondition, "One of the pictures can't be used."],
      [Code.DeadlineExceeded, "The pictures took too long to send."],
    ])("speaks of pictures when they fail, and keeps them", async (code, text) => {
      ingest.mutateAsync.mockRejectedValueOnce(new ConnectError("no", code));
      render(form());
      await pick("a.png");
      await press();
      expect(screen.getByTestId("booking-add-error")).toHaveTextContent(text);
      expect(shown()).toEqual(["Remove a.png"]);
    });

    const give = async (
      type: "paste" | "drop" | "dragover",
      names: string[],
      text = "",
    ) => {
      const event = new Event(type, { bubbles: true, cancelable: true });
      Object.assign(event, {
        [type === "paste" ? "clipboardData" : "dataTransfer"]: {
          files: files(...names),
          types: names.length ? ["Files"] : ["text/plain"],
          getData: () => text,
        },
      });
      await act(async () => {
        screen.getByTestId("booking-text").dispatchEvent(event);
      });
      return event.defaultPrevented;
    };

    it("takes a screenshot pasted into the text, or dropped on the form", async () => {
      render(form());
      expect(await give("paste", ["shot.png"])).toBe(true);
      expect(await give("drop", ["ticket.png"])).toBe(true);
      expect(await give("paste", ["file.png"], "file.png")).toBe(true);
      expect(shown()).toEqual([
        "Remove shot.png",
        "Remove ticket.png",
        "Remove file.png",
      ]);
    });

    it("keeps the browser from opening a file dropped on the form", async () => {
      pictureFromFile.mockRejectedValueOnce(new Error("cannot decode"));
      render(form());
      expect(await give("dragover", ["ticket.pdf"])).toBe(true);
      expect(await give("dragover", [], "Hyatt")).toBe(false);
      expect(await give("drop", ["ticket.pdf"])).toBe(true);
      expect(screen.getByTestId("booking-picture-problem")).toHaveTextContent(
        "ticket.pdf",
      );
    });

    it("leaves pasted text alone, also with a picture of itself", async () => {
      render(form());
      expect(await give("paste", [], "Hyatt")).toBe(false);
      expect(await give("paste", ["cells.png"], "Hyatt")).toBe(false);
      expect(await give("drop", [], "Hyatt")).toBe(false);
      expect(shown()).toEqual([]);
    });
  });
});
