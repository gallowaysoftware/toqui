import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, act, waitFor } from "@testing-library/react";
import { createElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Code, ConnectError } from "@connectrpc/connect";
import en from "@/messages/en.json";

const client = {
  listPasskeys: vi.fn(),
  beginPasskeyRegistration: vi.fn(),
  finishPasskeyRegistration: vi.fn(),
  deletePasskey: vi.fn(),
};
const state = { enabled: true, supported: true };
const mockCreatePasskey = vi.fn();
const mockConfirm = vi.fn();

vi.mock("@connectrpc/connect", async () => {
  const actual = await vi.importActual<typeof import("@connectrpc/connect")>("@connectrpc/connect");
  return { ...actual, createClient: () => client };
});

vi.mock("lucide-react-native", () => ({
  KeyRound: () => createElement("span"),
  Trash2: () => createElement("span"),
}));

vi.mock("react-i18next", () => ({
  useTranslation: () => ({
    t: (key: string, vars?: Record<string, string>) => {
      let val: unknown = en;
      for (const p of key.split(".")) val = (val as Record<string, unknown>)?.[p];
      if (typeof val !== "string") return key;
      return val.replace(/\{\{(\w+)\}\}/g, (_, name) => vars?.[name] ?? "");
    },
  }),
}));

vi.mock("@/lib/transport", () => ({ useTransport: () => "mock-transport" }));
vi.mock("@/lib/hooks/useAuthProviders", () => ({
  useAuthProviders: () => ({ data: { passkeys: state.enabled } }),
}));
vi.mock("@/lib/confirm", () => ({ confirmDestructive: (opts: unknown) => mockConfirm(opts) }));
vi.mock("@/lib/passkeys", async () => {
  const actual = await vi.importActual<typeof import("@/lib/passkeys")>("@/lib/passkeys");
  return {
    ...actual,
    passkeysSupported: () => state.supported,
    createPasskey: (options: string) => mockCreatePasskey(options),
    describeThisDevice: () => "Chrome on Linux",
  };
});

import PasskeysSection from "@/components/settings/PasskeysSection";
import { PasskeyError } from "@/lib/passkeys";
import { ThemeProvider } from "@/lib/theme";

const laptop = { id: "pk-1", name: "Laptop", createdAt: { seconds: 1796083200n, nanos: 0 }, lastUsedAt: undefined };
const phone = { id: "pk-2", name: "Phone", createdAt: { seconds: 1796083200n, nanos: 0 }, lastUsedAt: { seconds: 1797897600n, nanos: 0 } };

async function renderSection() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () => {
    render(
      createElement(QueryClientProvider, { client: queryClient }, createElement(ThemeProvider, null, createElement(PasskeysSection))),
    );
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  state.enabled = true;
  state.supported = true;
  client.listPasskeys.mockResolvedValue({ passkeys: [] });
});

