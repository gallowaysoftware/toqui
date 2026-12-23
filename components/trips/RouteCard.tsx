import { Fragment } from "react";
import { ScrollView, StyleSheet, View } from "react-native";
import { useTranslation } from "react-i18next";
import { Text } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { useIsWide } from "@/lib/hooks/useIsWide";
import { useTheme } from "@/lib/theme";
import type { RouteStop } from "@/lib/tripRoute";

// Route times are airport clock times carried as UTC milliseconds, so they are read back as UTC.
function clockDate(ms: number, locale: string): string {
  return new Date(ms).toLocaleDateString(locale, {
    day: "numeric",
    month: "short",
    timeZone: "UTC",
  });
}

function clockTime(ms: number): string {
  const at = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${pad(at.getUTCHours())}:${pad(at.getUTCMinutes())}`;
}

/** The trip's stops in a row: how long at each, and on a wide screen the flight between them. */
export function RouteCard({ stops }: { stops: RouteStop[] }) {
  const { t, i18n } = useTranslation();
  const { colors } = useTheme();
  const isWide = useIsWide();
  if (stops.length < 2) return null;

  const detail = (stop: RouteStop): string => {
    if (stop.nights !== null && stop.nights > 0)
      return t("tripPage.nights", { count: stop.nights });
    const at = stop.departs ?? stop.arrives;
    return at === null ? "" : clockDate(at, i18n.language);
  };
  // The day is left out where it is already under the stop's code.
  const leaves = (stop: RouteStop): string => {
    if (stop.departs === null) return "";
    if (!stop.departsDateOnly) return clockTime(stop.departs);
    const day = clockDate(stop.departs, i18n.language);
    return day === detail(stop) ? "" : day;
  };
  const flight = (onward: NonNullable<RouteStop["onward"]>): string =>
    [
      onward.flights.join(", "),
      onward.via.length > 0
        ? t("tripPage.via", { stops: onward.via.join(", ") })
        : "",
    ]
      .filter(Boolean)
      .join(" ");

  return (
    <View
      style={[
        styles.card,
        { backgroundColor: colors.surface, borderColor: colors.border },
      ]}
      role="group"
      aria-label={t("tripsHome.routeLabel", {
        stops: stops
          .map((stop) => [stop.code, detail(stop)].filter(Boolean).join(" "))
          .join(", "),
      })}
      testID="route-card"
    >
      <ScrollView
        horizontal
        showsHorizontalScrollIndicator={false}
        contentContainerStyle={styles.row}
      >
        {stops.map((stop, i) => (
          <Fragment key={`${stop.code}-${i}`}>
            <View>
              <Text
                style={[
                  styles.code,
                  isWide && styles.codeWide,
                  { color: colors.textPrimary },
                ]}
              >
                {stop.code}
              </Text>
              <Text style={[styles.detail, { color: colors.textSecondary }]}>
                {detail(stop)}
              </Text>
            </View>
            {i < stops.length - 1 && (
              <View style={styles.leg}>
                {isWide && stop.onward && (
                  <Text
                    style={[styles.legText, { color: colors.textSecondary }]}
                    numberOfLines={1}
                  >
                    {flight(stop.onward)}
                  </Text>
                )}
                <View
                  style={[
                    styles.line,
                    {
                      backgroundColor: stop.onward
                        ? colors.teal
                        : colors.borderStrong,
                    },
                  ]}
                />
                {isWide && stop.onward && leaves(stop) !== "" && (
                  <Text
                    style={[styles.legTime, { color: colors.textSecondary }]}
                  >
                    {leaves(stop)}
                  </Text>
                )}
              </View>
            )}
          </Fragment>
        ))}
      </ScrollView>
    </View>
  );
}

const styles = StyleSheet.create({
  card: { borderWidth: 1, borderRadius: radius.card },
  row: {
    flexGrow: 1,
    flexDirection: "row",
    alignItems: "center",
    gap: space.sm,
    paddingVertical: 14,
    paddingHorizontal: space.lg,
  },
  code: { fontFamily: fonts.monoMedium, fontSize: 18, letterSpacing: 0.5 },
  codeWide: { fontSize: 22 },
  detail: { fontFamily: fonts.body, fontSize: 12, minHeight: 16 },
  leg: { flex: 1, minWidth: 28, alignItems: "center", gap: 4 },
  line: { alignSelf: "stretch", height: 2 },
  legText: { fontFamily: fonts.body, fontSize: 12, maxWidth: "100%" },
  legTime: { fontFamily: fonts.mono, fontSize: 12 },
});
