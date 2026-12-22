import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, act, waitFor } from "@testing-library/react";
import { createElement } from "react";
import en from "@/messages/en.json";
import { Code, ConnectError } from "@connectrpc/connect";

// ---------- mocks ----------

const mockReplace = vi.fn();
const mockRegisterWithEmail = vi.fn();
const mockRegisterWithPasskey = vi.fn();

vi.mock("react-native", async () => {
  const actual = await vi.importActual<typeof import("react-native")>("react-native");
  return {
    ...actual,
    Platform: {
      OS: "web",
      select: (o: Record<string, unknown>) => o.web ?? o.default,
    },
    useColorScheme: () => "light",
  };
});

vi.mock("lucide-react-native", () => ({
  KeyRound: () => createElement("span", { "data-testid": "key-icon" }),
}));

vi.mock("react-native-svg", () => ({
  default: () => null,
  Circle: () => null,
  Path: () => null,
}));

vi.mock("expo-router", () => ({
  useRouter: () => ({ replace: mockReplace, push: vi.fn(), back: vi.fn() }),
  Link: ({ children, href, testID }: { children: React.ReactNode; href: string; testID?: string }) =>
    createElement("a", { href, "data-testid": testID }, children),
}));

vi.mock("react-i18next", () => ({
  useTranslation: () => ({
    t: (key: string) => {
      const parts = key.split(".");
      let val: unknown = en;
      for (const p of parts) val = (val as Record<string, unknown>)?.[p];
      return typeof val === "string" ? val : key;
    },
    i18n: { language: "en" },
  }),
}));

vi.mock("@/lib/auth", () => ({
  useAuth: () => ({ registerWithEmail: mockRegisterWithEmail, registerWithPasskey: mockRegisterWithPasskey }),
}));

const passkeyState = { enabled: false, supported: true };

vi.mock("@/lib/hooks/useAuthProviders", () => ({
  useAuthProviders: () => ({ data: { passkeys: passkeyState.enabled } }),
}));

vi.mock("@/lib/passkeys", async () => {
  const actual = await vi.importActual<typeof import("@/lib/passkeys")>("@/lib/passkeys");
  return { ...actual, passkeysSupported: () => passkeyState.supported };
});

import EmailRegisterScreen from "@/app/auth/email-register";
import { ThemeProvider } from "@/lib/theme";
import { PasskeyError } from "@/lib/passkeys";

function renderScreen() {
  return render(createElement(ThemeProvider, null, createElement(EmailRegisterScreen)));
}

beforeEach(() => {
  mockReplace.mockClear();
  mockRegisterWithEmail.mockClear();
  mockRegisterWithPasskey.mockReset();
  passkeyState.enabled = false;
  passkeyState.supported = true;
});

