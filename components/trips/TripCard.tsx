import { Pressable, StyleSheet, View } from "react-native";
import { useTranslation } from "react-i18next";
import { TripStatus } from "@gen/toqui/v1/trip_pb";
import type { Trip } from "@gen/toqui/v1/trip_pb";
import { tripDatesLabel } from "@/components/trips/tripDatesLabel";
import { Eyebrow } from "@/components/ui/Eyebrow";
import { Pill } from "@/components/ui/Pill";
import { Text } from "@/components/ui/Text";
import { fonts, radius } from "@/lib/design";
import { useBookings } from "@/lib/hooks/useBookings";
import { useTheme } from "@/lib/theme";
import { tripLengthDays } from "@/lib/tripDates";

const STATUS_KEY: Record<number, string> = {
  [TripStatus.PLANNING]: "trips.status.planning",
  [TripStatus.ACTIVE]: "trips.status.active",
  [TripStatus.COMPLETED]: "trips.status.completed",
};

type Props = { trip: Trip; isShared?: boolean; onPress: () => void };

export function TripCard({ trip, isShared, onPress }: Props) {
  const { t, i18n } = useTranslation();
  const { colors } = useTheme();
  const { bookings, hasData } = useBookings(trip.id);

  const days = tripLengthDays(trip);
  const dates = tripDatesLabel(trip, t, i18n.language);
  // Until the bookings have been read, say nothing, not "nothing booked".
  const booked = !hasData
    ? ""
    : bookings.length === 0
      ? t("tripsHome.nothingBooked")
      : t("tripsHome.bookings", { count: bookings.length });
  const summary = [
    days === null ? "" : t("tripsHome.days", { count: days }),
    booked,
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <Pressable
      onPress={onPress}
      accessibilityRole="button"
      accessibilityLabel={t("tripsHome.openTripNamed", { title: trip.title })}
      style={({ pressed }) => [
        styles.card,
        {
          backgroundColor: colors.surface,
          borderColor: pressed ? colors.borderStrong : colors.border,
        },
      ]}
    >
      <View style={styles.top}>
        <Eyebrow style={styles.dates}>{dates}</Eyebrow>
        {isShared && <Pill label={t("trips.sharedBadge")} tone="teal" />}
        <Pill
          label={t(STATUS_KEY[trip.status] ?? "trips.status.planning")}
          tone={trip.status === TripStatus.ACTIVE ? "teal" : "neutral"}
        />
      </View>
      <Text
        style={[styles.title, { color: colors.textPrimary }]}
        numberOfLines={2}
      >
        {trip.title}
      </Text>
      <Text style={[styles.summary, { color: colors.textSecondary }]}>
        {summary}
      </Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  card: {
    flexGrow: 1,
    flexBasis: 300,
    maxWidth: "100%",
    minHeight: 150,
    borderWidth: 1,
    borderRadius: radius.card,
    padding: 22,
    gap: 10,
  },
  top: { flexDirection: "row", alignItems: "center", gap: 8 },
  dates: { flex: 1 },
  title: {
    fontFamily: fonts.display,
    fontSize: 26,
    lineHeight: 30,
    letterSpacing: -0.5,
  },
  summary: { fontSize: 13, marginTop: "auto" },
});
