import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen } from "@testing-library/react";
import { createElement } from "react";
import "@/lib/i18n";

const layout = { wide: false };
vi.mock("@/lib/hooks/useIsWide", () => ({ useIsWide: () => layout.wide }));
vi.mock("expo-router", () => ({
  Link: ({
    children,
    href,
    dismissTo,
    asChild,
  }: {
    children: React.ReactNode;
    href: string;
    dismissTo?: boolean;
    asChild?: boolean;
  }) =>
    createElement(
      "span",
      {
        "data-href": href,
        "data-dismiss-to": String(!!dismissTo),
        "data-as-child": String(!!asChild),
      },
      children,
    ),
}));
vi.mock("react-native-svg", () => ({
  default: () => null,
  Circle: () => null,
  Path: () => null,
}));

import { AuthDivider, AuthError, AuthShell, AuthSwitch } from "../AuthShell";

function shell(props: { homeLink?: boolean } = {}) {
  return createElement(AuthShell, {
    title: "Welcome back",
    subtitle: "Sign in to continue.",
    children: createElement("span", null, "the form"),
    ...props,
  });
}

describe("AuthShell", () => {
  beforeEach(() => {
    layout.wide = false;
  });

  it("puts the title, the subtitle and the form in one column on a phone", () => {
    render(shell({ homeLink: true }));
    expect(
      screen.getByRole("heading", { name: "Welcome back" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Sign in to continue.")).toBeInTheDocument();
    expect(screen.getByText("the form")).toBeInTheDocument();
    expect(screen.queryByTestId("auth-panel")).toBeNull();
    expect(screen.queryByRole("link")).toBeNull();
    expect(screen.getAllByText("toqui")).toHaveLength(1);
  });

  it("adds a panel on a wide screen, with the name in it and not above the form", () => {
    layout.wide = true;
    render(shell());
    expect(screen.getByTestId("auth-panel")).toBeInTheDocument();
    expect(screen.getAllByText("toqui")).toHaveLength(1);
    expect(
      screen.getByText("Every booking, every day, on one page."),
    ).toBeInTheDocument();
    // A first-run screen is sent straight back from the landing page.
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("makes the panel's name the way home when asked to", () => {
    layout.wide = true;
    render(shell({ homeLink: true }));
    const home = screen.getByRole("link", { name: "Toqui home" });
    const link = home.closest("[data-href]");
    expect(link).toHaveAttribute("data-href", "/");
    // Back to the landing page already underneath, not a second copy on top of it.
    expect(link).toHaveAttribute("data-dismiss-to", "true");
    // The pressable is the link; a bare Link would wrap the mark in text.
    expect(link).toHaveAttribute("data-as-child", "true");
  });
});

describe("AuthError", () => {
  it("renders nothing without a message", () => {
    const { container } = render(
      createElement(AuthError, { message: null, testID: "err" }),
    );
    expect(container).toBeEmptyDOMElement();
  });

  it("announces the message", () => {
    render(
      createElement(AuthError, { message: "Wrong password", testID: "err" }),
    );
    const message = screen.getByTestId("err");
    expect(message).toHaveTextContent("Wrong password");
    expect(message).toHaveAttribute("aria-live", "assertive");
  });
});

describe("AuthDivider and AuthSwitch", () => {
  it("show their words", () => {
    render(
      createElement(
        "div",
        null,
        createElement(AuthDivider, { label: "or use your password" }),
        createElement(AuthSwitch, {
          prompt: "No account?",
          children: createElement(
            "a",
            { href: "/auth/email-register" },
            "Create one",
          ),
        }),
      ),
    );
    expect(screen.getByText("or use your password")).toBeInTheDocument();
    expect(screen.getByText("No account?")).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Create one" }),
    ).toBeInTheDocument();
  });
});
