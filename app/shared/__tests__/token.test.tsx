import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import type React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import "@/lib/i18n";

const state = {
  token: "tok" as string | undefined,
  accessToken: null as string | null,
  readingSession: false,
};
const mockPush = vi.fn();

vi.mock("expo-router", () => ({
  Link: ({ children, href }: { children: React.ReactNode; href: string }) =>
    createElement("span", { "data-href": href }, children),
  useLocalSearchParams: () => ({ token: state.token }),
  useRouter: () => ({ push: mockPush }),
}));
// React lifts a title and meta tags to the document's head from wherever they are rendered.
vi.mock("expo-router/head", () => ({
  default: ({ children }: { children: React.ReactNode }) => children,
}));
vi.mock("react-native-safe-area-context", () => ({
  useSafeAreaInsets: () => ({ top: 0, bottom: 0, left: 0, right: 0 }),
}));
vi.mock("lucide-react-native", () => {
  const Icon = () => null;
  return {
    ArrowRight: Icon,
    Camera: Icon,
    Hotel: Icon,
    MapPin: Icon,
    Plane: Icon,
    Sparkles: Icon,
    Ticket: Icon,
    Utensils: Icon,
  };
});
vi.mock("react-native-svg", () => ({
  default: () => null,
  Circle: () => null,
  Path: () => null,
}));
vi.mock("@/lib/hooks/useIsWide", () => ({ useIsWide: () => false }));
vi.mock("@/lib/auth", () => ({
  useAuth: () => ({
    accessToken: state.accessToken,
    isLoading: state.readingSession,
  }),
}));
vi.mock("@/lib/config", () => ({
  getConfig: () => ({ apiUrl: "https://api.example" }),
  getPublicUrl: (path: string) => `https://app.example${path}`,
}));

import SharedTripScreen from "../[token]";

const MEXICO = {
  trip: {
    title: "Mexico",
    description: "Nine days, two cities.",
    destination_country: "MX",
    start_date: "2027-03-20",
    end_date: "2027-03-24",
  },
  itinerary: [
    {
      day_number: 1,
      items: [
        {
          title: "Flight to Mexico City",
          type: "flight",
          description: "Booking: Air Canada",
        },
      ],
    },
    { day_number: 4, items: [{ title: "Chichen Itza", type: "activity" }] },
    { day_number: 0, items: [{ title: "Cenote swim" }] },
  ],
};

const answers = (...list: Array<[number, unknown]>) => {
  const fetch = vi.fn();
  for (const [status, body] of list)
    fetch.mockResolvedValueOnce({
      ok: status === 200,
      status,
      json: async () => body,
    });
  vi.stubGlobal("fetch", fetch);
  return fetch;
};

const settle = () => act(async () => new Promise((r) => setTimeout(r, 20)));
const show = async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retryDelay: 0 } },
  });
  await act(async () => {
    render(
      createElement(
        QueryClientProvider,
        { client },
        createElement(SharedTripScreen),
      ),
    );
  });
  await settle();
  return client;
};

beforeEach(() => {
  state.token = "tok";
  state.accessToken = null;
  state.readingSession = false;
  mockPush.mockReset();
  sessionStorage.clear();
});
afterEach(() => {
  vi.unstubAllGlobals();
});

