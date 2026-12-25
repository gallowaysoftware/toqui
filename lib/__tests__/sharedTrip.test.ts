import { describe, it, expect, vi, afterEach } from "vitest";
import { HttpError } from "@/lib/hooks/useCollaborators";
import { countryName, fetchSharedTrip, sharedTrip } from "@/lib/sharedTrip";

const answer = (status: number, body: unknown) =>
  vi.fn().mockResolvedValue({
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
  });

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("sharedTrip", () => {
  it("turns the public answer into the trip page's shapes", () => {
    const trip = sharedTrip({
      trip: {
        title: "Mexico",
        description: "Nine days",
        destination_country: "MX",
        start_date: "2027-03-20",
        end_date: "2027-03-28",
      },
      itinerary: [
        {
          day_number: 2,
          items: [
            { title: "Museum", type: "attraction", description: "Go early" },
            {
              title: "Dinner",
              local_start_time: "19:30",
              local_end_time: "21:00",
            },
          ],
        },
        { day_number: 0, items: [{ title: "Somewhere" }] },
      ],
    });
    expect(trip).toMatchObject({
      title: "Mexico",
      description: "Nine days",
      country: "MX",
      startDate: "2027-03-20",
      endDate: "2027-03-28",
    });
    expect(trip.itinerary.days.map((day) => day.dayNumber)).toEqual([2, 0]);
    expect(
      trip.itinerary.days[0].items.map((item) => [
        item.id,
        item.orderInDay,
        item.title,
        item.type,
        item.description,
      ]),
    ).toEqual([
      ["2-0", 0, "Museum", "attraction", "Go early"],
      ["2-1", 1, "Dinner", "", ""],
    ]);
    expect(trip.itinerary.days[1].items[0].id).toBe("0-0");
    expect(
      trip.itinerary.days[0].items.map((item) => [
        item.localStartTime,
        item.localEndTime,
      ]),
    ).toEqual([
      [undefined, undefined],
      ["19:30", "21:00"],
    ]);
  });

  it("reads an answer with nothing but a title", () => {
    const trip = sharedTrip({ trip: { title: "Someday" } });
    expect(trip).toMatchObject({
      title: "Someday",
      description: "",
      country: "",
      startDate: "",
      endDate: "",
    });
    expect(trip.itinerary.days).toEqual([]);
  });

  it("reads a day with no number or no items", () => {
    const trip = sharedTrip({
      trip: { title: "x" },
      itinerary: [{ items: [{ title: "Loose" }] }, { day_number: 3 }],
    });
    expect(
      trip.itinerary.days.map((d) => [d.dayNumber, d.items.length]),
    ).toEqual([
      [0, 1],
      [3, 0],
    ]);
  });

  it("reads fields of the wrong kind as empty, so nothing but text reaches the page", () => {
    const trip = sharedTrip({
      trip: { title: 7, start_date: { y: 2027 }, description: null },
      itinerary: [
        { day_number: "2", items: [null, { title: ["x"], type: 3 }] },
        { day_number: 1.5, items: "none" },
      ],
    } as never);
    expect(trip).toMatchObject({ title: "", startDate: "", description: "" });
    expect(trip.itinerary.days.map((d) => d.dayNumber)).toEqual([0, 0]);
    expect(trip.itinerary.days[0].items.map((i) => [i.title, i.type])).toEqual([
      ["", ""],
      ["", ""],
    ]);
    expect(trip.itinerary.days[1].items).toEqual([]);
    expect(
      sharedTrip({ trip: {}, itinerary: "none" } as never).itinerary.days,
    ).toEqual([]);
  });

  it("refuses an answer that holds no trip", () => {
    expect(() => sharedTrip({})).toThrow();
    expect(() => sharedTrip(null as never)).toThrow();
    for (const trip of [true, "x", []])
      expect(() => sharedTrip({ trip } as never)).toThrow();
  });
});

describe("fetchSharedTrip", () => {
  it("asks the server's public address for the token, escaped", async () => {
    const fetch = answer(200, { trip: { title: "Mexico" } });
    vi.stubGlobal("fetch", fetch);
    const trip = await fetchSharedTrip("https://api.example", "a b/c");
    expect(fetch).toHaveBeenCalledWith("https://api.example/shared/a%20b%2Fc");
    expect(trip.title).toBe("Mexico");
  });

  it.each([404, 500])("fails with the status on a %i", async (status) => {
    vi.stubGlobal("fetch", answer(status, {}));
    const failure = await fetchSharedTrip("https://api.example", "t").catch(
      (e: unknown) => e,
    );
    expect(failure).toBeInstanceOf(HttpError);
    expect((failure as HttpError).status).toBe(status);
  });

  it("fails when a 200 is not a trip", async () => {
    vi.stubGlobal("fetch", answer(200, { error: "nope" }));
    await expect(fetchSharedTrip("https://api.example", "t")).rejects.toThrow();
  });
});

describe("countryName", () => {
  it("names a two-letter code in the reader's language", () => {
    expect(countryName("MX", "en")).toBe("Mexico");
    expect(countryName("MX", "fr")).toBe("Mexique");
  });

  it("leaves anything else as it came", () => {
    expect(countryName("Mexico", "en")).toBe("Mexico");
    expect(countryName("", "en")).toBe("");
    expect(countryName("M1", "en")).toBe("M1");
    // Lower case is something typed ("la"), not the code the assistant stores.
    expect(countryName("la", "en")).toBe("la");
    // The code for no known region would read "Unknown Region".
    expect(countryName("ZZ", "en")).toBe("ZZ");
    // A region can also be named by number, and a stored number is no country code.
    expect(countryName("419", "en")).toBe("419");
  });

  it("asks for a name only for a code in capitals, whatever the engine does with others", () => {
    const real = Intl.DisplayNames;
    (Intl as { DisplayNames?: unknown }).DisplayNames = class {
      of(code: string) {
        return `named ${code}`;
      }
    };
    try {
      expect(countryName("MX", "en")).toBe("named MX");
      expect(countryName("la", "en")).toBe("la");
      expect(countryName("Mx", "en")).toBe("Mx");
    } finally {
      (Intl as { DisplayNames?: unknown }).DisplayNames = real;
    }
  });

  it("falls back to the code where regions cannot be named", () => {
    const real = Intl.DisplayNames;
    // Hermes builds without it.
    (Intl as { DisplayNames?: unknown }).DisplayNames = undefined;
    try {
      expect(countryName("MX", "en")).toBe("MX");
    } finally {
      (Intl as { DisplayNames?: unknown }).DisplayNames = real;
    }
  });
});
