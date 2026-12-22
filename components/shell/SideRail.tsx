import {
  Platform,
  Pressable,
  ScrollView,
  StyleSheet,
  View,
} from "react-native";
import { Link, usePathname, type Href } from "expo-router";
import { useTranslation } from "react-i18next";
import Svg, { Circle, Path } from "react-native-svg";
import { Text } from "@/components/ui/Text";
import { useAuth } from "@/lib/auth";
import { fonts, radius, RAIL_WIDTH, space } from "@/lib/design";
import { useTrips } from "@/lib/hooks/useTrips";
import { useTheme } from "@/lib/theme";

const MAX_TRIPS = 8;

// The mark keeps its own colour in both themes; only the arrow follows the rail behind it.
const MARK_FILL = "#ff7a5c";

/** "2027-03-20…" → "Mar 20" or "20 Mar", by language. Trip dates are calendar dates, so they are read without a zone shift. */
export function shortTripDate(iso: string, locale?: string): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso);
  if (!match) return "";
  const date = new Date(
    Date.UTC(Number(match[1]), Number(match[2]) - 1, Number(match[3])),
  );
  return date.toLocaleDateString(locale, {
    day: "numeric",
    month: "short",
    timeZone: "UTC",
  });
}

type RailTrip = { startDate: string; endDate: string };

/**
 * What to show when the rail has room for only some trips: those still ahead or
 * under way, soonest first; then undated ones; then past ones, latest first.
 */
export function orderTripsForRail<T extends RailTrip>(
  trips: T[],
  today: string,
): T[] {
  const rank = (trip: T) => {
    if (!trip.startDate) return 1;
    return (trip.endDate || trip.startDate).slice(0, 10) >= today ? 0 : 2;
  };
  return [...trips].sort((a, b) => {
    const byRank = rank(a) - rank(b);
    if (byRank !== 0) return byRank;
    const byDate = a.startDate.localeCompare(b.startDate);
    return rank(a) === 2 ? -byDate : byDate;
  });
}

function localToday(): string {
  const now = new Date();
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

// `aria-current` is the link state screen readers announce on the web; React Native has no such prop.
function currentProps(active: boolean): object {
  return Platform.OS === "web"
    ? { "aria-current": active ? "page" : undefined }
    : { "aria-selected": active };
}

export function isRailItemActive(pathname: string, href: string): boolean {
  if (href === "/") return pathname === "/" || pathname.startsWith("/trips");
  return pathname === href || pathname.startsWith(`${href}/`);
}

export function SideRail() {
  const { colors } = useTheme();
  const { t, i18n } = useTranslation();
  const { user } = useAuth();
  const { trips } = useTrips();
  const pathname = usePathname();

  const nav: { href: Href; label: string }[] = [
    { href: "/", label: t("nav.trips") },
    { href: "/companion", label: t("nav.companion") },
    { href: "/settings", label: t("nav.settings") },
  ];

  const listed = orderTripsForRail(trips, localToday()).slice(0, MAX_TRIPS);

  return (
    <View
      role="navigation"
      aria-label={t("nav.label")}
      testID="side-rail"
      style={[styles.rail, { backgroundColor: colors.rail }]}
    >
      <View style={styles.brand}>
        <Svg width={22} height={22} viewBox="0 0 24 24" aria-hidden>
          <Circle cx={12} cy={12} r={11} fill={MARK_FILL} />
          <Path
            d="M7 17 17 7M17 7h-6M17 7v6"
            fill="none"
            stroke={colors.rail}
            strokeWidth={2.4}
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </Svg>
        <Text style={[styles.wordmark, { color: colors.railText }]}>toqui</Text>
      </View>

      <View style={styles.group}>
        {nav.map((item) => {
          const active = isRailItemActive(pathname, item.href as string);
          return (
            <Link key={item.href as string} href={item.href} asChild>
              <Pressable
                accessibilityRole="link"
                {...currentProps(active)}
                style={StyleSheet.flatten([
                  styles.item,
                  active && { backgroundColor: colors.railActive },
                ])}
              >
                <Text
                  style={[
                    styles.itemLabel,
                    { color: active ? colors.railText : colors.railMuted },
                    active && styles.itemLabelActive,
                  ]}
                >
                  {item.label}
                </Text>
              </Pressable>
            </Link>
          );
        })}
      </View>

      {listed.length > 0 && (
        <ScrollView style={styles.trips} contentContainerStyle={styles.group}>
          <Text style={[styles.sectionLabel, { color: colors.railMuted }]}>
            {t("nav.yourTrips")}
          </Text>
          {listed.map((trip) => {
            const active = pathname.startsWith(`/trips/${trip.id}`);
            return (
              <Link key={trip.id} href={`/trips/${trip.id}`} asChild>
                <Pressable
                  accessibilityRole="link"
                  {...currentProps(active)}
                  style={StyleSheet.flatten([
                    styles.item,
                    styles.tripItem,
                    active && { backgroundColor: colors.railActive },
                  ])}
                >
                  <Text
                    numberOfLines={1}
                    style={[
                      styles.tripTitle,
                      { color: active ? colors.railText : colors.railMuted },
                    ]}
                  >
                    {trip.title}
                  </Text>
                  <Text style={[styles.tripDate, { color: colors.railMuted }]}>
                    {shortTripDate(trip.startDate, i18n.language)}
                  </Text>
                </Pressable>
              </Link>
            );
          })}
        </ScrollView>
      )}

      {user && (
        <Text
          numberOfLines={1}
          style={[styles.user, { color: colors.railMuted }]}
        >
          {user.name || user.email}
        </Text>
      )}
    </View>
  );
}

const styles = StyleSheet.create({
  rail: {
    width: RAIL_WIDTH,
    paddingHorizontal: 18,
    paddingVertical: 28,
    gap: 28,
  },
  brand: {
    flexDirection: "row",
    alignItems: "center",
    gap: 10,
    paddingHorizontal: 10,
  },
  wordmark: { fontFamily: fonts.display, fontSize: 24, letterSpacing: -0.5 },
  group: { gap: space.xs },
  item: {
    minHeight: 44,
    justifyContent: "center",
    paddingHorizontal: space.md,
    borderRadius: radius.control,
  },
  itemLabel: { fontSize: 15 },
  itemLabelActive: { fontWeight: "600" },
  trips: { flex: 1 },
  sectionLabel: {
    fontFamily: fonts.mono,
    fontSize: 11,
    letterSpacing: 1.1,
    textTransform: "uppercase",
    paddingHorizontal: space.md,
    paddingBottom: 6,
  },
  tripItem: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: space.sm,
  },
  tripTitle: { flex: 1, fontSize: 15 },
  tripDate: { fontFamily: fonts.mono, fontSize: 12 },
  user: { marginTop: "auto", fontSize: 13, paddingHorizontal: space.md },
});
