import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { act, renderHook, waitFor } from "@testing-library/react";
import {
  QueryClient,
  QueryClientProvider,
  onlineManager,
} from "@tanstack/react-query";
import { createElement, type ReactNode } from "react";
import { Platform, Share } from "react-native";
import "@/lib/i18n";

const mockAuthFetch = vi.fn();
vi.mock("@/lib/authFetch", () => ({
  authFetch: (...args: unknown[]) => mockAuthFetch(...args),
}));
vi.mock("@/lib/config", () => ({
  getConfig: () => ({ apiUrl: "http://api.test" }),
  getPublicUrl: (path: string) => `https://app.test${path}`,
}));
const auth = { accessToken: "token" as string | null };
vi.mock("@/lib/auth", () => ({ useAuth: () => auth }));
const mockConfirm = vi.fn();
const mockNotice = vi.fn();
vi.mock("@/lib/confirm", () => ({
  confirmDestructive: (opts: unknown) => mockConfirm(opts),
  alertNotice: (opts: unknown) => mockNotice(opts),
}));
const nativeCopy = vi.fn();
vi.mock("expo-clipboard", () => ({
  setStringAsync: (text: string) => nativeCopy(text),
}));

import {
  useShareTrip,
  useStartSharing,
  useStopSharing,
  useTripSharing,
} from "../useTripSharing";

const STATUS = "http://api.test/api/trips/share?trip_id=trip-1";
const SHARE = "http://api.test/api/trips/share";
const UNSHARE = "http://api.test/api/trips/unshare";
const LINK = "https://app.test/shared/tok123";

const answer = (data: unknown, status = 200) => ({
  ok: status < 400,
  status,
  json: () => Promise.resolve(data),
});

/** The server as far as these hooks know it: one trip, shared or not. */
const server = { token: null as string | null, next: "tok123", down: false };
function serve() {
  mockAuthFetch.mockImplementation(
    (url: string, _token: string, options?: { method?: string }) => {
      if (server.down) return Promise.resolve(answer("nope", 500));
      if (url === STATUS && !options?.method)
        return Promise.resolve(
          answer(
            server.token
              ? { shared: true, share_token: server.token }
              : { shared: false },
          ),
        );
      if (url === SHARE && options?.method === "POST") {
        server.token ??= server.next;
        return Promise.resolve(answer({ share_token: server.token }));
      }
      if (url === UNSHARE && options?.method === "POST") {
        server.token = null;
        return Promise.resolve(answer({ status: "ok" }));
      }
      return Promise.resolve(answer("not found", 404));
    },
  );
}
const calls = (url: string, method?: string) =>
  mockAuthFetch.mock.calls.filter(
    ([to, , options]) => to === url && options?.method === method,
  );

function harness() {
  // The app's own freshness window (app/_layout.tsx), which sharing must not lean on.
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: 60_000 },
      mutations: { retry: false },
    },
  });
  const wrapper = ({ children }: { children: ReactNode }) =>
    createElement(QueryClientProvider, { client: queryClient }, children);
  return { wrapper, queryClient };
}

const writeText = vi.fn();
const webShare = vi.fn();

beforeEach(() => {
  vi.clearAllMocks();
  auth.accessToken = "token";
  Object.assign(server, { token: null, next: "tok123", down: false });
  serve();
  mockConfirm.mockResolvedValue(true);
  writeText.mockResolvedValue(undefined);
  webShare.mockResolvedValue(undefined);
  Object.assign(navigator, { clipboard: { writeText }, share: webShare });
});
afterEach(() => {
  Object.assign(navigator, { share: undefined });
  onlineManager.setOnline(true);
});