describe("SharedTripScreen", () => {
  it("shows the trip: what it is, where and when, and its plan day by day", async () => {
    const fetch = answers([200, MEXICO]);
    await show();
    expect(fetch).toHaveBeenCalledWith("https://api.example/shared/tok");

    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent(
      "Mexico",
    );
    expect(screen.getByText("Shared trip · Mexico")).toBeInTheDocument();
    expect(
      screen.getByText("Sat, Mar 20 to Wed, Mar 24, 2027 · 5 days"),
    ).toBeInTheDocument();
    expect(screen.getByText("Nine days, two cities.")).toBeInTheDocument();

    expect(
      screen.getAllByRole("heading", { level: 3 }).map((h) => h.textContent),
    ).toEqual([
      "Sat, Mar 20",
      "Sun, Mar 21 to Mon, Mar 22",
      "Tue, Mar 23",
      "Wed, Mar 24",
    ]);
    expect(screen.getByText("Flight to Mexico City")).toBeInTheDocument();
    expect(screen.getByText("Booking: Air Canada")).toBeInTheDocument();
    expect(screen.getByText("Chichen Itza")).toBeInTheDocument();
  });

  it("says which days are open without offering to plan them", async () => {
    answers([200, MEXICO]);
    await show();
    expect(screen.getByText("2 open days")).toBeInTheDocument();
    expect(screen.getByText("Nothing planned yet")).toBeInTheDocument();
    expect(screen.queryByText("Ask for ideas")).toBeNull();
  });

  it("lists what has no day yet under its own heading", async () => {
    answers([200, MEXICO]);
    await show();
    const headings = screen
      .getAllByRole("heading", { level: 2 })
      .map((h) => h.textContent);
    expect(headings).toEqual([
      "Day by day",
      "Not on a day yet",
      "Planned with Toqui",
    ]);
    expect(screen.getByText("Cenote swim")).toBeInTheDocument();
  });

  it("invents no times of day and makes no sales pitch", async () => {
    answers([200, MEXICO]);
    await show();
    for (const gone of [
      /morning/i,
      /afternoon/i,
      /evening/i,
      /free/i,
      /credit card/i,
      /800/,
      /Google/,
      /categor/i,
    ])
      expect(screen.queryByText(gone)).toBeNull();
  });

  it("shows an undated trip by day number, and one with only loose items without a day list", async () => {
    answers([
      200,
      {
        trip: { title: "Someday" },
        itinerary: [{ day_number: 0, items: [{ title: "Cenote swim" }] }],
      },
    ]);
    await show();
    expect(screen.getByText("Shared trip")).toBeInTheDocument();
    expect(screen.getByText("No dates yet")).toBeInTheDocument();
    expect(screen.queryByText("Day by day")).toBeNull();
    expect(screen.getByText("Not on a day yet")).toBeInTheDocument();
    expect(screen.queryByTestId("shared-empty")).toBeNull();
  });

  it("says so when nothing is planned, whatever the trip's dates", async () => {
    answers([200, { trip: MEXICO.trip, itinerary: [] }]);
    await show();
    expect(screen.getByTestId("shared-empty")).toHaveTextContent(
      "Nothing is planned for this trip yet.",
    );
    expect(screen.queryByText("Day by day")).toBeNull();
    expect(screen.queryByTestId("open-days")).toBeNull();
  });

  it("sends a signed-out reader to the app's front door, to come back here after signing in", async () => {
    answers([200, MEXICO]);
    await show();
    fireEvent.click(screen.getByTestId("shared-open"));
    expect(screen.getByTestId("shared-open")).toHaveTextContent("Open Toqui");
    expect(mockPush).toHaveBeenCalledWith("/");
    expect(sessionStorage.getItem("toqui_post_login_redirect")).toBe(
      "/shared/tok",
    );
  });

  it("still opens the app where the browser keeps storage shut", async () => {
    answers([200, MEXICO]);
    await show();
    const shut = vi
      .spyOn(Storage.prototype, "setItem")
      .mockImplementation(() => {
        throw new Error("denied");
      });
    try {
      fireEvent.click(screen.getByTestId("shared-open"));
    } finally {
      shut.mockRestore();
    }
    expect(mockPush).toHaveBeenCalledWith("/");
  });

  it("offers a signed-in reader a trip of their own", async () => {
    state.accessToken = "token";
    answers([200, MEXICO]);
    await show();
    expect(screen.getByTestId("shared-open")).toHaveTextContent(
      "Plan a trip of your own",
    );
    fireEvent.click(screen.getByTestId("shared-open"));
    expect(mockPush).toHaveBeenCalledWith("/trips/new");
    expect(sessionStorage.getItem("toqui_post_login_redirect")).toBeNull();
  });

  it("holds the offer until it knows whether the reader is signed in", async () => {
    state.readingSession = true;
    answers([200, MEXICO]);
    await show();
    expect(screen.getByText("Planned with Toqui")).toBeInTheDocument();
    expect(screen.queryByTestId("shared-open")).toBeNull();
  });

  it("makes the mark a link home", async () => {
    answers([200, MEXICO]);
    await show();
    const mark = screen.getByRole("link", { name: "Toqui home" });
    expect(mark.closest("[data-href]")).toHaveAttribute("data-href", "/");
    // The mark is only a link: no come-back note, no second navigation of its own.
    fireEvent.click(mark);
    expect(mockPush).not.toHaveBeenCalled();
    expect(sessionStorage.getItem("toqui_post_login_redirect")).toBeNull();
  });

  it("titles the page with the trip and describes it for a link preview", async () => {
    answers([200, MEXICO]);
    await show();
    const meta = (property: string) =>
      document.head
        .querySelector(`meta[property="${property}"]`)
        ?.getAttribute("content");
    expect(document.title).toBe("Mexico — Toqui");
    expect(meta("og:title")).toBe("Mexico — Toqui");
    expect(meta("og:description")).toBe("Nine days, two cities.");
    expect(meta("og:url")).toBe("https://app.example/shared/tok");
  });

  it("describes a trip that has no description as a shared trip", async () => {
    answers([200, { trip: { title: "Someday" }, itinerary: [] }]);
    await show();
    expect(
      document.head
        .querySelector('meta[property="og:description"]')
        ?.getAttribute("content"),
    ).toBe("A trip shared from Toqui.");
  });

  it("keeps showing the trip when a later fetch of it fails", async () => {
    answers([200, MEXICO], [500, {}], [500, {}]);
    const client = await show();
    await act(async () => {
      await client.refetchQueries();
    });
    await settle();
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent(
      "Mexico",
    );
    expect(screen.queryByTestId("shared-error")).toBeNull();
  });

  it("waits with a spinner while the trip is fetched", async () => {
    vi.stubGlobal("fetch", vi.fn().mockReturnValue(new Promise(() => {})));
    await show();
    expect(screen.getByRole("progressbar")).toHaveAccessibleName(
      "Loading the trip",
    );
    expect(
      screen.getByRole("link", { name: "Toqui home" }),
    ).toBeInTheDocument();
  });

  it("says a link opens nothing, at once and without asking again", async () => {
    const fetch = answers([404, {}], [200, MEXICO]);
    await show();
    expect(screen.getByTestId("shared-gone")).toHaveTextContent(
      "This link doesn't open a trip",
    );
    expect(fetch).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByText("Open Toqui"));
    expect(mockPush).toHaveBeenCalledWith("/");
    expect(sessionStorage.getItem("toqui_post_login_redirect")).toBeNull();
  });

  it("says the same for an address with no token, and asks the server nothing", async () => {
    state.token = undefined;
    const fetch = answers([200, MEXICO]);
    await show();
    expect(screen.getByTestId("shared-gone")).toBeInTheDocument();
    expect(fetch).not.toHaveBeenCalled();
  });

  it("tries once more by itself when the server fails, then offers another try", async () => {
    const fetch = answers([500, {}], [500, {}], [200, MEXICO]);
    await show();
    expect(screen.getByTestId("shared-error")).toHaveTextContent(
      "The trip couldn't be loaded",
    );
    expect(screen.queryByTestId("shared-gone")).toBeNull();
    expect(fetch).toHaveBeenCalledTimes(2);

    await act(async () => {
      fireEvent.click(screen.getByText("Try Again"));
    });
    await settle();
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent(
      "Mexico",
    );
  });
});
