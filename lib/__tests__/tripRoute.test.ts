import { describe, it, expect } from "vitest";
import { create } from "@bufbuild/protobuf";
import {
  BookingSchema,
  BookingType,
  FlightDetailsSchema,
  FlightLegSchema,
} from "@gen/toqui/v1/booking_pb";
import { airportCode, routeStops, routeTimeline } from "@/lib/tripRoute";

type LegInput = [from: string, to: string, departs: string, arrives: string];

function flight(
  id: string,
  legs: LegInput[],
  extra: { from?: string; to?: string; startsAt?: string } = {},
) {
  return create(BookingSchema, {
    id,
    type: BookingType.FLIGHT,
    departureLocation: extra.from ?? "",
    arrivalLocation: extra.to ?? "",
    startTime: extra.startsAt
      ? {
          seconds: BigInt(Math.floor(Date.parse(extra.startsAt) / 1000)),
          nanos: 0,
        }
      : undefined,
    bookingDetails: {
      case: "flightDetails",
      value: create(FlightDetailsSchema, {
        legs: legs.map(
          ([departureAirport, arrivalAirport, departureTime, arrivalTime]) =>
            create(FlightLegSchema, {
              departureAirport,
              arrivalAirport,
              departureTime,
              arrivalTime,
            }),
        ),
      }),
    },
  });
}

describe("airportCode", () => {
  it("finds the code wherever the booking put it", () => {
    expect(airportCode("YYG")).toBe("YYG");
    expect(airportCode("Charlottetown YYG")).toBe("YYG");
    expect(airportCode("MEX Ciudad de Mexico")).toBe("MEX");
    expect(airportCode("New York (JFK), USA")).toBe("JFK");
  });

  it("is not taken in by capitalised words beside the name", () => {
    expect(airportCode("NEW YORK JFK")).toBe("JFK");
    expect(airportCode("THE HAGUE")).toBeNull();
  });

  it("is nothing for a plain place name", () => {
    expect(airportCode("Mexico City")).toBeNull();
    expect(airportCode("")).toBeNull();
  });
});

