import { Pressable, StyleSheet, View, useWindowDimensions } from "react-native";
import { ChevronRight, Sparkles } from "lucide-react-native";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { Button } from "@/components/ui/Button";
import { Eyebrow } from "@/components/ui/Eyebrow";
import { Text } from "@/components/ui/Text";
import { itemIcon } from "@/components/itinerary/itemIcon";
import { fonts, radius, space } from "@/lib/design";
import { useIsWide } from "@/lib/hooks/useIsWide";
import { hasTime, itemClock } from "@/lib/itineraryTime";
import { useTheme } from "@/lib/theme";
import { formatTripDay } from "@/lib/tripDates";
import type { DayBlock, TripDay } from "@/lib/tripDays";
import type { ItineraryItem } from "@gen/toqui/v1/trip_pb";

// Room for "14:10" at the base text size; it grows with the reader's text size so untimed rows stay aligned.
const CLOCK_WIDTH = 52;

type Props = {
  blocks: DayBlock[];
  /** Asked of one open slot: the days it covers. Left out where the reader cannot plan, and the slots then only say they are open. */
  onAskIdeas?: (days: TripDay[]) => void;
  /** What opening an item does, for one that stands for a booking the reader can see. */
  openItem?: (item: ItineraryItem) => (() => void) | undefined;
};

/** "Sat 20 Mar", "Wed 24 Mar to Sat 27 Mar", or the day numbers when the trip has no dates. */
export function daysLabel(
  days: TripDay[],
  t: TFunction,
  locale: string,
): string {
  const first = days[0];
  const last = days[days.length - 1];
  const name = (day: TripDay) =>
    day.date
      ? formatTripDay(day.date, locale, { weekday: true })
      : t("tripPage.dayNumber", { day: day.dayNumber });
  return first === last
    ? name(first)
    : t("tripsHome.dateRange", { start: name(first), end: name(last) });
}

function dayNumbers(days: TripDay[], t: TFunction): string {
  const first = days[0].dayNumber;
  const last = days[days.length - 1].dayNumber;
  return first === last
    ? t("tripPage.dayNumber", { day: first })
    : t("tripPage.dayNumbers", { first, last });
}

/** One thing on the plan: its time where it happens, what it is, and its note. */
export function ItineraryItemRow({
  item,
  showClock = true,
  onOpen,
}: {
  item: ItineraryItem;
  showClock?: boolean;
  onOpen?: () => void;
}) {
  const { colors } = useTheme();
  const { fontScale } = useWindowDimensions();
  const Icon = itemIcon(item.type);
  const clock = itemClock(item);
  return (
    <Pressable
      onPress={onOpen}
      disabled={!onOpen}
      accessibilityRole={onOpen ? "link" : undefined}
      testID={onOpen ? "plan-item-open" : undefined}
      style={({ pressed }) => [
        styles.item,
        { backgroundColor: colors.surface, borderColor: colors.border },
        pressed && styles.pressed,
      ]}
    >
      {showClock && (
        <View style={{ minWidth: CLOCK_WIDTH * fontScale }}>
          {clock && (
            <Text style={[styles.time, { color: colors.textPrimary }]}>
              {clock.time}
            </Text>
          )}
          {clock?.end && (
            <Text style={[styles.zone, { color: colors.textSecondary }]}>
              {`– ${clock.end}`}
            </Text>
          )}
          {clock?.zone && (
            <Text style={[styles.zone, { color: colors.textSecondary }]}>
              {clock.zone}
            </Text>
          )}
        </View>
      )}
      <Icon color={colors.teal} size={18} />
      <View style={styles.itemText}>
        <Text style={[styles.itemTitle, { color: colors.textPrimary }]}>
          {item.title}
        </Text>
        {item.description ? (
          <Text
            style={[styles.itemSub, { color: colors.textSecondary }]}
            numberOfLines={2}
          >
            {item.description}
          </Text>
        ) : null}
      </View>
      {onOpen ? <ChevronRight color={colors.textTertiary} size={18} /> : null}
    </Pressable>
  );
}

