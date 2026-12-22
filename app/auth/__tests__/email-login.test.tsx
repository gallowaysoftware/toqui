import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, act, waitFor } from "@testing-library/react";
import { createElement } from "react";
import en from "@/messages/en.json";
import { Code, ConnectError } from "@connectrpc/connect";

// ---------- mocks ----------

const mockReplace = vi.fn();
const mockLoginWithEmail = vi.fn();
const mockLoginWithPasskey = vi.fn();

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
  useAuth: () => ({ loginWithEmail: mockLoginWithEmail, loginWithPasskey: mockLoginWithPasskey }),
}));

const passkeyState = { enabled: false, supported: true };

vi.mock("@/lib/hooks/useAuthProviders", () => ({
  useAuthProviders: () => ({ data: { passkeys: passkeyState.enabled } }),
}));

vi.mock("@/lib/passkeys", async () => {
  const actual = await vi.importActual<typeof import("@/lib/passkeys")>("@/lib/passkeys");
  return { ...actual, passkeysSupported: () => passkeyState.supported };
});

import EmailLoginScreen from "@/app/auth/email-login";
import { ThemeProvider } from "@/lib/theme";
import { PasskeyError } from "@/lib/passkeys";

function renderScreen() {
  return render(createElement(ThemeProvider, null, createElement(EmailLoginScreen)));
}

beforeEach(() => {
  mockReplace.mockClear();
  mockLoginWithEmail.mockClear();
  mockLoginWithPasskey.mockReset();
  passkeyState.enabled = false;
  passkeyState.supported = true;
});

describe("EmailLoginScreen", () => {
  it("renders the form", async () => {
    await act(async () => { renderScreen(); });
    expect(screen.getByTestId("email-login-title")).toBeInTheDocument();
    expect(screen.getByTestId("email-login-email")).toBeInTheDocument();
    expect(screen.getByTestId("email-login-password")).toBeInTheDocument();
    expect(screen.getByTestId("email-login-submit")).toBeInTheDocument();
  });

  it("signs in when Enter is pressed in the password field", async () => {
    mockLoginWithEmail.mockResolvedValueOnce(undefined);
    await act(async () => { renderScreen(); });
    await act(async () => {
      fireEvent.change(screen.getByTestId("email-login-email"), { target: { value: "user@x.com" } });
      fireEvent.change(screen.getByTestId("email-login-password"), { target: { value: "supersecret123" } });
    });
    await act(async () => {
      fireEvent.keyDown(screen.getByTestId("email-login-password"), { key: "Enter" });
    });
    await waitFor(() => {
      expect(mockLoginWithEmail).toHaveBeenCalledWith("user@x.com", "supersecret123");
    });
  });

  it("signs in once however often Enter is pressed while the request is out", async () => {
    mockLoginWithEmail.mockReturnValueOnce(new Promise(() => {}));
    await act(async () => { renderScreen(); });
    await act(async () => {
      fireEvent.change(screen.getByTestId("email-login-email"), { target: { value: "user@x.com" } });
      fireEvent.change(screen.getByTestId("email-login-password"), { target: { value: "supersecret123" } });
    });
    for (let i = 0; i < 3; i++) {
      await act(async () => {
        fireEvent.keyDown(screen.getByTestId("email-login-password"), { key: "Enter" });
      });
    }
    expect(mockLoginWithEmail).toHaveBeenCalledTimes(1);
  });

  it("logs in successfully and redirects to /(tabs)", async () => {
    mockLoginWithEmail.mockResolvedValueOnce(undefined);

    await act(async () => { renderScreen(); });

    await act(async () => {
      fireEvent.change(screen.getByTestId("email-login-email"), {
        target: { value: "user@x.com" },
      });
      fireEvent.change(screen.getByTestId("email-login-password"), {
        target: { value: "supersecret123" },
      });
    });

    await act(async () => {
      fireEvent.click(screen.getByTestId("email-login-submit"));
    });

    await waitFor(() => {
      expect(mockLoginWithEmail).toHaveBeenCalledWith("user@x.com", "supersecret123");
      expect(mockReplace).toHaveBeenCalledWith("/(tabs)");
    });
  });

  it("shows the invalid-credentials message on Unauthenticated", async () => {
    mockLoginWithEmail.mockRejectedValueOnce(
      new ConnectError("bad creds", Code.Unauthenticated),
    );

    await act(async () => { renderScreen(); });

    await act(async () => {
      fireEvent.change(screen.getByTestId("email-login-email"), {
        target: { value: "user@x.com" },
      });
      fireEvent.change(screen.getByTestId("email-login-password"), {
        target: { value: "wrong-password" },
      });
    });

    await act(async () => {
      fireEvent.click(screen.getByTestId("email-login-submit"));
    });

    await waitFor(() => {
      expect(screen.getByTestId("email-login-error")).toHaveTextContent(
        en.auth.login.errors.invalidCredentials,
      );
    });
    expect(mockReplace).not.toHaveBeenCalled();
  });

  it("requires both email and password before calling the RPC", async () => {
    await act(async () => { renderScreen(); });

    await act(async () => {
      fireEvent.click(screen.getByTestId("email-login-submit"));
    });

    expect(mockLoginWithEmail).not.toHaveBeenCalled();
    expect(screen.getByTestId("email-login-error")).toHaveTextContent(
      en.auth.login.errors.missingFields,
    );
  });

  it("shows the generic error on unknown failures", async () => {
    mockLoginWithEmail.mockRejectedValueOnce(new Error("network exploded"));

    await act(async () => { renderScreen(); });

    await act(async () => {
      fireEvent.change(screen.getByTestId("email-login-email"), {
        target: { value: "u@x.com" },
      });
      fireEvent.change(screen.getByTestId("email-login-password"), {
        target: { value: "supersecret123" },
      });
    });

    await act(async () => {
      fireEvent.click(screen.getByTestId("email-login-submit"));
    });

    await waitFor(() => {
      expect(screen.getByTestId("email-login-error")).toHaveTextContent(
        en.auth.login.errors.generic,
      );
    });
  });
});

