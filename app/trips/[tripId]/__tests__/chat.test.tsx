import { describe, it, expect, vi, beforeEach } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import "@/lib/i18n";

const navigation = { setParams: vi.fn() };
const sendMessage = vi.fn(() => Promise.resolve());
// One identity across renders, as the hook gives, so an effect re-runs only for its other deps.
const stableSend = (...args: unknown[]) => sendMessage(...(args as []));
const params: { tripId: string; suggestedPrompt?: string } = { tripId: "t1" };
const chat = {
  messages: [] as { id: string; role: string; content: string }[],
  isStreaming: false,
  isLoadingHistory: false,
  isHistoryLoaded: false,
  historyError: null as string | null,
  lastFailedMessage: null as { content: string } | null,
  toolActivity: null as { toolName: string; status: string } | null,
};
const trip = { id: "t1", title: "Mexico", userId: "u1" };
const share = vi.fn((_tripId: string, _title: string) => Promise.resolve());
const network = { isConnected: true };
const device = { stored: null as unknown };
// The saved offline copy, as the server's bundle is kept on the device.
const savedCopy = (savedBy: string) => ({
  savedBy,
  trip: { id: "t1" },
  chat_messages: [
    { id: "s1", role: "user", content: "Where should we eat in Oaxaca?" },
    { id: "s2", role: "assistant", content: "Start at the Mercado 20 de Noviembre." },
  ],
});

const header = { options: {} as object };
vi.mock("expo-router", () => ({
  useLocalSearchParams: () => params,
  useNavigation: () => navigation,
  Stack: {
    Screen: ({ options }: { options: object }) => {
      header.options = options;
      return null;
    },
  },
}));
vi.mock("lucide-react-native", () => {
  const Icon = () => null;
  return {
    MapPin: Icon,
    Utensils: Icon,
    Compass: Icon,
    Briefcase: Icon,
    Flag: Icon,
    X: Icon,
    ArrowRight: Icon,
    Paperclip: Icon,
    Share2: Icon,
  };
});
vi.mock("@react-native-async-storage/async-storage", () => ({
  default: {
    getItem: vi.fn(() => Promise.resolve(null)),
    setItem: vi.fn(() => Promise.resolve()),
  },
}));
vi.mock("@/lib/hooks/useChat", () => ({
  useChat: () => ({
    ...chat,
    isLoadingMore: false,
    hasMoreHistory: false,
    activePersona: null,
    sendMessage: stableSend,
    abortStream: vi.fn(),
    loadMoreHistory: vi.fn(),
    retryHistory: vi.fn(),
    clearLastFailedMessage: vi.fn(),
  }),
}));
vi.mock("@/lib/hooks/useTrips", () => ({
  useTrip: () => ({ trip }),
}));
vi.mock("@/lib/hooks/useTripSharing", () => ({
  useShareTrip: (tripId: string, title: string) => ({
    share: () => share(tripId, title),
    isSharing: false,
  }),
}));
vi.mock("@/lib/offline", async () => {
  const { readSavedTrip } = await vi.importActual<
    typeof import("@/lib/offline/savedTrip")
  >("@/lib/offline/savedTrip");
  return {
    // As the hook does it: what the device holds, read for whoever is signed in.
    useOfflineTrip: () => ({ saved: readSavedTrip(device.stored, "u1") }),
    useOfflineSync: () => ({ lastSyncedAt: null }),
  };
});
vi.mock("@/lib/hooks/useNetworkStatus", () => ({
  useNetworkStatus: () => network,
}));
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ accessToken: "token", user: { id: "u1", name: "Test" } }),
}));
vi.mock("@/components/feedback/FeedbackModal", () => ({ default: () => null }));
const scrollToLatest = vi.fn();
vi.mock("@/components/chat/scrollToLatest", () => ({
  scrollToLatest: (...args: unknown[]) => scrollToLatest(...args),
}));
vi.mock("react-native-markdown-display", () => ({
  default: ({ children }: { children: string }) =>
    createElement("div", null, children),
}));

import ChatScreen from "../chat";

const QUESTION = "Suggest things to do on day 2.";

beforeEach(() => {
  vi.clearAllMocks();
  delete params.suggestedPrompt;
  chat.messages = [];
  chat.isStreaming = false;
  chat.isHistoryLoaded = false;
  chat.isLoadingHistory = false;
  chat.historyError = null;
  chat.lastFailedMessage = null;
  chat.toolActivity = null;
  trip.userId = "u1";
  network.isConnected = true;
  device.stored = null;
});

