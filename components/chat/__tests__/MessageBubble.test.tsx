import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { MessageBubble } from "../MessageBubble";
import "@/lib/i18n";
import type { ChatMessage } from "@/lib/hooks/useChat";

/** Normalize hex (#rrggbb) to rgb(r, g, b) for comparison with computed styles */
function hexToRgb(hex: string): string {
  const r = parseInt(hex.slice(1, 3), 16);
  const g = parseInt(hex.slice(3, 5), 16);
  const b = parseInt(hex.slice(5, 7), 16);
  return `rgb(${r}, ${g}, ${b})`;
}

function expectBgColor(el: HTMLElement, hex: string) {
  const actual = el.style.backgroundColor;
  // React Native Web may return hex or rgb
  expect(actual === hex || actual === hexToRgb(hex)).toBe(true);
}

// Use vi.hoisted so mockColors is available in hoisted vi.mock factories
const mockColors = vi.hoisted(() => ({
  surface: "#ffffff",
  surfaceSecondary: "#f9fafb",
  surfaceTertiary: "#f3f4f6",
  border: "#e5e7eb",
  borderStrong: "#d1d5db",
  textPrimary: "#111827",
  textSecondary: "#4b5563",
  textTertiary: "#5f6673",
  accent: "#e8654a",
  accentHover: "#c44a32",
  accentSoft: "#fef2f0",
  error: "#dc2626",
  errorBg: "#fef2f2",
  success: "#16a34a",
  successBg: "#f0fdf4",
  userBubble: "#e8654a",
  userBubbleText: "#ffffff",
  inputBg: "#ffffff",
  inputBorder: "#d1d5db",
}));

vi.mock("@/lib/theme", () => ({
  useTheme: () => ({ colors: mockColors, mode: "light", isDark: false, setMode: () => {} }),
}));

vi.mock("@/lib/auth", () => ({
  useAuth: () => ({
    user: { id: "u1", email: "test@example.com", name: "Test User", tier: "free" },
    accessToken: null,
    refreshToken: null,
    isLoading: false,
    login: () => Promise.resolve(),
    logout: () => Promise.resolve(),
    refreshTokens: () => Promise.resolve(null),
    setTokensManually: () => Promise.resolve(),
  }),
}));

// Mock react-native-markdown-display to render children as plain HTML
vi.mock("react-native-markdown-display", () => ({
  __esModule: true,
  default: ({ children }: { children: string }) => (
    <div data-testid="markdown-content">{children}</div>
  ),
}));

function makeMessage(overrides: Partial<ChatMessage>): ChatMessage {
  return {
    id: "msg-1",
    role: "user",
    content: "Hello world",
    ...overrides,
  };
}