describe("useTripSharing", () => {
  it("reads an unshared trip as having no link", async () => {
    const { result } = renderHook(() => useTripSharing("trip-1"), harness());
    await waitFor(() => expect(result.current.data).toEqual({ link: null }));
    expect(mockAuthFetch).toHaveBeenCalledWith(STATUS, "token");
  });

  it("reads a shared trip's link at the app's own address", async () => {
    server.token = "tok123";
    const { result } = renderHook(() => useTripSharing("trip-1"), harness());
    await waitFor(() => expect(result.current.data).toEqual({ link: LINK }));
  });

  it("does not ask when told not to, or with nobody signed in", () => {
    renderHook(() => useTripSharing("trip-1", false), harness());
    auth.accessToken = null;
    renderHook(() => useTripSharing("trip-1"), harness());
    expect(mockAuthFetch).not.toHaveBeenCalled();
  });

  it("fails on a refusal rather than reading it as unshared", async () => {
    server.down = true;
    const { result } = renderHook(() => useTripSharing("trip-1"), harness());
    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(result.current.data).toBeUndefined();
  });
});

describe("useStartSharing and useStopSharing", () => {
  it("turns the link on and off, and the status follows without asking again", async () => {
    const { result } = renderHook(
      () => ({
        sharing: useTripSharing("trip-1"),
        start: useStartSharing("trip-1"),
        stop: useStopSharing("trip-1"),
      }),
      harness(),
    );
    await waitFor(() =>
      expect(result.current.sharing.data).toEqual({ link: null }),
    );

    await act(() => result.current.start.mutateAsync());
    expect(mockAuthFetch).toHaveBeenCalledWith(SHARE, "token", {
      method: "POST",
      body: JSON.stringify({ trip_id: "trip-1" }),
    });
    await waitFor(() =>
      expect(result.current.sharing.data).toEqual({ link: LINK }),
    );

    await act(() => result.current.stop.mutateAsync());
    expect(mockAuthFetch).toHaveBeenCalledWith(UNSHARE, "token", {
      method: "POST",
      body: JSON.stringify({ trip_id: "trip-1" }),
    });
    await waitFor(() =>
      expect(result.current.sharing.data).toEqual({ link: null }),
    );
    expect(calls(STATUS)).toHaveLength(1);
  });

  it("keeps showing the link while a failed stop cannot be checked", async () => {
    server.token = "tok123";
    const { result } = renderHook(
      () => ({
        sharing: useTripSharing("trip-1"),
        stop: useStopSharing("trip-1"),
      }),
      harness(),
    );
    await waitFor(() =>
      expect(result.current.sharing.data).toEqual({ link: LINK }),
    );
    server.down = true;
    await act(async () => {
      await expect(result.current.stop.mutateAsync()).rejects.toThrow();
    });
    expect(result.current.sharing.data).toEqual({ link: LINK });
  });

  // The answer was lost, not the request: the server did what was asked.
  it("reads the state again after a failed request, which may have gone through", async () => {
    const { result } = renderHook(
      () => ({
        sharing: useTripSharing("trip-1"),
        start: useStartSharing("trip-1"),
        stop: useStopSharing("trip-1"),
      }),
      harness(),
    );
    await waitFor(() =>
      expect(result.current.sharing.data).toEqual({ link: null }),
    );

    const lose = (url: string, then: () => void) =>
      mockAuthFetch.mockImplementationOnce((to: string) => {
        expect(to).toBe(url);
        then();
        return Promise.reject(new TypeError("network"));
      });

    lose(SHARE, () => (server.token = "tok123"));
    await act(async () => {
      await expect(result.current.start.mutateAsync()).rejects.toThrow();
    });
    await waitFor(() =>
      expect(result.current.sharing.data).toEqual({ link: LINK }),
    );

    lose(UNSHARE, () => (server.token = null));
    await act(async () => {
      await expect(result.current.stop.mutateAsync()).rejects.toThrow();
    });
    await waitFor(() =>
      expect(result.current.sharing.data).toEqual({ link: null }),
    );
  });

  it("drops the answer of a read that was sent before the change and lands after it", async () => {
    const { wrapper, queryClient } = harness();
    const first = renderHook(() => useTripSharing("trip-1"), { wrapper });
    await waitFor(() =>
      expect(first.result.current.data).toEqual({ link: null }),
    );
    first.unmount();

    // The settings screen opens: a read goes out and is slow to come back.
    let land: (res: unknown) => void = () => {};
    mockAuthFetch.mockImplementationOnce(
      () => new Promise((resolve) => (land = resolve)),
    );
    const { result } = renderHook(
      () => ({
        sharing: useTripSharing("trip-1"),
        start: useStartSharing("trip-1"),
      }),
      { wrapper },
    );
    await waitFor(() => expect(calls(STATUS)).toHaveLength(2));

    await act(() => result.current.start.mutateAsync());
    await act(async () => land(answer({ shared: false })));

    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(queryClient.getQueriesData({ queryKey: ["trip-sharing"] })).toEqual([
      [["trip-sharing", "trip-1", "token"], { link: LINK }],
    ]);
    await waitFor(() =>
      expect(result.current.sharing.data).toEqual({ link: LINK }),
    );
  });

  // Held until the browser is back online, a press would make its link, or
  // close one, long after it was made.
  it("sends a change at once while the browser is offline, holding nothing for later", async () => {
    const { result } = renderHook(
      () => ({
        start: useStartSharing("trip-1"),
        stop: useStopSharing("trip-1"),
      }),
      harness(),
    );
    onlineManager.setOnline(false);
    mockAuthFetch.mockRejectedValue(new TypeError("Failed to fetch"));

    act(() => {
      result.current.start.mutate();
      result.current.stop.mutate();
    });

    await waitFor(() => {
      expect(result.current.start.isError).toBe(true);
      expect(result.current.stop.isError).toBe(true);
    });
    expect(calls(SHARE, "POST")).toHaveLength(1);
    expect(calls(UNSHARE, "POST")).toHaveLength(1);
  });

  it("asks again when the connection comes back after a read failed offline", async () => {
    onlineManager.setOnline(false);
    mockAuthFetch.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    const { result } = renderHook(() => useTripSharing("trip-1"), harness());
    await waitFor(() => expect(result.current.isError).toBe(true));

    act(() => onlineManager.setOnline(true));

    await waitFor(() => expect(result.current.data).toEqual({ link: null }));
  });

  it("asks again each time the state is shown, however recent the last answer", async () => {
    const { wrapper } = harness();
    const first = renderHook(() => useTripSharing("trip-1"), { wrapper });
    await waitFor(() =>
      expect(first.result.current.data).toEqual({ link: null }),
    );
    first.unmount();

    server.token = "tok123";
    const second = renderHook(() => useTripSharing("trip-1"), { wrapper });
    await waitFor(() =>
      expect(second.result.current.data).toEqual({ link: LINK }),
    );
  });
});

