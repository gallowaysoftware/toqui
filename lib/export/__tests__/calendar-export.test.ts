import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";

const mockSave = vi.fn();
vi.mock("@/lib/export/saveTextFile", () => ({
  saveTextFile: (...args: unknown[]) => mockSave(...args),
}));
vi.mock("@/lib/config", () => ({
  getConfig: () => ({ apiUrl: "https://api.example.test" }),
}));

import {
  calendarFilename,
  downloadTripCalendar,
  hasCalendarDays,
} from "../calendar-export";

const ICS = [
  "BEGIN:VCALENDAR",
  "VERSION:2.0",
  "BEGIN:VEVENT",
  "UID:item-1@toqui.travel",
  "SUMMARY:Flight out",
  "END:VEVENT",
  "END:VCALENDAR",
  "",
].join("\r\n");
const NO_EVENTS = ["BEGIN:VCALENDAR", "VERSION:2.0", "END:VCALENDAR", ""].join(
  "\r\n",
);

const fetchMock = vi.fn();
const refresh = vi.fn();
const answer = (body: string) => ({
  ok: true,
  status: 200,
  text: () => Promise.resolve(body),
});
const tokenOf = (call: number) =>
  fetchMock.mock.calls[call]![1].headers.Authorization;
const trip = { id: "trip-1", title: "Mexico 2027!" };

beforeEach(() => {
  vi.clearAllMocks();
  vi.stubGlobal("fetch", fetchMock);
});
afterEach(() => vi.unstubAllGlobals());

describe("downloadTripCalendar", () => {
  it("saves the server's calendar under the trip's name, as an .ics file", async () => {
    fetchMock.mockResolvedValueOnce(answer(ICS));
    await expect(downloadTripCalendar(trip, "token-1", refresh)).resolves.toBe(
      "saved",
    );

    expect(fetchMock.mock.calls[0]![0]).toBe(
      "https://api.example.test/api/trips/trip-1/export/ical",
    );
    expect(tokenOf(0)).toBe("Bearer token-1");
    expect(refresh).not.toHaveBeenCalled();
    expect(mockSave).toHaveBeenCalledWith(
      "Mexico_2027__itinerary.ics",
      "text/calendar",
      ICS,
      "com.apple.ical.ics",
    );
  });

  it("saves nothing when the calendar has no events", async () => {
    fetchMock.mockResolvedValueOnce(answer(NO_EVENTS));
    await expect(downloadTripCalendar(trip, "token-1", refresh)).resolves.toBe(
      "empty",
    );
    expect(mockSave).not.toHaveBeenCalled();
  });

  it("does not take the words in an event's text for an event", async () => {
    const mention = NO_EVENTS.replace(
      "END:VCALENDAR",
      "X-WR-CALDESC:notes say BEGIN:VEVENT\r\nEND:VCALENDAR",
    );
    fetchMock.mockResolvedValueOnce(answer(mention));
    await expect(downloadTripCalendar(trip, "token-1", refresh)).resolves.toBe(
      "empty",
    );
  });

  it("reads a calendar written with bare newlines", async () => {
    fetchMock.mockResolvedValueOnce(answer(ICS.replace(/\r\n/g, "\n")));
    await expect(downloadTripCalendar(trip, "token-1", refresh)).resolves.toBe(
      "saved",
    );
  });

  it("refreshes an expired sign-in once and tries again with the new one", async () => {
    fetchMock
      .mockResolvedValueOnce({ ok: false, status: 401 })
      .mockResolvedValueOnce(answer(ICS));
    refresh.mockResolvedValueOnce("token-2");
    await downloadTripCalendar(trip, "expired", refresh);

    expect(refresh).toHaveBeenCalledTimes(1);
    expect(tokenOf(1)).toBe("Bearer token-2");
    expect(mockSave).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["the sign-in cannot be refreshed", 401, null, 1],
    ["the new sign-in is refused too", 401, "token-2", 2],
    ["the trip is not theirs to export", 404, null, 1],
    ["the server fails", 500, null, 1],
  ])("fails and saves nothing when %s", async (_, status, fresh, calls) => {
    fetchMock.mockResolvedValue({ ok: false, status });
    refresh.mockResolvedValue(fresh);
    await expect(
      downloadTripCalendar(trip, "token-1", refresh),
    ).rejects.toThrow(`calendar export failed: ${status}`);
    expect(fetchMock).toHaveBeenCalledTimes(calls);
    // Only a refused sign-in is worth a new one: refreshing rotates the token.
    expect(refresh).toHaveBeenCalledTimes(status === 401 ? 1 : 0);
    expect(mockSave).not.toHaveBeenCalled();
  });

  it("fails, and does not call the trip undated, when the body cannot be read as text", async () => {
    fetchMock.mockResolvedValueOnce({
      ok: true,
      status: 200,
      text: () => Promise.resolve(null),
    });
    await expect(
      downloadTripCalendar(trip, "token-1", refresh),
    ).rejects.toThrow("calendar export failed: unreadable");
    expect(mockSave).not.toHaveBeenCalled();
  });

  it("keeps a trip id's odd characters inside its part of the address", async () => {
    fetchMock.mockResolvedValueOnce(answer(ICS));
    await downloadTripCalendar({ id: "a/b?c", title: "T" }, "token-1", refresh);
    expect(fetchMock.mock.calls[0]![0]).toBe(
      "https://api.example.test/api/trips/a%2Fb%3Fc/export/ical",
    );
  });
});

