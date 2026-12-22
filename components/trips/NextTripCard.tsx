import { StyleSheet, View } from "react-native";
import { useTranslation } from "react-i18next";
import type { Trip } from "@gen/toqui/v1/trip_pb";
import { RouteArt } from "@/components/trips/RouteArt";
import { RouteStrip } from "@/components/trips/RouteStrip";
import { tripDatesLabel } from "@/components/trips/tripDatesLabel";
import { Button } from "@/components/ui/Button";
import { Eyebrow } from "@/components/ui/Eyebrow";
import { Text } from "@/components/ui/Text";
import { fonts, space } from "@/lib/design";
import { useBookings } from "@/lib/hooks/useBookings";
import { useCollaborators } from "@/lib/hooks/useCollaborators";
import { useIsWide } from "@/lib/hooks/useIsWide";
import { useItinerary } from "@/lib/hooks/useItinerary";
import { useTheme } from "@/lib/theme";
import { tripLengthDays, tripPhase } from "@/lib/tripDates";
import { routeStops } from "@/lib/tripRoute";
import { tripStats } from "@/lib/tripStats";

type Props = {
  trip: Trip;
  today: string;
  onOpen: () => void;
  onPlan: () => void;
};

function Stat({ value, label }: { value: string; label: string }) {
  const { colors } = useTheme();
  return (
    <View style={styles.stat}>
      <Text style={[styles.statValue, { color: colors.textPrimary }]}>
        {value}
      </Text>
      <Text style={[styles.statLabel, { color: colors.textSecondary }]}>
        {label}
      </Text>
    </View>
  );
}

/** The trip that is under way or next to start, with what is booked and what is still open. */
export function NextTripCard({ trip, today, onOpen, onPlan }: Props) {
  const { t, i18n } = useTranslation();
  const { colors } = useTheme();
  const isWide = useIsWide();
  const bookingsQuery = useBookings(trip.id);
  const itineraryQuery = useItinerary(trip.id);
  const membersQuery = useCollaborators(trip.id);

  // A figure that was never read (loading, failed, or the request has not run) is unknown: never a zero.
  const bookingsKnown = bookingsQuery.hasData;
  const daysKnown = itineraryQuery.itinerary !== undefined;
  const membersKnown = !membersQuery.isLoading && !membersQuery.isError;

  const phase = tripPhase(trip, today);
  const stats = tripStats({
    bookings: bookingsQuery.bookings,
    totalDays: tripLengthDays(trip),
    plannedDays: itineraryQuery.coveredDays,
    // The list holds the people invited who accepted; the owner is not in it.
    otherMembers: membersKnown
      ? membersQuery.collaborators.filter(
          (c) => c.role !== "owner" && c.acceptedAt,
        ).length
      : null,
  });
  const stops = routeStops(bookingsQuery.bookings);
  const unknown = "–";
  const partySettled = !bookingsQuery.isLoading && !membersQuery.isLoading;

  const eyebrow =
    phase.kind === "underway"
      ? t("tripsHome.underWay", { day: phase.day, total: phase.total })
      : phase.kind === "ahead"
        ? t("tripsHome.nextUp", { count: phase.days })
        : "";
  const dates = tripDatesLabel(trip, t, i18n.language, { weekday: true });

  return (
    <View
      style={[
        styles.card,
        { backgroundColor: colors.surface, borderColor: colors.border },
      ]}
      testID="next-trip-card"
    >
      <View style={[styles.body, isWide && styles.bodyWide]}>
        <Eyebrow tone="accent">{eyebrow}</Eyebrow>
        <View>
          <Text
            style={[
              styles.title,
              isWide && styles.titleWide,
              { color: colors.textPrimary },
            ]}
            accessibilityRole="header"
          >
            {trip.title}
          </Text>
          <Text style={[styles.dates, { color: colors.textSecondary }]}>
            {dates}
          </Text>
        </View>
        <RouteStrip stops={stops} />
        <View style={[styles.stats, { borderTopColor: colors.border }]}>
          <Stat
            value={bookingsKnown ? String(stats.confirmed) : unknown}
            label={t("tripsHome.bookingsConfirmed", {
              count: bookingsKnown ? stats.confirmed : 0,
            })}
          />
          {stats.openDays !== null && stats.totalDays !== null && (
            <Stat
              value={
                daysKnown
                  ? t("tripsHome.openOfTotal", {
                      open: stats.openDays,
                      total: stats.totalDays,
                    })
                  : unknown
              }
              label={t("tripsHome.daysOpen")}
            />
          )}
          {!(partySettled && stats.travellers === null) && (
            <Stat
              value={
                partySettled && bookingsKnown
                  ? String(stats.travellers)
                  : unknown
              }
              label={t("tripsHome.travellers", {
                count: partySettled ? (stats.travellers ?? 0) : 0,
              })}
            />
          )}
        </View>
        <View style={styles.actions}>
          <Button
            label={t("tripsHome.openTrip")}
            accessibilityLabel={t("tripsHome.openTripNamed", {
              title: trip.title,
            })}
            variant="inverse"
            onPress={onOpen}
            testID="next-trip-open"
          />
          {daysKnown && !!stats.openDays && (
            <Button
              label={t("tripsHome.planOpenDays")}
              variant="outline"
              onPress={onPlan}
              testID="next-trip-plan"
            />
          )}
        </View>
      </View>
      {isWide && stops.length >= 2 && (
        <View style={styles.art}>
          <RouteArt stops={stops} />
        </View>
      )}
    </View>
  );
}

const styles = StyleSheet.create({
  card: {
    borderWidth: 1,
    borderRadius: 20,
    overflow: "hidden",
    flexDirection: "row",
  },
  body: { flex: 3, minWidth: 0, padding: 20, gap: 18 },
  bodyWide: { padding: space.xxl },
  art: { flex: 2 },
  title: {
    fontFamily: fonts.display,
    fontSize: 36,
    lineHeight: 40,
    letterSpacing: -1,
  },
  titleWide: { fontSize: 56, lineHeight: 58, letterSpacing: -1.7 },
  dates: { fontSize: 15, marginTop: 10 },
  stats: {
    flexDirection: "row",
    gap: space.md,
    borderTopWidth: 1,
    paddingTop: 18,
  },
  stat: { flex: 1, minWidth: 0 },
  statValue: { fontFamily: fonts.display, fontSize: 26, lineHeight: 30 },
  statLabel: { fontSize: 13, marginTop: 2 },
  actions: { flexDirection: "row", flexWrap: "wrap", gap: 10 },
});
