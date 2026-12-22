import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen } from "@testing-library/react";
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
};
const network = { isConnected: true };

vi.mock("expo-router", () => ({
  useLocalSearchParams: () => params,
  useNavigation: () => navigation,
  Stack: { Screen: () => null },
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
    toolActivity: null,
    sendMessage: stableSend,
    abortStream: vi.fn(),
    loadMoreHistory: vi.fn(),
    retryHistory: vi.fn(),
    clearLastFailedMessage: vi.fn(),
  }),
}));
vi.mock("@/lib/hooks/useTrips", () => ({
  useTrip: () => ({ trip: { id: "t1", title: "Mexico" } }),
}));
vi.mock("@/lib/offline", () => ({
  useOfflineTrip: () => ({ bundle: null, hasCachedData: false }),
  useOfflineSync: () => ({ lastSyncedAt: null }),
}));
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
  network.isConnected = true;
});

describe("trip chat", () => {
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

  it("says messages cannot be sent while offline", () => {
    network.isConnected = false;
    chat.isHistoryLoaded = true;
    render(createElement(ChatScreen));
    expect(
      screen.getByText("You are offline. Messages cannot be sent."),
    ).toBeTruthy();
  });
});
