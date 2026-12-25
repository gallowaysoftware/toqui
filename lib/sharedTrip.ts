import { create } from "@bufbuild/protobuf";
import {
  ItineraryDaySchema,
  ItineraryItemSchema,
  ItinerarySchema,
  type Itinerary,
} from "@gen/toqui/v1/trip_pb";
import { HttpError } from "@/lib/hooks/useCollaborators";

/** What `GET /shared/{token}` answers with. The server sends only what is read here. */
type SharedTripBody = {
  trip?: {
    title?: string;
    description?: string;
    destination_country?: string;
    start_date?: string;
    end_date?: string;
  };
  itinerary?: {
    day_number?: number;
    items?: {
      title?: string;
      type?: string;
      description?: string;
      local_start_time?: string;
      local_end_time?: string;
    }[];
  }[];
};

/** A shared trip in the shapes the signed-in trip page is built from. */
export type SharedTrip = {
  title: string;
  description: string;
  /** As stored: a two-letter code for trips the assistant placed, else whatever was typed. */
  country: string;
  startDate: string;
  endDate: string;
  itinerary: Itinerary;
};

export function sharedTrip(body: SharedTripBody): SharedTrip {
  if (typeof body?.trip !== "object" || !body.trip || Array.isArray(body.trip))
    throw new Error("shared trip: no trip in the answer");
  // A proxy's or an older server's answer is still JSON; only text is ever shown.
  const text = (value: unknown) => (typeof value === "string" ? value : "");
  const days = (Array.isArray(body.itinerary) ? body.itinerary : []).map(
    (day) => {
      const dayNumber = Number.isInteger(day?.day_number) ? day.day_number! : 0;
      return create(ItineraryDaySchema, {
        dayNumber,
        // The public answer names no item, and the server has already put each day's in order.
        items: (Array.isArray(day?.items) ? day.items : []).map((item, index) =>
          create(ItineraryItemSchema, {
            id: `${dayNumber}-${index}`,
            orderInDay: index,
            title: text(item?.title),
            type: text(item?.type),
            description: text(item?.description),
            localStartTime: text(item?.local_start_time) || undefined,
            localEndTime: text(item?.local_end_time) || undefined,
          }),
        ),
      });
    },
  );
  return {
    title: text(body.trip.title),
    description: text(body.trip.description),
    country: text(body.trip.destination_country),
    startDate: text(body.trip.start_date),
    endDate: text(body.trip.end_date),
    itinerary: create(ItinerarySchema, { days }),
  };
}

export async function fetchSharedTrip(
  apiUrl: string,
  token: string,
): Promise<SharedTrip> {
  const res = await fetch(`${apiUrl}/shared/${encodeURIComponent(token)}`);
  if (!res.ok) throw new HttpError(`shared trip: ${res.status}`, res.status);
  return sharedTrip(await res.json());
}

/**
 * "Mexico" for "MX" where the device can name regions; anything else as it
 * came. Only the capitals the assistant stores count as a code ("la" may be a
 * typed place), and ZZ is the code for no known region.
 */
export function countryName(country: string, locale: string): string {
  if (!/^[A-Z]{2}$/.test(country) || country === "ZZ") return country;
  try {
    return (
      new Intl.DisplayNames([locale], { type: "region" }).of(country) ?? country
    );
  } catch {
    return country;
  }
}
