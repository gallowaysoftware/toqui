import { describe, it, expect, vi, beforeEach } from "vitest";
import {
  render,
  screen,
  fireEvent,
  act,
  waitFor,
} from "@testing-library/react";
import { createElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import "@/lib/i18n";

const client = { exportData: vi.fn(), deleteAccount: vi.fn() };
const session: { accessToken: string | null } = { accessToken: "token-1" };
const mockLogout = vi.fn();
const mockRefresh = vi.fn();
const mockPush = vi.fn();
const mockConfirm = vi.fn();
const mockDownload = vi.fn();

vi.mock("@connectrpc/connect", async () => {
  const actual = await vi.importActual<typeof import("@connectrpc/connect")>(
    "@connectrpc/connect",
  );
  return { ...actual, createClient: () => client };
});
vi.mock("lucide-react-native", () => ({
  ChevronRight: () => null,
  LogOut: () => null,
  Monitor: () => null,
  Moon: () => null,
  Sun: () => null,
}));
vi.mock("expo-router", () => ({ useRouter: () => ({ push: mockPush }) }));
vi.mock("@/lib/transport", () => ({ useTransport: () => "mock-transport" }));
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({
    user: { name: "Ada Lovelace", email: "ada@example.test" },
    accessToken: session.accessToken,
    logout: mockLogout,
    refreshTokens: mockRefresh,
  }),
}));
vi.mock("@/lib/confirm", () => ({
  confirmDestructive: (opts: unknown) => mockConfirm(opts),
}));
vi.mock("@/lib/export/account-export", () => ({
  ACCOUNT_EXPORT_FILENAME: "toqui-data-export.json",
  downloadAccountExport: (token: string | null, refresh: unknown) =>
    mockDownload(token, refresh),
}));
vi.mock("@/components/settings/PasskeysSection", () => ({
  default: () => createElement("div", { "data-testid": "passkeys-section" }),
}));
vi.mock("@/components/feedback/FeedbackModal", () => ({
  default: ({ visible }: { visible: boolean }) =>
    visible ? createElement("div", { "data-testid": "feedback-modal" }) : null,
}));

import { Platform } from "react-native";
import SettingsScreen from "@/app/(tabs)/settings";

function screenTree(queryClient: QueryClient) {
  return createElement(
    QueryClientProvider,
    { client: queryClient },
    createElement(SettingsScreen),
  );
}

async function renderScreen() {
  const queryClient = new QueryClient();
  let rendered!: ReturnType<typeof render>;
  await act(async () => {
    rendered = render(screenTree(queryClient));
  });
  return () => act(async () => rendered.rerender(screenTree(queryClient)));
}

beforeEach(() => {
  vi.clearAllMocks();
  session.accessToken = "token-1";
});