describe("routeStops", () => {
  const roundTripLegs: LegInput[] = [
    ["YYG", "YYZ", "2027-03-20T05:00:00", "2027-03-20T06:48:00"],
    ["YYZ", "MEX", "2027-03-20T09:10:00", "2027-03-20T13:25:00"],
    ["CUN Cancun", "YYZ", "2027-03-28T14:10:00", "2027-03-28T18:55:00"],
    ["YYZ", "YYG", "2027-03-28T21:15:00", "2027-03-29T00:20:00"],
  ];
  const roundTrip = flight("ac", roundTripLegs);
  const hop = flight("am", [
    [
      "MEX Ciudad de Mexico",
      "CUN Cancun",
      "2027-03-23T07:50:00",
      "2027-03-23T11:26:00",
    ],
  ]);

  it("leaves out changes of planes and keeps every place stayed at", () => {
    expect(routeStops([hop, roundTrip])).toEqual(["YYG", "MEX", "CUN", "YYG"]);
  });

  it("reads the clock from times that carry an offset, a Z or a space", () => {
    const withOffsets = flight("ac", [
      ["YYG", "YYZ", "2027-03-20T05:00:00-03:00", " 2027-03-20T06:48:00-04:00"],
      ["YYZ", "MEX", "2027-03-20 09:10", "2027-03-20T13:25:00Z"],
    ]);
    expect(routeStops([withOffsets])).toEqual(["YYG", "MEX"]);
  });

  it("keeps a stop of a day or more on one ticket", () => {
    const stopover = flight("x", [
      ["YHZ", "KEF", "2027-06-01T21:00:00", "2027-06-02T06:00:00"],
      ["KEF", "CDG", "2027-06-04T07:30:00", "2027-06-04T12:45:00"],
    ]);
    expect(routeStops([stopover])).toEqual(["YHZ", "KEF", "CDG"]);
  });

  it("keeps the destination of a same-day return on one ticket", () => {
    const dayTrip = flight("d", [
      ["YYZ", "YOW", "2027-04-02T07:00:00", "2027-04-02T08:00:00"],
      ["YOW", "YYZ", "2027-04-02T17:00:00", "2027-04-02T18:00:00"],
    ]);
    expect(routeStops([dayTrip])).toEqual(["YYZ", "YOW", "YYZ"]);
  });

  it("does not join flights on separate bookings into a connection", () => {
    const out = flight("a", [
      ["YYG", "YYZ", "2027-03-20T05:00:00", "2027-03-20T06:48:00"],
    ]);
    const back = flight("b", [
      ["YYZ", "YYG", "2027-03-20T21:15:00", "2027-03-21T00:20:00"],
    ]);
    expect(routeStops([out, back])).toEqual(["YYG", "YYZ", "YYG"]);
  });

  it("keeps a ticket's legs in the order given when their clocks run backwards across the date line", () => {
    const eastbound = flight("q", [
      ["SYD", "LAX", "2027-08-01T10:00:00", "2027-08-01T06:30:00"],
      ["LAX", "YYZ", "2027-08-01T09:00:00", "2027-08-01T16:40:00"],
    ]);
    expect(routeStops([eastbound])).toEqual(["SYD", "YYZ"]);
  });

  it("counts the same flights once when they are held on two bookings", () => {
    expect(
      routeStops([roundTrip, flight("agency", roundTripLegs), hop]),
    ).toEqual(["YYG", "MEX", "CUN", "YYG"]);
  });

  it("follows one line when travellers fly in from different cities", () => {
    const fromYvr = flight("yvr", [
      ["YVR", "MEX", "2027-03-20T08:00:00", "2027-03-20T15:00:00"],
      ["MEX", "YVR", "2027-03-28T16:00:00", "2027-03-28T20:00:00"],
    ]);
    const fromYyg = flight("yyg", [
      ["YYG", "MEX", "2027-03-20T05:00:00", "2027-03-20T13:25:00"],
      ["MEX", "YYG", "2027-03-28T14:10:00", "2027-03-29T00:20:00"],
    ]);
    expect(routeStops([fromYvr, fromYyg])).toEqual(["YYG", "MEX", "YYG"]);
  });

  it("is not thrown by one traveller staying on after the other has gone home", () => {
    const leavesLater = flight("yvr", [
      ["YVR", "MEX", "2027-03-20T08:00:00", "2027-03-20T15:00:00"],
      ["MEX", "YVR", "2027-03-30T16:00:00", "2027-03-30T20:00:00"],
    ]);
    const home = flight("yyg", [
      ["YYG", "MEX", "2027-03-20T05:00:00", "2027-03-20T13:25:00"],
      ["MEX", "YYG", "2027-03-28T14:10:00", "2027-03-29T00:20:00"],
    ]);
    expect(routeStops([leavesLater, home])).toEqual(["YYG", "MEX", "YYG"]);
  });

  it("follows one of two flights that leave the same place within a day of each other", () => {
    const together = flight("t", [
      ["YHZ", "LIS", "2027-05-01T20:00:00", "2027-05-02T07:00:00"],
    ]);
    const first = flight("a", [
      ["LIS", "OPO", "2027-05-05T09:00:00", "2027-05-05T10:00:00"],
    ]);
    const second = flight("b", [
      ["LIS", "FAO", "2027-05-05T15:00:00", "2027-05-05T16:00:00"],
    ]);
    expect(routeStops([together, second, first])).toEqual([
      "YHZ",
      "LIS",
      "OPO",
    ]);
  });

  it("keeps a flight on to somewhere new after the route has come home", () => {
    const roundTrip = flight("r", [
      ["YYG", "MEX", "2027-03-20T05:00:00", "2027-03-20T13:25:00"],
      ["MEX", "YYG", "2027-03-28T14:10:00", "2027-03-29T00:20:00"],
    ]);
    const staysOn = flight("s", [
      ["YVR", "MEX", "2027-03-20T08:00:00", "2027-03-20T15:00:00"],
      ["MEX", "CUN", "2027-03-30T09:00:00", "2027-03-30T12:00:00"],
      ["CUN", "YVR", "2027-04-03T10:00:00", "2027-04-03T15:00:00"],
    ]);
    expect(routeStops([roundTrip, staysOn])).toEqual([
      "YYG",
      "MEX",
      "YYG",
      "MEX",
      "CUN",
      "YVR",
    ]);
  });

  it("places an untimed first journey by the timed one after it on the same ticket", () => {
    const later = flight("w", [
      ["CCC", "AAA", "2027-03-20T10:00:00", "2027-03-20T12:00:00"],
    ]);
    const earlier = flight("x", [
      ["AAA", "BBB", "", ""],
      ["BBB", "CCC", "2027-03-10T10:00:00", "2027-03-10T12:00:00"],
    ]);
    expect(routeStops([later, earlier])).toEqual(["AAA", "BBB", "CCC", "AAA"]);
  });

  it("stays one line when the traveller who leaves first comes home last", () => {
    const redEye = flight("yvr", [
      ["YVR", "MEX", "2027-03-20T03:00:00", "2027-03-20T10:00:00"],
      ["MEX", "YVR", "2027-03-30T16:00:00", "2027-03-30T20:00:00"],
    ]);
    const home = flight("yyg", [
      ["YYG", "MEX", "2027-03-20T05:00:00", "2027-03-20T13:25:00"],
      ["MEX", "YYG", "2027-03-28T14:10:00", "2027-03-29T00:20:00"],
    ]);
    expect(routeStops([redEye, home])).toEqual(["YVR", "MEX", "YYG"]);
  });

  it("keeps a lone traveller's flight home after a side trip from a city reached by train", () => {
    const longHaul = flight("l", [
      ["YHZ", "LHR", "2027-06-01T21:00:00", "2027-06-02T07:00:00"],
      ["LHR", "YHZ", "2027-06-14T11:00:00", "2027-06-14T14:00:00"],
    ]);
    const sideTrip = flight("s", [
      ["CDG", "FCO", "2027-06-05T09:00:00", "2027-06-05T11:00:00"],
      ["FCO", "CDG", "2027-06-09T13:00:00", "2027-06-09T15:00:00"],
    ]);
    expect(routeStops([longHaul, sideTrip])).toEqual([
      "YHZ",
      "LHR",
      "CDG",
      "FCO",
      "CDG",
      "LHR",
      "YHZ",
    ]);
  });

  it("ends with one flight home when travellers part and leave from different cities", () => {
    const first = flight("t1", [
      ["YHZ", "LIS", "2027-05-01T20:00:00", "2027-05-02T07:00:00"],
      ["LIS", "OPO", "2027-05-05T15:00:00", "2027-05-05T16:00:00"],
      ["OPO", "LIS", "2027-05-08T10:00:00", "2027-05-08T11:00:00"],
      ["LIS", "YHZ", "2027-05-11T12:00:00", "2027-05-11T15:00:00"],
    ]);
    const second = flight("t2", [
      ["YHZ", "LIS", "2027-05-01T20:00:00", "2027-05-02T07:00:00"],
      ["LIS", "FAO", "2027-05-05T09:00:00", "2027-05-05T10:00:00"],
      ["FAO", "YHZ", "2027-05-10T12:00:00", "2027-05-10T18:00:00"],
    ]);
    expect(routeStops([first, second])).toEqual([
      "YHZ",
      "LIS",
      "FAO",
      "OPO",
      "LIS",
      "YHZ",
    ]);
  });

  it("does not count where a going-home flight left from as a home", () => {
    const hops: [string, string, string][] = [
      ["AAA", "BBB", "2027-06-01T06:00:00"],
      ["CCC", "AAA", "2027-06-01T12:00:00"],
      ["BBB", "CCC", "2027-06-01T18:00:00"],
      ["AAA", "BBB", "2027-06-02T00:00:00"],
      ["CCC", "AAA", "2027-06-04T00:00:00"],
    ];
    const bookings = hops.map(([from, to, at], i) =>
      flight(`h${i}`, [[from, to, at, ""]]),
    );
    expect(routeStops(bookings)).toEqual([
      "AAA",
      "BBB",
      "CCC",
      "AAA",
      "BBB",
      "CCC",
      "AAA",
    ]);
  });

  it("keeps a flight in from another traveller's home after the route has come home", () => {
    const roundTrip = flight("r", [
      ["AAA", "BBB", "2027-06-01T09:00:00", "2027-06-01T11:00:00"],
      ["BBB", "AAA", "2027-06-05T09:00:00", "2027-06-05T11:00:00"],
    ]);
    const joiner = flight("j", [
      ["CCC", "BBB", "2027-06-01T12:00:00", "2027-06-01T14:00:00"],
    ]);
    const again = flight("c", [
      ["CCC", "BBB", "2027-06-08T09:00:00", "2027-06-08T11:00:00"],
    ]);
    expect(routeStops([roundTrip, joiner, again])).toEqual([
      "AAA",
      "BBB",
      "AAA",
      "CCC",
      "BBB",
    ]);
  });

  it("reads a flight in from a place reached overland as a second traveller, at the cost of the flight home", () => {
    const longHaul = flight("l", [
      ["YHZ", "LHR", "2027-06-01T21:00:00", "2027-06-02T07:00:00"],
      ["LHR", "YHZ", "2027-06-14T11:00:00", "2027-06-14T14:00:00"],
    ]);
    const fromParis = flight("p", [
      ["CDG", "LHR", "2027-06-05T09:00:00", "2027-06-05T09:30:00"],
      ["LHR", "CDG", "2027-06-09T13:00:00", "2027-06-09T15:00:00"],
    ]);
    expect(routeStops([longHaul, fromParis])).toEqual(["YHZ", "LHR", "CDG"]);
  });

  it("keeps a flight home from an earlier stop while the route is still away", () => {
    const outward = flight("o", [
      ["AAA", "BBB", "2027-06-01T09:00:00", "2027-06-01T11:00:00"],
      ["BBB", "CCC", "2027-06-03T09:00:00", "2027-06-03T11:00:00"],
    ]);
    const back = flight("b", [
      ["BBB", "AAA", "2027-06-09T09:00:00", "2027-06-09T11:00:00"],
    ]);
    expect(routeStops([outward, back])).toEqual([
      "AAA",
      "BBB",
      "CCC",
      "BBB",
      "AAA",
    ]);
  });

  it("lets a booking's start time stand in for its first journey only", () => {
    const shuttle = flight(
      "s",
      [
        ["AAA", "BBB", "", ""],
        ["BBB", "AAA", "", ""],
        ["AAA", "BBB", "", ""],
        ["BBB", "AAA", "", ""],
      ],
      { startsAt: "2027-06-01T09:00:00Z" },
    );
    expect(routeStops([shuttle])).toEqual(["AAA", "BBB", "AAA", "BBB", "AAA"]);
  });

  it("goes back through a city already visited", () => {
    const loop = flight("l", [
      ["YHZ", "LHR", "2027-06-01T21:00:00", "2027-06-02T07:00:00"],
      ["LHR", "FCO", "2027-06-05T09:00:00", "2027-06-05T12:30:00"],
      ["FCO", "LHR", "2027-06-10T13:00:00", "2027-06-10T15:00:00"],
      ["LHR", "YHZ", "2027-06-13T11:00:00", "2027-06-13T14:00:00"],
    ]);
    expect(routeStops([loop])).toEqual(["YHZ", "LHR", "FCO", "LHR", "YHZ"]);
  });

  it("treats a wait of exactly a day as a change of planes, as the server does", () => {
    const dateOnly = flight("d", [
      ["YYG", "YYZ", "2027-03-20", "2027-03-20"],
      ["YYZ", "MEX", "2027-03-21", "2027-03-21"],
    ]);
    expect(routeStops([dateOnly])).toEqual(["YYG", "MEX"]);
  });

  it("keeps an untimed journey after the one listed before it, and does not merge two of them", () => {
    const out = flight("o", [
      ["YYG", "MEX", "2027-03-20T05:00:00", "2027-03-20T13:25:00"],
    ]);
    const back = flight("b", [["MEX", "YYG", "", ""]]);
    expect(routeStops([out, back])).toEqual(["YYG", "MEX", "YYG"]);

    const fourUntimed = ["a", "b", "c", "d"].map((id, i) =>
      flight(id, [
        i % 2 === 0 ? ["YYG", "YYZ", "", ""] : ["YYZ", "YYG", "", ""],
      ]),
    );
    expect(routeStops(fourUntimed)).toEqual([
      "YYG",
      "YYZ",
      "YYG",
      "YYZ",
      "YYG",
    ]);
  });

  it("keeps one ticket's journeys in order when a later one has the earlier clock time", () => {
    const eastbound = flight("q", [
      ["SYD", "LAX", "2027-08-01T10:00:00", ""],
      ["LAX", "YYZ", "2027-08-01T09:00:00", ""],
    ]);
    expect(routeStops([eastbound])).toEqual(["SYD", "LAX", "YYZ"]);
  });

  it("treats legs with no times as stops, not connections", () => {
    const untimed = flight("u", [
      ["YYG", "MEX", "", ""],
      ["MEX", "YYG", "", ""],
    ]);
    expect(routeStops([untimed])).toEqual(["YYG", "MEX", "YYG"]);
  });

  it("shows where an overland gap leaves the chain", () => {
    const first = flight("a", [
      ["YHZ", "LIS", "2027-05-01T20:00:00", "2027-05-02T07:00:00"],
    ]);
    const second = flight("b", [
      ["OPO", "YHZ", "2027-05-09T11:00:00", "2027-05-09T14:00:00"],
    ]);
    expect(routeStops([first, second])).toEqual(["YHZ", "LIS", "OPO", "YHZ"]);
  });

  it("falls back to the booking's own endpoints and start when it has no legs", () => {
    const later = flight("b", [], {
      from: "LHR London",
      to: "Halifax YHZ",
      startsAt: "2027-07-09T10:00:00Z",
    });
    const bare = flight("a", [], {
      from: "Halifax YHZ",
      to: "LHR London",
      startsAt: "2027-07-01T22:00:00Z",
    });
    expect(routeStops([later, bare])).toEqual(["YHZ", "LHR", "YHZ"]);
  });

  it("ignores bookings that are not flights and legs with no airport code", () => {
    const hotel = create(BookingSchema, {
      id: "h",
      type: BookingType.HOTEL,
      departureLocation: "YYZ",
    });
    const vague = flight("v", [
      ["Toronto", "Mexico City", "2027-03-20T05:00:00", "2027-03-20T09:00:00"],
    ]);
    expect(routeStops([hotel, vague])).toEqual([]);
  });
});

