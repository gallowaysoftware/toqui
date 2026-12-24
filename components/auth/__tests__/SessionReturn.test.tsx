import { beforeEach, describe, expect, it, vi } from "vitest";
import { render } from "@testing-library/react";
import { takePage } from "@/lib/sessionReturn";
import { SessionReturn } from "../SessionReturn";

const replace = vi.fn();
const router = { replace };
let href = "/";
vi.mock("expo-router", () => ({
  useRouter: () => router,
  usePathname: () => href.split("?")[0],
  useUnstableGlobalHref: () => href,
}));

const person = { id: "u-1", email: "a@b", name: "A" };
type Auth = {
  accessToken: string | null;
  refreshToken: string | null;
  user: typeof person | null;
  isLoading: boolean;
  endedUserId: string | null;
};
const loading: Auth = { accessToken: null, refreshToken: null, user: null, isLoading: true, endedUserId: null };
const signedIn: Auth = { accessToken: "at", refreshToken: "rt", user: person, isLoading: false, endedUserId: null };
const ended: Auth = { ...loading, isLoading: false, endedUserId: "u-1" };
const signedOut: Auth = { ...ended, endedUserId: null };
let auth: Auth = signedIn;
vi.mock("@/lib/auth", () => ({ useAuth: () => auth }));

function mount(at: string, state: Auth) {
  href = at;
  auth = state;
  const view = render(<SessionReturn />);
  return (nextHref: string, nextState: Auth) => {
    href = nextHref;
    auth = nextState;
    view.rerender(<SessionReturn />);
  };
}

beforeEach(() => {
  replace.mockClear();
  takePage("");
});

describe("SessionReturn", () => {
  it("goes to sign in when the session ends, and back once signed in", () => {
    const go = mount("/trips/1/chat", signedIn);
    expect(replace).not.toHaveBeenCalled();
    go("/trips/1/chat", ended);
    expect(replace.mock.calls).toEqual([["/"]]);

    go("/", ended);
    go("/auth/email-login", ended);
    go("/auth/email-login", signedIn);
    expect(replace).toHaveBeenCalledTimes(1);
    go("/", signedIn);
    expect(replace.mock.calls).toEqual([["/"], ["/trips/1/chat"]]);
  });

  it("leaves someone else who signs in on the home page", () => {
    const go = mount("/trips/1", ended);
    go("/", ended);
    replace.mockClear();
    go("/", { ...signedIn, user: { ...person, id: "u-2" } });
    expect(replace).not.toHaveBeenCalled();
  });

  it.each(["/", "/shared/abc", "/trips/invite?token=x", "/privacy", "/auth/callback?code=x"])("stays on %s when the session ends", (at) => {
    mount(at, ended);
    expect(replace).not.toHaveBeenCalled();
  });

  it("asks for a sign-in when a trip is opened signed out, and then shows it to whoever signs in", () => {
    const go = mount("/trips/1", loading);
    expect(replace).not.toHaveBeenCalled();
    go("/trips/1", signedOut);
    expect(replace.mock.calls).toEqual([["/"]]);
    go("/", signedOut);
    go("/", signedIn);
    expect(replace.mock.calls).toEqual([["/"], ["/trips/1"]]);
  });

  it.each(["/", "/shared/abc", "/trips/invite?token=x", "/companion", "/settings"])(
    "leaves %s open to someone signed out",
    (at) => {
      const go = mount(at, loading);
      go(at, signedOut);
      expect(replace).not.toHaveBeenCalled();
    },
  );

  it("lets someone whose session ended open the tabs from the sign-in page", () => {
    const go = mount("/settings", signedIn);
    go("/settings", ended);
    expect(replace.mock.calls).toEqual([["/"]]);
    go("/", ended);
    go("/settings", ended);
    expect(replace).toHaveBeenCalledTimes(1);
  });

  it("waits while a stored session is still coming in from another tab", () => {
    const go = mount("/trips/1", signedIn);
    go("/trips/1", { ...signedOut, user: person });
    expect(replace).not.toHaveBeenCalled();
  });

  it("does not hand on the page of someone who signed out themselves", () => {
    const go = mount("/settings", signedIn);
    go("/settings", signedOut);
    go("/trips/1", signedOut);
    expect(replace.mock.calls).toEqual([["/"]]);
    go("/", signedOut);
    go("/", { ...signedIn, user: { ...person, id: "u-2" } });
    expect(replace).toHaveBeenCalledTimes(1);
  });

  it("does nothing for someone who signed out themselves", () => {
    const go = mount("/settings", signedIn);
    go("/settings", signedOut);
    go("/companion", signedOut);
    expect(replace).not.toHaveBeenCalled();
  });

  it("forgets the page once a sign-in has led elsewhere", () => {
    const go = mount("/trips/1", ended);
    go("/shared/abc", signedIn);
    go("/", signedIn);
    expect(replace.mock.calls).toEqual([["/"]]);
  });
});