describe("useShareTrip", () => {
  const press = async () => {
    const { result } = renderHook(
      () => useShareTrip("trip-1", "Mexico"),
      harness(),
    );
    await act(() => result.current.share());
    return result;
  };

  it("asks before making a link, and makes none on a no", async () => {
    mockConfirm.mockResolvedValue(false);
    await press();
    expect(mockConfirm).toHaveBeenCalledTimes(1);
    expect(mockConfirm.mock.calls[0]![0]).toMatchObject({
      title: "Share this trip by link?",
      confirmLabel: "Create link",
      destructive: false,
    });
    expect(calls(SHARE, "POST")).toHaveLength(0);
    expect(webShare).not.toHaveBeenCalled();
    expect(server.token).toBeNull();
  });

  it("makes the link on a yes and hands it to the share sheet", async () => {
    await press();
    expect(calls(SHARE, "POST")).toHaveLength(1);
    expect(webShare).toHaveBeenCalledWith({ title: "Mexico", url: LINK });
    expect(mockNotice).not.toHaveBeenCalled();
  });

  it("hands over the link a shared trip already has, without asking or making another", async () => {
    server.token = "tok123";
    await press();
    expect(mockConfirm).not.toHaveBeenCalled();
    expect(calls(SHARE, "POST")).toHaveLength(0);
    expect(webShare).toHaveBeenCalledWith({ title: "Mexico", url: LINK });
  });

  it("asks again once the link has been stopped elsewhere", async () => {
    server.token = "tok123";
    const result = await press();
    server.token = null;
    await act(() => result.current.share());
    expect(mockConfirm).toHaveBeenCalledTimes(1);
    expect(calls(STATUS)).toHaveLength(2);
  });

  it("copies the link where the browser has no share sheet, and says so", async () => {
    Object.assign(navigator, { share: undefined });
    await press();
    expect(writeText).toHaveBeenCalledWith(LINK);
    expect(mockNotice).toHaveBeenCalledWith({ title: "Link copied" });
  });

  it("copies the link when the browser refuses the share sheet", async () => {
    webShare.mockRejectedValue(
      Object.assign(new Error("no gesture"), { name: "NotAllowedError" }),
    );
    await press();
    expect(writeText).toHaveBeenCalledWith(LINK);
    expect(mockNotice).toHaveBeenCalledWith({ title: "Link copied" });
  });

  it("takes a closed share sheet as an answer, not a failure", async () => {
    webShare.mockRejectedValue(
      Object.assign(new Error("closed"), { name: "AbortError" }),
    );
    await press();
    expect(writeText).not.toHaveBeenCalled();
    expect(mockNotice).not.toHaveBeenCalled();
  });

  it("points to the trip's settings when the link can be neither shared nor copied", async () => {
    Object.assign(navigator, { share: undefined });
    writeText.mockRejectedValue(new Error("denied"));
    await press();
    expect(mockNotice).toHaveBeenCalledWith({
      title: "The link is ready",
      message: "Find it in this trip's settings, under Share by link.",
    });
  });

  it("says so, and asks nothing, when the status cannot be read", async () => {
    server.down = true;
    await press();
    expect(mockConfirm).not.toHaveBeenCalled();
    expect(calls(SHARE, "POST")).toHaveLength(0);
    expect(mockNotice).toHaveBeenCalledWith({
      title: "This trip couldn't be shared. Please try again.",
    });
  });

  // A request held until the browser is back online would ask its question,
  // or make its link, long after the press.
  it("fails at once while the browser is offline, holding nothing for later", async () => {
    onlineManager.setOnline(false);
    mockAuthFetch.mockRejectedValue(new TypeError("Failed to fetch"));
    const result = await press();
    expect(result.current.isSharing).toBe(false);
    expect(mockConfirm).not.toHaveBeenCalled();
    expect(mockNotice).toHaveBeenCalledWith({
      title: "This trip couldn't be shared. Please try again.",
    });
  });

  it("is busy while it works and takes one press at a time", async () => {
    let answerConfirm: (agreed: boolean) => void = () => {};
    mockConfirm.mockReturnValue(
      new Promise<boolean>((resolve) => (answerConfirm = resolve)),
    );
    const { result } = renderHook(
      () => useShareTrip("trip-1", "Mexico"),
      harness(),
    );
    let first: Promise<void> = Promise.resolve();
    await act(async () => {
      first = result.current.share();
      await result.current.share();
    });
    await waitFor(() => expect(mockConfirm).toHaveBeenCalledTimes(1));
    expect(result.current.isSharing).toBe(true);

    await act(async () => {
      answerConfirm(true);
      await first;
    });
    expect(result.current.isSharing).toBe(false);
    expect(calls(SHARE, "POST")).toHaveLength(1);
  });

  it("uses the phone's share sheet off the web", async () => {
    const nativeShare = vi
      .spyOn(Share, "share")
      .mockResolvedValue({ action: "sharedAction" });
    const web = Platform.OS;
    Platform.OS = "ios";
    try {
      await press();
      expect(nativeShare).toHaveBeenCalledWith({
        message: `Mexico — ${LINK}`,
        url: LINK,
      });
      expect(webShare).not.toHaveBeenCalled();
    } finally {
      Platform.OS = web;
      nativeShare.mockRestore();
    }
  });
});