describe("EmailLoginScreen passkeys", () => {
  it("offers no passkey button when the server has passkeys off", async () => {
    await act(async () => { renderScreen(); });
    expect(screen.queryByTestId("passkey-login")).not.toBeInTheDocument();
  });

  it("offers no passkey button in a browser without WebAuthn", async () => {
    passkeyState.enabled = true;
    passkeyState.supported = false;
    await act(async () => { renderScreen(); });
    expect(screen.queryByTestId("passkey-login")).not.toBeInTheDocument();
  });

  it("signs in with a passkey without asking for an email", async () => {
    passkeyState.enabled = true;
    mockLoginWithPasskey.mockResolvedValueOnce(undefined);
    await act(async () => { renderScreen(); });

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-login")); });

    expect(mockLoginWithPasskey).toHaveBeenCalledTimes(1);
    expect(mockLoginWithEmail).not.toHaveBeenCalled();
    await waitFor(() => expect(mockReplace).toHaveBeenCalledWith("/(tabs)"));
  });

  it("stays quiet when the passkey prompt is dismissed, and lets the user try again", async () => {
    passkeyState.enabled = true;
    mockLoginWithPasskey.mockRejectedValueOnce(new PasskeyError("cancelled"));
    await act(async () => { renderScreen(); });

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-login")); });

    expect(screen.queryByTestId("email-login-error")).not.toBeInTheDocument();
    expect(mockReplace).not.toHaveBeenCalled();
    expect(screen.getByTestId("passkey-login")).not.toBeDisabled();
  });

  it("shows a passkey error when the server rejects the passkey", async () => {
    passkeyState.enabled = true;
    mockLoginWithPasskey.mockRejectedValueOnce(new ConnectError("passkey sign-in failed", Code.Unauthenticated));
    await act(async () => { renderScreen(); });

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-login")); });

    await waitFor(() => {
      expect(screen.getByTestId("email-login-error")).toHaveTextContent(en.auth.passkey.errors.signInFailed);
    });
  });

  it("says so when the address is locked out", async () => {
    passkeyState.enabled = true;
    mockLoginWithPasskey.mockRejectedValueOnce(new ConnectError("too many", Code.ResourceExhausted));
    await act(async () => { renderScreen(); });

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-login")); });

    await waitFor(() => {
      expect(screen.getByTestId("email-login-error")).toHaveTextContent(en.auth.passkey.errors.tooManyAttempts);
    });
  });

  it("shows progress on the passkey button only, while the prompt is open", async () => {
    passkeyState.enabled = true;
    let finish: () => void = () => {};
    mockLoginWithPasskey.mockReturnValueOnce(new Promise<void>((resolve) => { finish = resolve; }));
    await act(async () => { renderScreen(); });

    await act(async () => { fireEvent.click(screen.getByTestId("passkey-login")); });

    expect(screen.getByTestId("passkey-login")).toHaveTextContent(en.auth.passkey.waiting);
    expect(screen.getByTestId("email-login-submit")).toHaveTextContent(en.auth.login.submit);
    expect(screen.getByTestId("email-login-submit")).toBeDisabled();
    await act(async () => { finish(); });
  });

  it("still signs in with a password when passkeys are offered", async () => {
    passkeyState.enabled = true;
    mockLoginWithEmail.mockResolvedValueOnce(undefined);
    await act(async () => { renderScreen(); });

    await act(async () => {
      fireEvent.change(screen.getByTestId("email-login-email"), { target: { value: "u@x.com" } });
      fireEvent.change(screen.getByTestId("email-login-password"), { target: { value: "supersecret123" } });
    });
    await act(async () => { fireEvent.click(screen.getByTestId("email-login-submit")); });

    expect(mockLoginWithEmail).toHaveBeenCalledWith("u@x.com", "supersecret123");
    expect(mockLoginWithPasskey).not.toHaveBeenCalled();
  });
});