describe("trip chat", () => {
  it("leaves the header's back button to the layout", () => {
    render(createElement(ChatScreen));
    expect(header.options).toHaveProperty("headerRight");
    expect(header.options).not.toHaveProperty("headerLeft");
  });

  it("holds a handed-over question until the conversation so far has loaded", () => {
    params.suggestedPrompt = QUESTION;
    const { rerender } = render(createElement(ChatScreen));
    expect(sendMessage).not.toHaveBeenCalled();

    chat.isHistoryLoaded = true;
    chat.messages = [{ id: "m1", role: "user", content: "Earlier question" }];
    rerender(createElement(ChatScreen));
    expect(sendMessage).toHaveBeenCalledTimes(1);
    expect(sendMessage).toHaveBeenCalledWith(QUESTION);
  });

  it("asks it once, and takes it out of the address", () => {
    params.suggestedPrompt = QUESTION;
    chat.isHistoryLoaded = true;
    const { rerender } = render(createElement(ChatScreen));
    // The address still holds the question until navigation catches up; going
    // offline and back runs the effect again with everything else unchanged.
    network.isConnected = false;
    rerender(createElement(ChatScreen));
    network.isConnected = true;
    rerender(createElement(ChatScreen));
    expect(sendMessage).toHaveBeenCalledTimes(1);
    expect(navigation.setParams).toHaveBeenCalledTimes(1);
    expect(navigation.setParams).toHaveBeenCalledWith({
      suggestedPrompt: undefined,
    });
  });

  it("settles on the last line when a reply ends", () => {
    chat.isHistoryLoaded = true;
    chat.isStreaming = true;
    chat.messages = [{ id: "m1", role: "user", content: "Hello" }];
    const { rerender } = render(createElement(ChatScreen));
    expect(scrollToLatest).not.toHaveBeenCalled();
    chat.isStreaming = false;
    rerender(createElement(ChatScreen));
    expect(scrollToLatest).toHaveBeenCalledTimes(1);
    expect(scrollToLatest).toHaveBeenLastCalledWith(expect.anything(), false);
  });

  it("does not ask while offline or when history could not be read", () => {
    params.suggestedPrompt = QUESTION;
    network.isConnected = false;
    chat.isHistoryLoaded = true;
    const { unmount } = render(createElement(ChatScreen));
    expect(sendMessage).not.toHaveBeenCalled();
    unmount();

    network.isConnected = true;
    chat.isHistoryLoaded = false;
    chat.historyError = "Failed";
    render(createElement(ChatScreen));
    expect(sendMessage).not.toHaveBeenCalled();
    expect(screen.getByText("Could not load messages")).toBeTruthy();
  });

  it("sends nothing on its own when no question was handed over", () => {
    chat.isHistoryLoaded = true;
    render(createElement(ChatScreen));
    expect(sendMessage).not.toHaveBeenCalled();
    expect(screen.getByText("Plan your trip")).toBeTruthy();
  });

  it("leaves an empty conversation at its top", () => {
    chat.isHistoryLoaded = true;
    render(createElement(ChatScreen));
    expect(scrollToLatest).not.toHaveBeenCalled();
  });

  it("holds the question while a reply is being written", () => {
    params.suggestedPrompt = QUESTION;
    chat.isHistoryLoaded = true;
    chat.isStreaming = true;
    const { rerender } = render(createElement(ChatScreen));
    expect(sendMessage).not.toHaveBeenCalled();
    chat.isStreaming = false;
    rerender(createElement(ChatScreen));
    expect(sendMessage).toHaveBeenCalledWith(QUESTION);
  });

  it("offers to send a failed message again", () => {
    chat.isHistoryLoaded = true;
    chat.messages = [{ id: "m1", role: "user", content: "Hello" }];
    chat.lastFailedMessage = { content: "Hello" };
    render(createElement(ChatScreen));
    expect(screen.getByText("Message failed to send")).toBeTruthy();
    screen.getByRole("button", { name: "Retry sending the message" }).click();
    expect(sendMessage).toHaveBeenCalledWith("Hello", undefined);
  });

  it("shows the conversation this person saved while offline", () => {
    network.isConnected = false;
    device.stored = savedCopy("u1");
    render(createElement(ChatScreen));
    expect(screen.getByText("Where should we eat in Oaxaca?")).toBeTruthy();
    expect(screen.getByText("Start at the Mercado 20 de Noviembre.")).toBeTruthy();
  });

  it("shows nothing of a conversation someone else saved on the device", () => {
    network.isConnected = false;
    device.stored = savedCopy("them");
    render(createElement(ChatScreen));
    expect(screen.queryByText("Where should we eat in Oaxaca?")).toBeNull();
    expect(screen.queryByText("Start at the Mercado 20 de Noviembre.")).toBeNull();
  });

  it("leaves the saved conversation aside while online", () => {
    device.stored = savedCopy("u1");
    chat.isHistoryLoaded = true;
    render(createElement(ChatScreen));
    expect(screen.queryByText("Where should we eat in Oaxaca?")).toBeNull();
  });

  describe("once the assistant has written a plan", () => {
    const planWritten = async () => {
      chat.toolActivity = {
        toolName: "create_itinerary_items",
        status: "done",
      };
      await act(async () => {
        render(createElement(ChatScreen));
      });
    };

    it("offers the owner to share it, through the flow that asks first, and offers once", async () => {
      await planWritten();
      await act(async () => {
        fireEvent.click(screen.getByRole("button", { name: "Share" }));
      });
      expect(share).toHaveBeenCalledWith("t1", "Mexico");
      expect(screen.queryByTestId("share-prompt-card")).toBeNull();
    });

    it("offers it to nobody else: only the owner can share a trip", async () => {
      trip.userId = "someone-else";
      await planWritten();
      expect(screen.queryByTestId("share-prompt-card")).toBeNull();
    });
  });

  it("says messages cannot be sent while offline", () => {
    network.isConnected = false;
    chat.isHistoryLoaded = true;
    render(createElement(ChatScreen));
    expect(
      screen.getByText("You are offline. Messages cannot be sent."),
    ).toBeTruthy();
  });
});
