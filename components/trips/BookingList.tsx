import type { ReactNode } from "react";
import { Pressable, StyleSheet, View } from "react-native";
import { useTranslation } from "react-i18next";
import type { Booking } from "@gen/toqui/v1/booking_pb";
import type { ShownBooking } from "@/lib/bookingFacts";
import { splitLocal } from "@/lib/bookingFacts";
import { bookingKind } from "@/components/bookings/bookingKind";
import { Text } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";
import { formatTripDay } from "@/lib/tripDates";

export type ListedBooking = ShownBooking;

/** The date of a flight's first leg, which is all there is of when it leaves if its mail gave no time. */
function legDate(booking: Partial<Pick<Booking, "bookingDetails">>) {
  const details = booking.bookingDetails;
  if (details?.case !== "flightDetails") return null;
  const leaves = details.value.legs[0]?.departureTime ?? "";
  return /^\d{4}-\d{2}-\d{2}/.exec(leaves.trim())?.[0] ?? null;
}

function startSeconds(booking: ListedBooking): number {
  if (booking.startTime) return Number(booking.startTime.seconds);
  // A saved copy has the clock of the place alone: right to within a day's zones.
  const local = Date.parse(`${booking.localStart ?? ""}Z`);
  if (!Number.isNaN(local)) return local / 1000;
  // Noon UTC is within the date nearly everywhere, so the day before sorts before it.
  const noon = Date.parse(`${legDate(booking)}T12:00Z`);
  return Number.isNaN(noon) ? Number.POSITIVE_INFINITY : noon / 1000;
}

/** The calendar day a booking starts on, where it happens; the viewer's own day when its zone is unusable. */
export function bookingDay(
  booking: Pick<Booking, "startTime" | "timezone"> &
    Partial<Pick<Booking, "bookingDetails" | "localStart">>,
  locale: string | undefined,
): string | null {
  const { date: there } = splitLocal(booking.localStart);
  if (there) return formatTripDay(there, locale, { weekday: true }) || null;
  if (!booking.startTime) {
    const date = legDate(booking);
    return date && (formatTripDay(date, locale, { weekday: true }) || null);
  }
  const start = new Date(Number(booking.startTime.seconds) * 1000);
  const isoIn = (timeZone: string | undefined) => {
    const parts = new Intl.DateTimeFormat("en-US", {
      timeZone,
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
    }).formatToParts(start);
    const part = (type: string) => parts.find((p) => p.type === type)?.value;
    return `${part("year")}-${part("month")}-${part("day")}`;
  };
  let iso: string;
  try {
    iso = isoIn(booking.timezone || undefined);
  } catch {
    iso = isoIn(undefined);
  }
  return formatTripDay(iso, locale, { weekday: true }) || null;
}

/**
 * Bookings in the order they happen, undated ones last. `limit` shows only the
 * first few; `action` puts a control at the end of each row, and `onOpen` makes
 * the rest of it a link.
 */
export function BookingList({
  bookings,
  limit,
  action,
  onOpen,
}: {
  bookings: ListedBooking[];
  limit?: number;
  action?: (booking: ListedBooking) => ReactNode;
  onOpen?: (booking: ListedBooking) => void;
}) {
  const { t, i18n } = useTranslation();
  const { colors } = useTheme();
  const ordered = [...bookings]
    .sort((a, b) => startSeconds(a) - startSeconds(b))
    .slice(0, limit);
  return (
    <View role="list" style={styles.list}>
      {ordered.map((booking) => {
        const { labelKey, Icon } = bookingKind(booking.type);
        const day = bookingDay(booking, i18n.language);
        const code = booking.confirmationCode.trim();
        return (
          <View
            key={booking.id}
            role="listitem"
            style={[
              styles.row,
              { backgroundColor: colors.surface, borderColor: colors.border },
            ]}
            testID="booking-row"
          >
            <Pressable
              onPress={() => onOpen?.(booking)}
              disabled={!onOpen}
              accessibilityRole={onOpen ? "link" : undefined}
              style={({ pressed }) => [styles.open, pressed && styles.pressed]}
              testID={onOpen ? `booking-open-${booking.id}` : undefined}
            >
              <Icon color={colors.teal} size={18} />
              <View style={styles.text}>
                <Text
                  style={[styles.title, { color: colors.textPrimary }]}
                  numberOfLines={2}
                >
                  {booking.title || booking.provider || t("bookings.untitled")}
                </Text>
                <Text style={[styles.detail, { color: colors.textSecondary }]}>
                  {[
                    t(labelKey),
                    day,
                    splitLocal(booking.localStart).time,
                    booking.addedByOther && t("bookings.addedByOther"),
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </Text>
                {/* Beside a row's control the code would squeeze the title on a phone, so it goes under it. */}
                {code && action ? (
                  <Text
                    style={[styles.code, { color: colors.textSecondary }]}
                    selectable
                  >
                    {code}
                  </Text>
                ) : null}
              </View>
              {code && !action ? (
                <Text
                  style={[
                    styles.code,
                    styles.codeAside,
                    { color: colors.textSecondary },
                  ]}
                  selectable
                >
                  {code}
                </Text>
              ) : null}
            </Pressable>
            {action?.(booking)}
          </View>
        );
      })}
    </View>
  );
}

const styles = StyleSheet.create({
  list: { gap: space.sm },
  row: {
    flexDirection: "row",
    alignItems: "center",
    gap: space.md,
    padding: space.md,
    borderWidth: 1,
    borderRadius: radius.row,
  },
  open: {
    flex: 1,
    minWidth: 0,
    flexDirection: "row",
    alignItems: "center",
    gap: space.md,
  },
  pressed: { opacity: 0.7 },
  text: { flex: 1, minWidth: 0, gap: 2 },
  title: { fontFamily: fonts.bodySemibold, fontSize: 15, lineHeight: 20 },
  detail: { fontSize: 13, lineHeight: 18 },
  code: { fontFamily: fonts.mono, fontSize: 12 },
  codeAside: { flexShrink: 0, maxWidth: "40%" },
});
