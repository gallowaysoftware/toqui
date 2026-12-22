import type { TFunction } from "i18next";
import { formatTripDay } from "@/lib/tripDates";

/** "20 Mar to 28 Mar 2027", one date for a one-day trip, or that the trip has none yet. */
export function tripDatesLabel(
  trip: { startDate: string; endDate: string },
  t: TFunction,
  locale: string,
  parts: { weekday?: boolean } = {},
): string {
  if (!trip.startDate) return t("tripsHome.noDates");
  const start = trip.startDate.slice(0, 10);
  const end = trip.endDate.slice(0, 10);
  if (!end || end === start)
    return formatTripDay(start, locale, { ...parts, year: true });
  return t("tripsHome.dateRange", {
    start: formatTripDay(start, locale, parts),
    end: formatTripDay(end, locale, { ...parts, year: true }),
  });
}
