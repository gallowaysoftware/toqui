import { describe, it, expect, vi, beforeEach } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import "@/lib/i18n";

const LINK = "https://app.test/shared/tok123";

const sharing = {
  data: undefined as { link: string | null } | undefined,
  isError: false,
  refetch: vi.fn(),
};
const mutation = () => ({
  mutateAsync: vi.fn(() => Promise.resolve()),
  reset: vi.fn(),
  isPending: false,
  isError: false,
  isSuccess: false,
});
const start = mutation();
const stop = mutation();
const copyText = vi.fn();
vi.mock("@/lib/hooks/useTripSharing", () => ({
  useTripSharing: () => sharing,
  useStartSharing: () => start,
  useStopSharing: () => stop,
  copyText: (text: string) => copyText(text),
}));
const mockConfirm = vi.fn();
vi.mock("@/lib/confirm", () => ({
  confirmDestructive: (opts: unknown) => mockConfirm(opts),
}));
vi.mock("lucide-react-native", () => ({
  AlertCircle: () => null,
  CheckCircle: () => null,
}));

import { TripSharingSection } from "../TripSharingSection";

const show = () =>
  render(createElement(TripSharingSection, { tripId: "trip-1" }));
const press = (testID: string) =>
  act(async () => {
    fireEvent.click(screen.getByTestId(testID));
  });

beforeEach(() => {
  vi.clearAllMocks();
  Object.assign(sharing, { data: undefined, isError: false });
  for (const m of [start, stop])
    Object.assign(m, { isPending: false, isError: false, isSuccess: false });
  mockConfirm.mockResolvedValue(true);
  copyText.mockResolvedValue(undefined);
});