describe("PasskeysSection", () => {
  it("renders nothing and asks the server nothing when passkeys are off", async () => {
    state.enabled = false;
    await renderSection();
    expect(screen.queryByTestId("passkeys-section")).not.toBeInTheDocument();
    expect(client.listPasskeys).not.toHaveBeenCalled();
  });

  it("lists passkeys with when each was added and last used", async () => {
    client.listPasskeys.mockResolvedValue({ passkeys: [laptop, phone] });
    await renderSection();

    await waitFor(() => expect(screen.getByTestId("passkey-pk-1")).toBeInTheDocument());
    expect(screen.getByTestId("passkey-pk-1")).toHaveTextContent("Laptop");
    expect(screen.getByTestId("passkey-pk-1")).toHaveTextContent(en.settings.passkeys.neverUsed);
    expect(screen.getByTestId("passkey-pk-2")).toHaveTextContent("Last used");
    expect(screen.getByTestId("passkey-pk-2")).toHaveTextContent("2026");
  });

  it("shows a spinner until the list arrives", async () => {
    client.listPasskeys.mockReturnValue(new Promise(() => {}));
    await renderSection();
    expect(screen.getByRole("progressbar")).toBeInTheDocument();
    expect(screen.queryByText(en.settings.passkeys.empty)).not.toBeInTheDocument();
  });

  it("says so when the list cannot be loaded", async () => {
    client.listPasskeys.mockRejectedValue(new Error("down"));
    await renderSection();
    await waitFor(() => expect(screen.getByText(en.settings.passkeys.errors.loadFailed)).toBeInTheDocument());
    expect(screen.queryByText(en.settings.passkeys.empty)).not.toBeInTheDocument();
  });

  it("holds add and remove while a passkey is being added", async () => {
    client.listPasskeys.mockResolvedValue({ passkeys: [laptop] });
    client.beginPasskeyRegistration.mockReturnValue(new Promise(() => {}));
    await renderSection();
    await waitFor(() => expect(screen.getByTestId("passkey-pk-1")).toBeInTheDocument());

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-add")); });

    await waitFor(() => expect(screen.getByTestId("passkey-add")).toBeDisabled());
    expect(screen.getByTestId("passkey-add")).toHaveTextContent(en.settings.passkeys.adding);
    expect(screen.getByTestId("passkey-remove-pk-1")).toBeDisabled();
  });

  it("adds a passkey named after this device and reloads the list", async () => {
    client.beginPasskeyRegistration.mockResolvedValue({ ceremonyId: "c-1", optionsJson: "{\"rp\":{}}" });
    mockCreatePasskey.mockResolvedValue("{\"id\":\"new\"}");
    client.finishPasskeyRegistration.mockResolvedValue({});
    await renderSection();
    await waitFor(() => expect(screen.getByText(en.settings.passkeys.empty)).toBeInTheDocument());
    client.listPasskeys.mockResolvedValue({ passkeys: [laptop] });

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-add")); });

    expect(mockCreatePasskey).toHaveBeenCalledWith("{\"rp\":{}}");
    expect(client.finishPasskeyRegistration).toHaveBeenCalledWith({
      ceremonyId: "c-1",
      credentialJson: "{\"id\":\"new\"}",
      passkeyName: "Chrome on Linux",
    });
    await waitFor(() => expect(screen.getByTestId("passkey-pk-1")).toBeInTheDocument());
  });

  it("stays quiet when the passkey prompt is dismissed", async () => {
    client.beginPasskeyRegistration.mockResolvedValue({ ceremonyId: "c-1", optionsJson: "{}" });
    mockCreatePasskey.mockRejectedValue(new PasskeyError("cancelled"));
    await renderSection();

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-add")); });

    await waitFor(() => expect(screen.getByTestId("passkey-add")).not.toBeDisabled());
    expect(screen.queryByTestId("passkeys-error")).not.toBeInTheDocument();
    expect(client.finishPasskeyRegistration).not.toHaveBeenCalled();
  });

  it("says so when this device already holds a passkey for the account", async () => {
    client.beginPasskeyRegistration.mockResolvedValue({ ceremonyId: "c-1", optionsJson: "{}" });
    mockCreatePasskey.mockRejectedValue(new PasskeyError("alreadyRegistered"));
    await renderSection();

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-add")); });

    await waitFor(() => {
      expect(screen.getByTestId("passkeys-error")).toHaveTextContent(en.settings.passkeys.errors.alreadyRegistered);
    });
  });

  it("names the limit when the server refuses to start another passkey", async () => {
    client.beginPasskeyRegistration.mockRejectedValue(new ConnectError("limit", Code.FailedPrecondition));
    await renderSection();

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-add")); });

    await waitFor(() => {
      expect(screen.getByTestId("passkeys-error")).toHaveTextContent(en.settings.passkeys.errors.limit);
    });
    expect(mockCreatePasskey).not.toHaveBeenCalled();
  });

  it("does not blame the limit when the server refuses the finished passkey", async () => {
    client.beginPasskeyRegistration.mockResolvedValue({ ceremonyId: "c-1", optionsJson: "{}" });
    mockCreatePasskey.mockResolvedValue("{}");
    client.finishPasskeyRegistration.mockRejectedValue(new ConnectError("expired", Code.FailedPrecondition));
    await renderSection();

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-add")); });

    await waitFor(() => {
      expect(screen.getByTestId("passkeys-error")).toHaveTextContent(en.settings.passkeys.errors.addFailed);
    });
  });

  it("removes a passkey only after confirmation", async () => {
    client.listPasskeys.mockResolvedValue({ passkeys: [laptop, phone] });
    client.deletePasskey.mockResolvedValue({});
    await renderSection();
    await waitFor(() => expect(screen.getByTestId("passkey-remove-pk-1")).toBeInTheDocument());

    mockConfirm.mockResolvedValueOnce(false);
    await act(async () => { fireEvent.click(screen.getByTestId("passkey-remove-pk-1")); });
    expect(client.deletePasskey).not.toHaveBeenCalled();

    mockConfirm.mockResolvedValueOnce(true);
    await act(async () => { fireEvent.click(screen.getByTestId("passkey-remove-pk-1")); });
    await waitFor(() => expect(client.deletePasskey).toHaveBeenCalledWith({ id: "pk-1" }));
    expect(mockConfirm.mock.calls[1][0].message).toContain("Laptop");
  });

  it("explains why the last sign-in method cannot be removed", async () => {
    client.listPasskeys.mockResolvedValue({ passkeys: [laptop] });
    client.deletePasskey.mockRejectedValue(new ConnectError("only way", Code.FailedPrecondition));
    mockConfirm.mockResolvedValue(true);
    await renderSection();
    await waitFor(() => expect(screen.getByTestId("passkey-remove-pk-1")).toBeInTheDocument());

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-remove-pk-1")); });

    await waitFor(() => {
      expect(screen.getByTestId("passkeys-error")).toHaveTextContent(en.settings.passkeys.errors.lastMethod);
    });
    expect(screen.getByTestId("passkey-pk-1")).toBeInTheDocument();
  });

  it("lists passkeys but offers no add button in a browser without WebAuthn", async () => {
    state.supported = false;
    client.listPasskeys.mockResolvedValue({ passkeys: [laptop] });
    await renderSection();

    await waitFor(() => expect(screen.getByTestId("passkey-pk-1")).toBeInTheDocument());
    expect(screen.queryByTestId("passkey-add")).not.toBeInTheDocument();
    expect(screen.getByText(en.settings.passkeys.unsupported)).toBeInTheDocument();
  });
});
