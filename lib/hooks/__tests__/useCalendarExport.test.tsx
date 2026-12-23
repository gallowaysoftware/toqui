import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { act, renderHook, waitFor } from "@testing-library/react";
import {
  QueryClient,
  QueryClientProvider,
  onlineManager,
} from "@tanstack/react-query";
import { createElement, type ReactNode } from "react";

const download = vi.fn();
vi.mock("@/lib/export/calendar-export", () => ({
  downloadTripCalendar: (...args: unknown[]) => download(...args),
}));
const refreshTokens = vi.fn();
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ accessToken: "token", refreshTokens }),
}));

import { useCalendarExport } from "../useCalendarExport";

const mexico = { id: "trip-1", title: "Mexico" };
const lisbon = { id: "trip-2", title: "Lisbon" };
const wrapper = ({ children }: { children: ReactNode }) =>
  createElement(QueryClientProvider, { client: new QueryClient() }, children);
const useWith = (trip: typeof mexico | undefined) =>
  renderHook(
    (props: { trip: typeof mexico | undefined }) =>
      useCalendarExport(props.trip),
    { wrapper, initialProps: { trip } },
  );
const use = () => useWith(mexico);

beforeEach(() => vi.clearAllMocks());
afterEach(() => onlineManager.setOnline(true));

describe("useCalendarExport", () => {
  it("downloads the trip's calendar as the signed-in user and has nothing to say when it saves", async () => {
    download.mockResolvedValue("saved");
    const { result } = use();
    expect(result.current.problem).toBeNull();
    act(() => result.current.start());

    await waitFor(() =>
      expect(download).toHaveBeenCalledWith(mexico, "token", refreshTokens),
    );
    await waitFor(() => expect(result.current.isPending).toBe(false));
    expect(result.current.problem).toBeNull();
  });

  it("is under way from the press until the download settles", async () => {
    let finish: (result: string) => void = () => {};
    download.mockReturnValue(new Promise((resolve) => (finish = resolve)));
    const { result } = use();
    act(() => result.current.start());
    await waitFor(() => expect(result.current.isPending).toBe(true));

    await act(async () => finish("saved"));
    await waitFor(() => expect(result.current.isPending).toBe(false));
  });

  it("reports a calendar with nothing in it", async () => {
    download.mockResolvedValue("empty");
    const { result } = use();
    act(() => result.current.start());
    await waitFor(() => expect(result.current.problem).toBe("empty"));
  });

  it("reports a failed download, and drops that on a try that works", async () => {
    download.mockRejectedValueOnce(new Error("calendar export failed: 500"));
    const { result } = use();
    act(() => result.current.start());
    await waitFor(() => expect(result.current.problem).toBe("failed"));

    download.mockResolvedValue("saved");
    act(() => result.current.start());
    await waitFor(() => expect(result.current.problem).toBeNull());
  });

  it("replaces an empty calendar's report with a later failure's", async () => {
    download.mockResolvedValueOnce("empty");
    const { result } = use();
    act(() => result.current.start());
    await waitFor(() => expect(result.current.problem).toBe("empty"));

    download.mockRejectedValueOnce(new Error("calendar export failed: 500"));
    act(() => result.current.start());
    await waitFor(() => expect(result.current.problem).toBe("failed"));
  });

  it("does not carry one trip's report to another", async () => {
    download.mockResolvedValue("empty");
    const { result, rerender } = use();
    act(() => result.current.start());
    await waitFor(() => expect(result.current.problem).toBe("empty"));

    rerender({ trip: lisbon });
    await waitFor(() => expect(result.current.problem).toBeNull());
  });

  it("fails at once when the browser says it is offline, with no download waiting for a connection", async () => {
    onlineManager.setOnline(false);
    download.mockRejectedValue(new TypeError("Failed to fetch"));
    const { result } = use();
    act(() => result.current.start());
    await waitFor(() => expect(result.current.problem).toBe("failed"));
    expect(download).toHaveBeenCalledTimes(1);
  });

  it("fails without a request when there is no trip", async () => {
    const { result } = useWith(undefined);
    act(() => result.current.start());
    await waitFor(() => expect(result.current.problem).toBe("failed"));
    expect(download).not.toHaveBeenCalled();
  });
});