describe("TripSharingSection", () => {
  it("says who a link lets in, whatever the state", () => {
    show();
    expect(
      screen.getByRole("heading", { level: 2, name: "Share by link" }),
    ).toBeTruthy();
    expect(
      screen.getByText(
        /^Anyone with the link can see .* without signing in\.$/,
      ),
    ).toBeTruthy();
  });

  it("offers neither action until it knows whether the trip is shared", () => {
    show();
    expect(screen.queryByText("Not shared")).toBeNull();
    expect(screen.queryByTestId("trip-sharing-start")).toBeNull();
    expect(screen.queryByTestId("trip-sharing-stop")).toBeNull();
  });

  it("offers a retry when the state cannot be read", async () => {
    sharing.isError = true;
    show();
    expect(screen.getByTestId("trip-sharing-load-error")).toHaveTextContent(
      "Couldn't check whether this trip is shared.",
    );
    expect(screen.queryByTestId("trip-sharing-start")).toBeNull();
    await press("trip-sharing-retry");
    expect(sharing.refetch).toHaveBeenCalledTimes(1);
  });

  it("does not pass off an older answer as the state once a read has failed", () => {
    sharing.data = { link: null };
    sharing.isError = true;
    const view = show();
    expect(screen.queryByText("Not shared")).toBeNull();
    expect(screen.queryByTestId("trip-sharing-start")).toBeNull();
    expect(screen.getByTestId("trip-sharing-load-error")).toBeTruthy();

    sharing.data = { link: LINK };
    view.rerender(createElement(TripSharingSection, { tripId: "trip-1" }));
    expect(screen.queryByText("Shared")).toBeNull();
    expect(screen.queryByTestId("trip-sharing-link")).toBeNull();
    expect(screen.getByTestId("trip-sharing-retry")).toBeTruthy();
  });

  describe("a trip that is not shared", () => {
    beforeEach(() => {
      sharing.data = { link: null };
    });

    it("says so and shows no link", () => {
      show();
      expect(screen.getByText("Not shared")).toBeTruthy();
      expect(screen.queryByTestId("trip-sharing-link")).toBeNull();
      expect(screen.queryByTestId("trip-sharing-stop")).toBeNull();
    });

    it("asks before making the link, saying what it opens up", async () => {
      show();
      await press("trip-sharing-start");
      expect(mockConfirm).toHaveBeenCalledTimes(1);
      const asked = mockConfirm.mock.calls[0]![0];
      expect(asked).toMatchObject({
        title: "Share this trip by link?",
        confirmLabel: "Create link",
        cancelLabel: "Cancel",
        destructive: false,
      });
      expect(asked.message).toMatch(
        /^Anyone with the link will be able to see/,
      );
      expect(start.mutateAsync).toHaveBeenCalledTimes(1);
    });

    it("makes no link on a no", async () => {
      mockConfirm.mockResolvedValue(false);
      show();
      await press("trip-sharing-start");
      expect(start.mutateAsync).not.toHaveBeenCalled();
    });

    it("says so when the link cannot be made", async () => {
      start.mutateAsync.mockRejectedValueOnce(new Error("500"));
      const view = show();
      await press("trip-sharing-start");
      start.isError = true;
      view.rerender(createElement(TripSharingSection, { tripId: "trip-1" }));
      expect(screen.getByTestId("trip-sharing-start-error")).toHaveTextContent(
        "The link couldn't be created.",
      );
    });

    it("waits out a request before taking another press", () => {
      start.isPending = true;
      show();
      expect(screen.getByTestId("trip-sharing-start")).toBeDisabled();
      expect(screen.getByTestId("trip-sharing-start")).toHaveTextContent(
        "Creating link…",
      );
    });
  });

  describe("a shared trip", () => {
    beforeEach(() => {
      sharing.data = { link: LINK };
    });

    it("says so and shows the link", () => {
      show();
      expect(screen.getByText("Shared")).toBeTruthy();
      expect(screen.getByLabelText("Public link")).toHaveTextContent(LINK);
      expect(screen.queryByTestId("trip-sharing-start")).toBeNull();
    });

    it("copies the link and says so", async () => {
      show();
      await press("trip-sharing-copy");
      expect(copyText).toHaveBeenCalledWith(LINK);
      expect(screen.getByTestId("trip-sharing-copy-outcome")).toHaveTextContent(
        "Link copied",
      );
    });

    it("says how to copy by hand when the clipboard refuses", async () => {
      copyText.mockRejectedValueOnce(new Error("denied"));
      show();
      await press("trip-sharing-copy");
      expect(screen.getByTestId("trip-sharing-copy-outcome")).toHaveTextContent(
        "Select it above and copy it by hand.",
      );
    });

    it("asks before stopping, saying the link dies for everyone", async () => {
      show();
      await press("trip-sharing-stop");
      expect(mockConfirm).toHaveBeenCalledTimes(1);
      const asked = mockConfirm.mock.calls[0]![0];
      expect(asked).toMatchObject({
        title: "Stop sharing this trip?",
        confirmLabel: "Stop sharing",
        cancelLabel: "Cancel",
      });
      expect(asked.destructive).toBeUndefined();
      expect(asked.message).toMatch(
        /^The link will stop working for everyone who has it\./,
      );
      expect(stop.mutateAsync).toHaveBeenCalledTimes(1);
    });

    it("leaves the link alone on a no", async () => {
      mockConfirm.mockResolvedValue(false);
      show();
      await press("trip-sharing-stop");
      expect(stop.mutateAsync).not.toHaveBeenCalled();
      expect(screen.getByTestId("trip-sharing-link")).toHaveTextContent(LINK);
    });

    it("asks once however often Stop is pressed while the question is up", async () => {
      let answer: (agreed: boolean) => void = () => {};
      mockConfirm.mockReturnValue(
        new Promise<boolean>((resolve) => (answer = resolve)),
      );
      show();
      await press("trip-sharing-stop");
      await press("trip-sharing-stop");
      expect(mockConfirm).toHaveBeenCalledTimes(1);
      await act(async () => answer(true));
      expect(stop.mutateAsync).toHaveBeenCalledTimes(1);
    });

    it("says the link shown still works when stopping fails", async () => {
      stop.mutateAsync.mockRejectedValueOnce(new Error("500"));
      const view = show();
      await press("trip-sharing-stop");
      stop.isError = true;
      view.rerender(createElement(TripSharingSection, { tripId: "trip-1" }));
      expect(screen.getByTestId("trip-sharing-stop-error")).toHaveTextContent(
        "While the link is shown here it still works",
      );
      expect(screen.getByTestId("trip-sharing-link")).toHaveTextContent(LINK);
    });

    it("confirms it is off once stopped, with the link gone from the screen", async () => {
      const view = show();
      await press("trip-sharing-copy");
      await press("trip-sharing-stop");
      sharing.data = { link: null };
      stop.isSuccess = true;
      view.rerender(createElement(TripSharingSection, { tripId: "trip-1" }));
      expect(screen.getByTestId("trip-sharing-stopped")).toHaveTextContent(
        "Sharing is off. The old link no longer works.",
      );
      expect(screen.getByText("Not shared")).toBeTruthy();
      expect(screen.queryByTestId("trip-sharing-link")).toBeNull();
      expect(screen.queryByTestId("trip-sharing-copy-outcome")).toBeNull();
      expect(screen.queryByText(LINK)).toBeNull();
    });
  });
});
