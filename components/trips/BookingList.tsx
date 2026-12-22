import type { ReactNode } from "react";
import { StyleSheet, View } from "react-native";
import { useTranslation } from "react-i18next";
import type { Booking } from "@gen/toqui/v1/booking_pb";
import { bookingKind } from "@/components/bookings/bookingKind";
import { Text } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";
import { formatTripDay } from "@/lib/tripDates";

export type ListedBooking = Pick<
  Booking,
  | "id"
  | "type"
  | "title"
  | "provider"
  | "confirmationCode"
  | "startTime"
  | "timezone"
>;

const startSeconds = (booking: ListedBooking) =>
  booking.startTime
    ? Number(booking.startTime.seconds)
    : Number.POSITIVE_INFINITY;

/** The calendar day a booking starts on, where it happens; the viewer's own day when its zone is unusable. */
export function bookingDay(
  booking: Pick<Booking, "startTime" | "timezone">,
  locale: string | undefined,
): string | null {
  if (!booking.startTime) return null;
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
 * first few; `action` puts a control at the end of each row.
 */
export function BookingList({
  bookings,
  limit,
  action,
}: {
  bookings: ListedBooking[];
  limit?: number;
  action?: (booking: ListedBooking) => ReactNode;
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
            <Icon color={colors.teal} size={18} />
            <View style={styles.text}>
              <Text
                style={[styles.title, { color: colors.textPrimary }]}
                numberOfLines={2}
              >
                {booking.title || booking.provider || t("bookings.untitled")}
              </Text>
              <Text style={[styles.detail, { color: colors.textSecondary }]}>
                {[t(labelKey), day].filter(Boolean).join(" · ")}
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
  text: { flex: 1, minWidth: 0, gap: 2 },
  title: { fontFamily: fonts.bodySemibold, fontSize: 15, lineHeight: 20 },
  detail: { fontSize: 13, lineHeight: 18 },
  code: { fontFamily: fonts.mono, fontSize: 12 },
  codeAside: { flexShrink: 0, maxWidth: "40%" },
});