describe("EmailRegisterScreen", () => {
  it("renders the form", async () => {
    await act(async () => { renderScreen(); });
    expect(screen.getByTestId("email-register-title")).toBeInTheDocument();
    expect(screen.getByTestId("email-register-name")).toBeInTheDocument();
    expect(screen.getByTestId("email-register-email")).toBeInTheDocument();
    expect(screen.getByTestId("email-register-password")).toBeInTheDocument();
    expect(screen.getByTestId("email-register-submit")).toBeInTheDocument();
  });

  it("creates the account when Enter is pressed in the password field", async () => {
    mockRegisterWithEmail.mockResolvedValueOnce(undefined);
    await act(async () => { renderScreen(); });
    await act(async () => {
      fireEvent.change(screen.getByTestId("email-register-name"), { target: { value: "Ada" } });
      fireEvent.change(screen.getByTestId("email-register-email"), { target: { value: "ada@x.com" } });
      fireEvent.change(screen.getByTestId("email-register-password"), { target: { value: "supersecret123" } });
    });
    await act(async () => {
      fireEvent.keyDown(screen.getByTestId("email-register-password"), { key: "Enter" });
    });
    await waitFor(() => {
      expect(mockRegisterWithEmail).toHaveBeenCalledWith("ada@x.com", "supersecret123", "Ada");
    });
  });

  it("creates one account however often Enter is pressed while the request is out", async () => {
    mockRegisterWithEmail.mockReturnValueOnce(new Promise(() => {}));
    await act(async () => { renderScreen(); });
    await act(async () => {
      fireEvent.change(screen.getByTestId("email-register-name"), { target: { value: "Ada" } });
      fireEvent.change(screen.getByTestId("email-register-email"), { target: { value: "ada@x.com" } });
      fireEvent.change(screen.getByTestId("email-register-password"), { target: { value: "supersecret123" } });
    });
    for (let i = 0; i < 3; i++) {
      await act(async () => {
        fireEvent.keyDown(screen.getByTestId("email-register-password"), { key: "Enter" });
      });
    }
    expect(mockRegisterWithEmail).toHaveBeenCalledTimes(1);
  });

  it("registers successfully and redirects to /(tabs)", async () => {
    mockRegisterWithEmail.mockResolvedValueOnce(undefined);

    await act(async () => { renderScreen(); });

    await act(async () => {
      fireEvent.change(screen.getByTestId("email-register-name"), {
        target: { value: "Alice" },
      });
      fireEvent.change(screen.getByTestId("email-register-email"), {
        target: { value: "alice@x.com" },
      });
      fireEvent.change(screen.getByTestId("email-register-password"), {
        target: { value: "supersecret123" },
      });
    });

    await act(async () => {
      fireEvent.click(screen.getByTestId("email-register-submit"));
    });

    await waitFor(() => {
      expect(mockRegisterWithEmail).toHaveBeenCalledWith(
        "alice@x.com",
        "supersecret123",
        "Alice",
      );
      expect(mockReplace).toHaveBeenCalledWith("/(tabs)");
    });
  });

  it("shows the duplicate-email message on AlreadyExists", async () => {
    mockRegisterWithEmail.mockRejectedValueOnce(
      new ConnectError("duplicate", Code.AlreadyExists),
    );

    await act(async () => { renderScreen(); });

    await act(async () => {
      fireEvent.change(screen.getByTestId("email-register-name"), {
        target: { value: "Alice" },
      });
      fireEvent.change(screen.getByTestId("email-register-email"), {
        target: { value: "taken@x.com" },
      });
      fireEvent.change(screen.getByTestId("email-register-password"), {
        target: { value: "supersecret123" },
      });
    });

    await act(async () => {
      fireEvent.click(screen.getByTestId("email-register-submit"));
    });

    await waitFor(() => {
      expect(screen.getByTestId("email-register-error")).toHaveTextContent(
        en.auth.register.errors.alreadyExists,
      );
    });
    expect(mockReplace).not.toHaveBeenCalled();
  });

  it("shows the weak-password / invalid-argument message on InvalidArgument", async () => {
    mockRegisterWithEmail.mockRejectedValueOnce(
      new ConnectError("password too short", Code.InvalidArgument),
    );

    await act(async () => { renderScreen(); });

    await act(async () => {
      fireEvent.change(screen.getByTestId("email-register-name"), {
        target: { value: "Bob" },
      });
      fireEvent.change(screen.getByTestId("email-register-email"), {
        target: { value: "bob@x.com" },
      });
      fireEvent.change(screen.getByTestId("email-register-password"), {
        target: { value: "short" },
      });
    });

    await act(async () => {
      fireEvent.click(screen.getByTestId("email-register-submit"));
    });

    await waitFor(() => {
      expect(screen.getByTestId("email-register-error")).toHaveTextContent(
        en.auth.register.errors.invalidArgument,
      );
    });
  });

  it("requires all three fields before calling the RPC", async () => {
    await act(async () => { renderScreen(); });

    await act(async () => {
      fireEvent.click(screen.getByTestId("email-register-submit"));
    });

    expect(mockRegisterWithEmail).not.toHaveBeenCalled();
    expect(screen.getByTestId("email-register-error")).toHaveTextContent(
      en.auth.register.errors.missingFields,
    );
  });
});