function OpenSlot({
  days,
  label,
  onAskIdeas,
}: {
  days: TripDay[];
  label: string;
  onAskIdeas: Props["onAskIdeas"];
}) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  return (
    <View
      style={[styles.open, { borderColor: colors.borderStrong }]}
      testID="open-days"
    >
      <Text style={[styles.itemTitle, { color: colors.textPrimary }]}>
        {days.length === 1
          ? t("tripPage.nothingPlanned")
          : t("tripPage.openDays", { count: days.length })}
      </Text>
      {onAskIdeas && (
        <Button
          label={t("tripPage.askForIdeas")}
          variant="inverse"
          icon={(color) => <Sparkles color={color} size={16} />}
          accessibilityLabel={t("tripPage.askForIdeasFor", { dates: label })}
          onPress={() => onAskIdeas(days)}
          style={styles.openAction}
        />
      )}
    </View>
  );
}

/** The trip day by day: what happens when, and a slot wherever nothing is planned yet. */
export function DayTimeline({ blocks, onAskIdeas, openItem }: Props) {
  const { t, i18n } = useTranslation();
  const { colors } = useTheme();
  const isWide = useIsWide();

  return (
    <View style={styles.timeline}>
      {blocks.map((block) => {
        const days = block.kind === "day" ? [block.day] : block.days;
        const day = days[0];
        // A day with no times at all keeps its rows flush left; one timed item gives every row the column.
        const timed = day.items.some(hasTime);
        const place =
          block.kind === "day"
            ? (day.summary ?? (day.travel ? t("tripPage.travelDay") : null))
            : null;
        return (
          <View
            key={day.dayNumber}
            style={[styles.block, isWide && styles.blockWide]}
          >
            <View style={isWide ? styles.dateWide : styles.dateNarrow}>
              <Text
                role="heading"
                aria-level={3}
                style={[styles.date, { color: colors.textPrimary }]}
              >
                {daysLabel(days, t, i18n.language)}
              </Text>
              <Eyebrow>
                {[day.date ? dayNumbers(days, t) : null, place]
                  .filter(Boolean)
                  .join(" · ")}
              </Eyebrow>
            </View>
            <View style={styles.rows}>
              {block.kind === "day" ? (
                day.items.map((item) => (
                  <ItineraryItemRow
                    key={item.id}
                    item={item}
                    showClock={timed}
                    onOpen={openItem?.(item)}
                  />
                ))
              ) : (
                <OpenSlot
                  days={days}
                  label={daysLabel(days, t, i18n.language)}
                  onAskIdeas={onAskIdeas}
                />
              )}
            </View>
          </View>
        );
      })}
    </View>
  );
}

const styles = StyleSheet.create({
  timeline: { gap: space.xl },
  block: { gap: space.sm },
  blockWide: { flexDirection: "row", gap: space.xl },
  dateNarrow: { gap: 2 },
  dateWide: { width: 168, gap: 4, paddingTop: space.md },
  date: { fontFamily: fonts.display, fontSize: 20, letterSpacing: -0.2 },
  rows: { flex: 1, minWidth: 0, gap: space.sm },
  item: {
    flexDirection: "row",
    alignItems: "center",
    gap: space.md,
    borderWidth: 1,
    borderRadius: radius.row,
    paddingVertical: space.md,
    paddingHorizontal: 14,
  },
  time: { fontFamily: fonts.monoMedium, fontSize: 15 },
  zone: { fontFamily: fonts.body, fontSize: 11, letterSpacing: 0.6 },
  pressed: { opacity: 0.7 },
  itemText: { flex: 1, minWidth: 0, gap: 2 },
  itemTitle: { fontFamily: fonts.bodySemibold, fontSize: 15 },
  itemSub: { fontFamily: fonts.body, fontSize: 13, lineHeight: 18 },
  open: {
    borderWidth: 1.5,
    borderStyle: "dashed",
    borderRadius: radius.row,
    padding: 14,
    gap: 10,
    flexDirection: "row",
    flexWrap: "wrap",
    alignItems: "center",
    justifyContent: "space-between",
  },
  openAction: { minWidth: 160 },
});