describe("MessageBubble", () => {
  describe("user messages", () => {
    it("renders user message content as plain text, not markdown", () => {
      render(<MessageBubble message={makeMessage({ role: "user", content: "Book me a flight" })} />);
      expect(screen.getByText("Book me a flight")).toBeInTheDocument();
      // User messages should NOT go through Markdown renderer
      expect(screen.queryByTestId("markdown-content")).toBeNull();
    });

    it("applies user bubble background color", () => {
      render(<MessageBubble message={makeMessage({ role: "user", content: "test" })} />);
      // Find the text node and walk up to the bubble (the element with userBubble bg)
      const textEl = screen.getByText("test");
      const bubble = textEl.parentElement as HTMLElement;
      expectBgColor(bubble, mockColors.userBubble);
    });

    it("shows no avatar beside the reader's own message", () => {
      render(<MessageBubble message={makeMessage({ role: "user", content: "hi" })} />);
      expect(screen.queryByText("TU")).toBeNull();
      expect(screen.getByLabelText("Your message")).toBeInTheDocument();
    });

    it("names and pictures another traveller on a shared trip", () => {
      const other = makeMessage({
        role: "user",
        content: "hi",
        senderUserId: "u2",
        senderName: "Ana Lima",
        senderEmail: "ana@example.com",
      });
      const { rerender } = render(<MessageBubble message={other} />);
      expect(screen.getByText("Ana Lima")).toBeInTheDocument();
      expect(screen.getByText("AL")).toBeInTheDocument();
      expect(screen.getByLabelText("Ana Lima says")).toBeInTheDocument();
      rerender(<MessageBubble message={other} showSpeaker={false} />);
      expect(screen.queryByText("AL")).toBeNull();
    });
  });

  describe("assistant messages", () => {
    it("renders assistant message content through Markdown component", () => {
      render(
        <MessageBubble message={makeMessage({ role: "assistant", content: "**Bold** text" })} />,
      );
      const md = screen.getByTestId("markdown-content");
      expect(md).toBeInTheDocument();
      expect(md.textContent).toBe("**Bold** text");
    });

    it("sets the assistant's words on the page, not in a box", () => {
      render(<MessageBubble message={makeMessage({ role: "assistant", content: "hi" })} />);
      const md = screen.getByTestId("markdown-content");
      expect((md.parentElement as HTMLElement).style.backgroundColor).toBe("");
      expect(screen.queryByTestId("message-error")).toBeNull();
    });

    it("labels what the assistant wrote as AI-generated", () => {
      render(<MessageBubble message={makeMessage({ role: "assistant", content: "hi" })} />);
      expect(
        screen.getByText("AI-generated · verify details independently"),
      ).toBeInTheDocument();
    });

    it("names the speaker only on the first of a run of messages", () => {
      const message = makeMessage({ role: "assistant", content: "hi" });
      const { rerender } = render(<MessageBubble message={message} />);
      expect(screen.getByText("Toqui")).toBeInTheDocument();
      rerender(<MessageBubble message={message} showSpeaker={false} />);
      expect(screen.queryByText("Toqui")).toBeNull();
    });
  });

  describe("system messages", () => {
    it("renders system message with italic centered text", () => {
      render(
        <MessageBubble message={makeMessage({ role: "system", content: "Trip created" })} />,
      );
      expect(screen.getByText("Trip created")).toBeInTheDocument();
    });

    it("applies surfaceTertiary background for system messages", () => {
      const { container } = render(
        <MessageBubble message={makeMessage({ role: "system", content: "info" })} />,
      );
      const bubble = container.firstChild as HTMLElement;
      expectBgColor(bubble, mockColors.surfaceTertiary);
    });

    it("does not render markdown for system messages", () => {
      render(
        <MessageBubble message={makeMessage({ role: "system", content: "**not bold**" })} />,
      );
      // System messages use plain Text, not Markdown
      expect(screen.queryByTestId("markdown-content")).toBeNull();
      expect(screen.getByText("**not bold**")).toBeInTheDocument();
    });
  });

  describe("persona header", () => {
    it("shows persona name and dot for assistant messages with personaName", () => {
      render(
        <MessageBubble
          message={makeMessage({
            role: "assistant",
            content: "I can help",
            personaName: "Chef Marco",
            personaAccentColor: "#ff0000",
          })}
        />,
      );
      expect(screen.getByText("Chef Marco")).toBeInTheDocument();
    });

    it("does not show persona header for user messages even if personaName is set", () => {
      render(
        <MessageBubble
          message={makeMessage({
            role: "user",
            content: "hi",
            personaName: "Chef Marco",
          })}
        />,
      );
      expect(screen.queryByText("Chef Marco")).toBeNull();
    });

    it("does not show persona name when personaName is absent", () => {
      render(
        <MessageBubble message={makeMessage({ role: "assistant", content: "hi" })} />,
      );
      // Default label is "Toqui", no extra persona name text
      expect(screen.queryByText("Chef Marco")).toBeNull();
      expect(screen.queryByText("Guide")).toBeNull();
    });

    it("marks a persona with the accent colour when it has none of its own", () => {
      render(
        <MessageBubble
          message={makeMessage({
            role: "assistant",
            content: "test",
            personaName: "Guide",
            personaAccentColor: undefined,
          })}
        />,
      );
      expect(screen.getByText("Guide")).toBeInTheDocument();
      expectBgColor(screen.getByTestId("speaker-dot"), mockColors.accent);
    });

    it("marks a persona with its own colour when it has one", () => {
      render(
        <MessageBubble
          message={makeMessage({
            role: "assistant",
            content: "test",
            personaName: "Guide",
            personaAccentColor: "#00ff00",
          })}
        />,
      );
      expect(screen.getByText("Guide")).toBeInTheDocument();
      expectBgColor(screen.getByTestId("speaker-dot"), "#00ff00");
    });
  });

  describe("error styling", () => {
    it("applies error background and border when isError is true", () => {
      render(
        <MessageBubble
          message={makeMessage({
            role: "assistant",
            content: "Something went wrong",
            isError: true,
          })}
        />,
      );
      const md = screen.getByTestId("markdown-content");
      const bubble = md.parentElement as HTMLElement;
      expectBgColor(bubble, mockColors.errorBg);
      // RN web may split borderColor into individual sides
      const hasBorder =
        bubble.style.borderColor === mockColors.error ||
        bubble.style.borderColor === hexToRgb(mockColors.error) ||
        bubble.style.borderTopColor !== "";
      expect(hasBorder).toBe(true);
    });

    it("does not label an error as AI-generated", () => {
      render(
        <MessageBubble
          message={makeMessage({ role: "assistant", content: "Something went wrong", isError: true })}
        />,
      );
      expect(screen.queryByText(/AI-generated/)).toBeNull();
    });
  });
});