describe("routeTimeline", () => {
  const at = (iso: string) => Date.parse(`${iso}Z`);
  const mexico = [
    create(BookingSchema, {
      id: "ac",
      type: BookingType.FLIGHT,
      provider: "Air Canada",
      bookingDetails: {
        case: "flightDetails",
        value: create(FlightDetailsSchema, {
          legs: [
            [
              "AC 629",
              "YYG",
              "YYZ",
              "2027-03-20T05:00:00",
              "2027-03-20T06:48:00",
            ],
            [
              "AC 991",
              "YYZ",
              "MEX",
              "2027-03-20T09:30:00",
              "2027-03-20T13:25:00",
            ],
            [
              "AC 1373",
              "CUN",
              "YYZ",
              "2027-03-28T14:10:00",
              "2027-03-28T18:55:00",
            ],
            [
              "AC 632",
              "YYZ",
              "YYG",
              "2027-03-28T21:15:00",
              "2027-03-29T00:20:00",
            ],
          ].map(
            ([
              flightNumber,
              departureAirport,
              arrivalAirport,
              departureTime,
              arrivalTime,
            ]) =>
              create(FlightLegSchema, {
                flightNumber,
                departureAirport,
                arrivalAirport,
                departureTime,
                arrivalTime,
              }),
          ),
        }),
      },
    }),
    create(BookingSchema, {
      id: "am",
      type: BookingType.FLIGHT,
      provider: "Aeromexico",
      bookingDetails: {
        case: "flightDetails",
        value: create(FlightDetailsSchema, {
          legs: [
            create(FlightLegSchema, {
              airline: "Aeromexico",
              departureAirport: "MEX",
              arrivalAirport: "CUN",
              departureTime: "2027-03-23T07:50:00",
              arrivalTime: "2027-03-23T11:15:00",
            }),
          ],
        }),
      },
    }),
  ];

  it("gives each stop its times, its nights and the flight onward", () => {
    expect(routeTimeline(mexico)).toEqual([
      {
        code: "YYG",
        arrives: null,
        departs: at("2027-03-20T05:00:00"),
        nights: null,
        onward: { flights: ["AC 629", "AC 991"], via: ["YYZ"] },
      },
      {
        code: "MEX",
        arrives: at("2027-03-20T13:25:00"),
        departs: at("2027-03-23T07:50:00"),
        nights: 3,
        onward: { flights: ["Aeromexico"], via: [] },
      },
      {
        code: "CUN",
        arrives: at("2027-03-23T11:15:00"),
        departs: at("2027-03-28T14:10:00"),
        nights: 5,
        onward: { flights: ["AC 1373", "AC 632"], via: ["YYZ"] },
      },
      {
        code: "YYG",
        arrives: at("2027-03-29T00:20:00"),
        departs: null,
        nights: null,
        onward: null,
      },
    ]);
  });

  it("has the same stops as routeStops", () => {
    expect(routeTimeline(mexico).map((stop) => stop.code)).toEqual(
      routeStops(mexico),
    );
  });

  it("counts no nights for a same-day turnaround and none it cannot know", () => {
    const dayTrip = flight("d", [
      ["YHZ", "YYT", "2027-06-01T07:00:00", "2027-06-01T09:00:00"],
      ["YYT", "YHZ", "2027-06-01T19:00:00", "2027-06-01T20:30:00"],
    ]);
    expect(routeTimeline([dayTrip]).map((stop) => stop.nights)).toEqual([
      null,
      0,
      null,
    ]);

    const untimed = flight("u", [
      ["YHZ", "LIS", "", ""],
      ["LIS", "YHZ", "", ""],
    ]);
    expect(routeTimeline([untimed])).toEqual([
      {
        code: "YHZ",
        arrives: null,
        departs: null,
        nights: null,
        onward: { flights: [], via: [] },
      },
      {
        code: "LIS",
        arrives: null,
        departs: null,
        nights: null,
        onward: { flights: [], via: [] },
      },
      { code: "YHZ", arrives: null, departs: null, nights: null, onward: null },
    ]);
  });

  it("leaves a stretch not flown without a flight", () => {
    const out = flight("o", [
      ["YHZ", "LHR", "2027-06-01T21:00:00", "2027-06-02T07:00:00"],
    ]);
    const back = flight("b", [
      ["CDG", "YHZ", "2027-06-10T12:00:00", "2027-06-10T14:00:00"],
    ]);
    const stops = routeTimeline([out, back]);
    expect(stops.map((stop) => stop.code)).toEqual([
      "YHZ",
      "LHR",
      "CDG",
      "YHZ",
    ]);
    expect(stops[1].onward).toBeNull();
    expect(stops[1].nights).toBeNull();
    expect(stops[2].onward).toEqual({ flights: [], via: [] });
  });

  it("shows a leg's own clock time, not the place it was sorted at", () => {
    const eastbound = flight("q", [
      ["SYD", "LAX", "2027-08-01T10:00:00", ""],
      ["LAX", "YYZ", "2027-08-01T09:00:00", ""],
    ]);
    expect(routeTimeline([eastbound]).map((stop) => stop.departs)).toEqual([
      at("2027-08-01T10:00:00"),
      at("2027-08-01T09:00:00"),
      null,
    ]);
  });

  it("says which departures have a date and no time", () => {
    const stops = routeTimeline([
      flight("d", [
        ["YOW", "CUN", "2027-03-13", ""],
        ["CUN", "YOW", "2027-03-20T00:00", "2027-03-20T05:00"],
      ]),
    ]);
    expect(stops.map((stop) => [stop.departs, stop.departsDateOnly])).toEqual([
      [at("2027-03-13T00:00:00"), true],
      [at("2027-03-20T00:00:00"), undefined],
      [null, undefined],
    ]);
  });
});

describe("a trip whose people fly separately", () => {
  const mine = flight("mine", [
    ["YYG", "MEX", "2027-03-13T08:00", "2027-03-13T15:00"],
    ["MEX", "YYG", "2027-03-21T08:00", "2027-03-21T18:00"],
  ]);
  const theirs = flight("theirs", [
    ["YVR", "MEX", "2027-03-12T08:00", "2027-03-12T15:00"],
    ["MEX", "YVR", "2027-03-20T08:00", "2027-03-20T14:00"],
  ]);
  theirs.addedByOther = true;

  it("follows the reader's own flights, and others' only when they have none", () => {
    expect(routeStops([theirs, mine])).toEqual(["YYG", "MEX", "YYG"]);
    expect(routeStops([theirs])).toEqual(["YVR", "MEX", "YVR"]);
  });
});
