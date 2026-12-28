import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, it, expect } from "vitest";
import { BookingType } from "@gen/toqui/v1/booking_pb";
import { TripStatus } from "@gen/toqui/v1/trip_pb";
import { itemClock } from "@/lib/itineraryTime";
import { tripDays } from "@/lib/tripDays";
import { readSavedTrip } from "../savedTrip";

// What the server writes, checked against its code by TestBundleResponseMatchesAppFixture.
const fromServer = JSON.parse(
  readFileSync(
    path.resolve(__dirname, "../../../backend/internal/handlers/testdata/bundle.json"),
    "utf8",
  ),
) as Record<string, unknown>;
const stored = (savedBy?: string) => ({ ...fromServer, savedBy });

describe("readSavedTrip", () => {
  it("reads the trip as the server wrote it", () => {
    const { trip } = readSavedTrip(stored("me"), "me")!;
    expect(trip).toMatchObject({
      id: "00000000-0000-4000-8000-000000000001",
      title: "Greece Adventure",
      description: "Island hopping in the Aegean",
      status: TripStatus.ACTIVE,
      startDate: "2026-06-01",
      endDate: "2026-06-14",
      destinationCountry: "GR",
      destinationCountries: ["GR", "TR"],
      themes: ["romance", "food"],
      budgetCents: 250000n,
      currency: "EUR",
    });
  });

  it("reads the plan into the days the trip page lists", () => {
    const { trip, itinerary } = readSavedTrip(stored("me"), "me")!;
    expect(itinerary.tripId).toBe(trip.id);
    const { days } = tripDays(trip, itinerary);
    expect(days).toHaveLength(14);
    expect(days[0]).toMatchObject({ date: "2026-06-01", summary: "Arrive in Athens" });
    const [acropolis] = days[0].items;
    expect(acropolis).toMatchObject({
      id: "00000000-0000-4000-8000-000000000011",
      orderInDay: 2,
      type: "activity",
      title: "Visit Acropolis",
      description: "Ancient ruins tour",
      location: { latitude: 37.9715, longitude: 23.7267 },
      timezone: "Europe/Athens",
      estimatedCostCents: 2000n,
      costCurrency: "EUR",
    });
    expect(itemClock(acropolis)?.time).toBe("09:00");
    expect(Number(acropolis.endTime?.seconds)).toBe(Date.UTC(2026, 5, 1, 9) / 1000);
    expect(days[2].items.map((item) => item.title)).toEqual(["Flight to Santorini", "Sunset drinks in Oia"]);
    expect(days[2].items[1]).toMatchObject({ localStartTime: "20:00", localEndTime: "00:30" });
    expect(days[2].items[0].localStartTime).toBeUndefined();
    expect(days[2].items[0].bookingId).toBe("00000000-0000-4000-8000-000000000021");
    const [ferry] = days[2].items;
    expect(ferry.startTime).toBeUndefined();
    expect(ferry.location).toBeUndefined();
    expect(ferry.timezone).toBe("");
  });

  it("reads the bookings and the conversation", () => {
    const { bookings, messages } = readSavedTrip(stored("me"), "me")!;
    expect(bookings).toMatchObject([
      { title: "Athens to Santorini", type: BookingType.FLIGHT, provider: "Aegean Airlines", confirmationCode: "ABC123", localStart: "2026-06-03T17:30", localEnd: "2026-06-03T18:20" },
      { title: "Oia cave house", type: BookingType.VACATION_RENTAL, confirmationCode: "" },
    ]);
    expect(messages).toEqual([
      { id: "00000000-0000-4000-8000-000000000031", role: "user", content: "What should we do in Santorini?" },
      { id: "00000000-0000-4000-8000-000000000032", role: "assistant", content: "Walk the caldera path from Fira to Oia." },
    ]);
  });

  it.each([
    ["someone else saved it", stored("them"), "me"],
    ["nobody is recorded as saving it", stored(), "me"],
    ["nobody is signed in", stored("me"), null],
    ["neither side names a person", stored(), undefined],
    ["an empty id is on both sides", stored(""), ""],
  ])("reads no copy when %s", (_, copy, userId) => {
    expect(readSavedTrip(copy, userId)).toBeNull();
  });

  it.each([
    ["nothing", null],
    ["text", "bundle"],
    ["a list", [{ savedBy: "me" }]],
    ["a copy with no trip", { savedBy: "me", bookings: [] }],
    ["a trip with no id", { savedBy: "me", trip: { title: "Greece" } }],
  ])("reads no copy from %s", (_, copy) => {
    expect(readSavedTrip(copy, "me")).toBeNull();
  });

  it("reads a trip with nothing else in it, and passes over what it cannot use", () => {
    const saved = readSavedTrip(
      {
        savedBy: "me",
        trip: { id: "t1", status: "archived", destination_country: "PT", budget_cents: 1.5 },
        itinerary: [{ day_number: "2", items: [null, { title: "No id" }, { id: "i1", start_time: "soon" }] }, 7],
        chat_messages: [
          { id: "m1", role: "system", content: "hidden" },
          { id: "m2", role: "user" },
          { id: "m3", role: "user", content: "Kept" },
        ],
      },
      "me",
    )!;
    expect(saved.trip).toMatchObject({
      title: "",
      status: TripStatus.UNSPECIFIED,
      destinationCountries: ["PT"],
    });
    expect(saved.trip.budgetCents).toBeUndefined();
    expect(saved.itinerary.days).toHaveLength(1);
    expect(saved.itinerary.days[0].dayNumber).toBe(0);
    expect(saved.itinerary.days[0].items.map((item) => item.id)).toEqual(["i1"]);
    expect(saved.itinerary.days[0].items[0].startTime).toBeUndefined();
    expect(saved.bookings).toEqual([]);
    expect(saved.messages).toEqual([{ id: "m3", role: "user", content: "Kept" }]);
  });
});