describe("EmailRegisterScreen passkeys", () => {
  async function fillNameAndEmail() {
    await act(async () => {
      fireEvent.change(screen.getByTestId("email-register-name"), { target: { value: "  Newt  " } });
      fireEvent.change(screen.getByTestId("email-register-email"), { target: { value: " new@x.com " } });
    });
  }

  it("offers no passkey button when the server has passkeys off", async () => {
    await act(async () => { renderScreen(); });
    expect(screen.queryByTestId("passkey-register")).not.toBeInTheDocument();
  });

  it("creates the account with a passkey and no password", async () => {
    passkeyState.enabled = true;
    mockRegisterWithPasskey.mockResolvedValueOnce(undefined);
    await act(async () => { renderScreen(); });
    await fillNameAndEmail();

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-register")); });

    expect(mockRegisterWithPasskey).toHaveBeenCalledWith("new@x.com", "Newt");
    expect(mockRegisterWithEmail).not.toHaveBeenCalled();
    await waitFor(() => expect(mockReplace).toHaveBeenCalledWith("/(tabs)"));
  });

  it("asks for a name and email before opening the passkey prompt", async () => {
    passkeyState.enabled = true;
    await act(async () => { renderScreen(); });

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-register")); });

    expect(mockRegisterWithPasskey).not.toHaveBeenCalled();
    expect(screen.getByTestId("email-register-error")).toHaveTextContent(en.auth.passkey.errors.missingFields);
  });

  it("stays quiet when the passkey prompt is dismissed", async () => {
    passkeyState.enabled = true;
    mockRegisterWithPasskey.mockRejectedValueOnce(new PasskeyError("cancelled"));
    await act(async () => { renderScreen(); });
    await fillNameAndEmail();

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-register")); });

    expect(screen.queryByTestId("email-register-error")).not.toBeInTheDocument();
    expect(mockReplace).not.toHaveBeenCalled();
  });

  it.each([
    [Code.InvalidArgument, en.auth.passkey.errors.createFailed],
    [Code.FailedPrecondition, en.auth.passkey.errors.createFailed],
    [Code.AlreadyExists, en.auth.register.errors.alreadyExists],
  ])("blames the passkey, not the form, when the server refuses the finished passkey with %s", async (code, message) => {
    passkeyState.enabled = true;
    mockRegisterWithPasskey.mockRejectedValueOnce(new PasskeyError("rejected", new ConnectError("no", code)));
    await act(async () => { renderScreen(); });
    await fillNameAndEmail();

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-register")); });

    await waitFor(() => {
      expect(screen.getByTestId("email-register-error")).toHaveTextContent(message);
    });
  });

  it("shows progress on the passkey button only, while the prompt is open", async () => {
    passkeyState.enabled = true;
    let finish: () => void = () => {};
    mockRegisterWithPasskey.mockReturnValueOnce(new Promise<void>((resolve) => { finish = resolve; }));
    await act(async () => { renderScreen(); });
    await fillNameAndEmail();

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-register")); });

    expect(screen.getByTestId("passkey-register")).toHaveTextContent(en.auth.passkey.waiting);
    expect(screen.getByTestId("email-register-submit")).toHaveTextContent(en.auth.register.submit);
    expect(screen.getByTestId("email-register-submit")).toBeDisabled();
    await act(async () => { finish(); });
  });

  it.each([
    [Code.AlreadyExists, en.auth.register.errors.alreadyExists],
    [Code.PermissionDenied, en.auth.passkey.errors.domainNotAllowed],
    [Code.InvalidArgument, en.auth.passkey.errors.invalidDetails],
    [Code.Internal, en.auth.passkey.errors.createFailed],
  ])("explains server refusal %s", async (code, message) => {
    passkeyState.enabled = true;
    mockRegisterWithPasskey.mockRejectedValueOnce(new ConnectError("no", code));
    await act(async () => { renderScreen(); });
    await fillNameAndEmail();

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-register")); });

    await waitFor(() => {
      expect(screen.getByTestId("email-register-error")).toHaveTextContent(message);
    });
  });
});