describe("calendarFilename", () => {
  it("keeps letters and digits and turns the rest into underscores", () => {
    expect(calendarFilename("São Paulo / 2027")).toBe(
      "S_o_Paulo___2027_itinerary.ics",
    );
  });
});

describe("hasCalendarDays", () => {
  const seconds = (iso: string) => ({
    seconds: BigInt(Math.floor(new Date(iso).getTime() / 1000)),
  });
  const timed = { title: "Flight", startTime: seconds("2027-03-20T10:00:00Z") };
  const untimed = { title: "Free day" };
  // The export code reads only these fields, so the full protobuf shapes are not built.
  const tripWith = (startDate: string, endDate = ""): any => ({
    id: "trip-1",
    title: "Test Trip",
    startDate,
    endDate,
  });
  const plan = (
    ...days: Array<{ dayNumber: number; items: Array<Record<string, unknown>> }>
  ): any => ({ days });

  it("is true on a dated trip when something is on a day", () => {
    expect(
      hasCalendarDays(
        tripWith("2027-03-20"),
        plan({ dayNumber: 2, items: [untimed] }),
      ),
    ).toBe(true);
  });

  it("is false on a dated trip when nothing is on a day yet", () => {
    expect(
      hasCalendarDays(
        tripWith("2027-03-20"),
        plan({ dayNumber: 0, items: [untimed] }),
      ),
    ).toBe(false);
    expect(hasCalendarDays(tripWith("2027-03-20"), plan())).toBe(false);
  });

  it("is true without a start date when one item has its own start time", () => {
    expect(
      hasCalendarDays(
        tripWith(""),
        plan({ dayNumber: 1, items: [untimed, timed] }),
      ),
    ).toBe(true);
    expect(
      hasCalendarDays(tripWith(""), plan({ dayNumber: 0, items: [timed] })),
    ).toBe(true);
  });

  it("is false without a start date when nothing has a start time", () => {
    const endOnly = {
      title: "Checkout",
      endTime: seconds("2027-03-21T11:00:00Z"),
    };
    expect(
      hasCalendarDays(
        tripWith(""),
        plan({ dayNumber: 1, items: [untimed, endOnly] }),
      ),
    ).toBe(false);
  });

  it("does not take an end date for a start date", () => {
    expect(
      hasCalendarDays(
        tripWith("", "2027-03-28"),
        plan({ dayNumber: 1, items: [untimed] }),
      ),
    ).toBe(false);
  });
});