describe("SettingsScreen", () => {
  it("asks a signed-out visitor to sign in and shows no settings", async () => {
    session.accessToken = null;
    await renderScreen();
    expect(
      screen.getByText("Sign in to see your settings."),
    ).toBeInTheDocument();
    expect(screen.queryByTestId("settings-sign-out")).toBeNull();
  });

  it("shows who is signed in, under a heading for each section", async () => {
    await renderScreen();
    expect(screen.getByText("Ada Lovelace")).toBeInTheDocument();
    expect(screen.getByText("ada@example.test")).toBeInTheDocument();
    expect(
      screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent),
    ).toEqual([
      "Account",
      "Appearance",
      "Your data",
      "Legal",
      "Feedback",
      "Delete account",
    ]);
    expect(screen.getByTestId("passkeys-section")).toBeInTheDocument();
    expect(screen.queryByTestId("settings-change-server")).toBeNull();
  });

  it("lets the phone apps change server", async () => {
    const web = Platform.OS;
    Platform.OS = "ios";
    try {
      await renderScreen();
      fireEvent.click(screen.getByTestId("settings-change-server"));
      expect(mockPush).toHaveBeenCalledWith("/server-setup");
    } finally {
      Platform.OS = web;
    }
  });

  it("forgets what was typed and reported when the account signs out", async () => {
    client.exportData.mockResolvedValueOnce({ requestId: "req-9" });
    mockDownload.mockResolvedValueOnce(undefined);
    const rerender = await renderScreen();
    await act(async () => {
      fireEvent.change(screen.getByTestId("settings-delete-confirm"), {
        target: { value: "DELETE" },
      });
      fireEvent.click(screen.getByTestId("settings-export"));
    });
    await waitFor(() =>
      expect(screen.getByTestId("settings-export-done")).toBeInTheDocument(),
    );

    session.accessToken = null;
    await rerender();
    session.accessToken = "token-2";
    await rerender();

    expect(screen.getByTestId("settings-delete-confirm")).toHaveValue("");
    expect(screen.queryByTestId("settings-export-done")).toBeNull();
  });

  it("signs out", async () => {
    await renderScreen();
    fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
    expect(mockLogout).toHaveBeenCalledTimes(1);
  });

  it("opens the legal pages and the feedback form", async () => {
    await renderScreen();
    fireEvent.click(screen.getByTestId("settings-privacy"));
    fireEvent.click(screen.getByTestId("settings-terms"));
    expect(mockPush.mock.calls).toEqual([["/privacy"], ["/terms"]]);
    expect(screen.queryByTestId("feedback-modal")).toBeNull();
    fireEvent.click(screen.getByTestId("settings-feedback"));
    expect(screen.getByTestId("feedback-modal")).toBeInTheDocument();
  });

  describe("export", () => {
    it("asks the server for an export, downloads it and names the file", async () => {
      client.exportData.mockResolvedValueOnce({ requestId: "req-9" });
      mockDownload.mockResolvedValueOnce(undefined);
      await renderScreen();
      await act(async () => {
        fireEvent.click(screen.getByTestId("settings-export"));
      });
      await waitFor(() =>
        expect(screen.getByTestId("settings-export-done")).toHaveTextContent(
          "Your export is ready: toqui-data-export.json.",
        ),
      );
      expect(client.exportData).toHaveBeenCalledTimes(1);
      expect(mockDownload).toHaveBeenCalledWith("token-1", mockRefresh);
      expect(screen.queryByTestId("settings-export-error")).toBeNull();
    });

    it("is busy while the export is prepared", async () => {
      client.exportData.mockReturnValueOnce(new Promise(() => {}));
      await renderScreen();
      await act(async () => {
        fireEvent.click(screen.getByTestId("settings-export"));
      });
      await waitFor(() =>
        expect(screen.getByTestId("settings-export")).toBeDisabled(),
      );
      expect(screen.getByTestId("settings-export")).toHaveTextContent(
        "Preparing your export…",
      );
      expect(mockDownload).not.toHaveBeenCalled();
    });

    it.each([
      [
        "the request",
        () => client.exportData.mockRejectedValueOnce(new Error("no")),
      ],
      [
        "the download",
        () => {
          client.exportData.mockResolvedValueOnce({ requestId: "req-9" });
          mockDownload.mockRejectedValueOnce(new Error("no"));
        },
      ],
    ])("says so when %s fails, and claims no file", async (_, arrange) => {
      arrange();
      await renderScreen();
      await act(async () => {
        fireEvent.click(screen.getByTestId("settings-export"));
      });
      await waitFor(() =>
        expect(screen.getByTestId("settings-export-error")).toHaveTextContent(
          "The export couldn't be prepared. Please try again.",
        ),
      );
      expect(screen.queryByTestId("settings-export-done")).toBeNull();
      expect(screen.getByTestId("settings-export")).not.toBeDisabled();
    });
  });

  describe("delete account", () => {
    async function typeTheWord(word: string) {
      await act(async () => {
        fireEvent.change(screen.getByTestId("settings-delete-confirm"), {
          target: { value: word },
        });
      });
    }

    it("stays disabled until the word is typed exactly", async () => {
      await renderScreen();
      expect(screen.getByTestId("settings-delete")).toBeDisabled();
      await typeTheWord("delete");
      expect(screen.getByTestId("settings-delete")).toBeDisabled();
      await typeTheWord("DELETE");
      expect(screen.getByTestId("settings-delete")).not.toBeDisabled();
    });

    it("deletes nothing when the confirmation is declined, and asks again next time", async () => {
      mockConfirm.mockResolvedValueOnce(false).mockResolvedValueOnce(false);
      await renderScreen();
      await typeTheWord("DELETE");
      await act(async () => {
        fireEvent.click(screen.getByTestId("settings-delete"));
      });
      expect(mockConfirm).toHaveBeenCalledTimes(1);
      await act(async () => {
        fireEvent.click(screen.getByTestId("settings-delete"));
      });
      expect(mockConfirm).toHaveBeenCalledTimes(2);
      expect(client.deleteAccount).not.toHaveBeenCalled();
    });

    it("deletes the account and signs out once confirmed", async () => {
      mockConfirm.mockResolvedValueOnce(true);
      client.deleteAccount.mockResolvedValueOnce({});
      await renderScreen();
      await typeTheWord("DELETE");
      await act(async () => {
        fireEvent.click(screen.getByTestId("settings-delete"));
      });
      await waitFor(() => expect(mockLogout).toHaveBeenCalledTimes(1));
      expect(client.deleteAccount.mock.calls).toEqual([[{ confirm: true }]]);
    });

    it("cannot be pressed again while the deletion is out", async () => {
      mockConfirm.mockResolvedValueOnce(true);
      client.deleteAccount.mockReturnValueOnce(new Promise(() => {}));
      await renderScreen();
      await typeTheWord("DELETE");
      await act(async () => {
        fireEvent.click(screen.getByTestId("settings-delete"));
      });
      await waitFor(() =>
        expect(screen.getByTestId("settings-delete")).toBeDisabled(),
      );
      expect(screen.getByTestId("settings-delete")).toHaveTextContent(
        "Deleting...",
      );
    });

    it("asks once when pressed twice before the first answer", async () => {
      let answer!: (confirmed: boolean) => void;
      mockConfirm.mockReturnValueOnce(
        new Promise<boolean>((resolve) => (answer = resolve)),
      );
      client.deleteAccount.mockResolvedValueOnce({});
      await renderScreen();
      await typeTheWord("DELETE");
      await act(async () => {
        fireEvent.click(screen.getByTestId("settings-delete"));
        fireEvent.click(screen.getByTestId("settings-delete"));
      });
      expect(mockConfirm).toHaveBeenCalledTimes(1);
      await act(async () => answer(true));
      await waitFor(() =>
        expect(client.deleteAccount).toHaveBeenCalledTimes(1),
      );
    });

    it("says so when the deletion fails, and stays signed in", async () => {
      mockConfirm.mockResolvedValueOnce(true);
      client.deleteAccount.mockRejectedValueOnce(new Error("no"));
      await renderScreen();
      await typeTheWord("DELETE");
      await act(async () => {
        fireEvent.click(screen.getByTestId("settings-delete"));
      });
      await waitFor(() =>
        expect(screen.getByTestId("settings-delete-error")).toHaveTextContent(
          "Your account couldn't be deleted. Please try again.",
        ),
      );
      expect(mockLogout).not.toHaveBeenCalled();
    });
  });
});
