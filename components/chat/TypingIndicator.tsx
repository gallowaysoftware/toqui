import { useEffect, useRef } from "react";
import { View, StyleSheet, Animated } from "react-native";
import { useTranslation } from "react-i18next";
import { Text } from "@/components/ui/Text";
import { fonts, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

interface TypingIndicatorProps {
  toolName?: string | null;
}

// What the assistant is doing, by the name of the tool the server reports.
// The server passes on the model's spelling (createItineraryItems, web-search), so names are matched by their letters.
const WORK: Record<string, string> = {
  create_itinerary_items: "plan",
  reorder_itinerary_items: "plan",
  delete_itinerary_items: "plan",
  create_trip: "trip",
  update_trip: "trip",
  select_trip: "trip",
  web_search: "search",
  place_lookup: "places",
  nearby_places: "places",
  get_weather: "weather",
  currency_convert: "currency",
  suggest_expert: "expert",
};

const letters = (name: string) => name.toLowerCase().replace(/[^a-z]/g, "");
const WORK_BY_LETTERS = new Map(
  Object.entries(WORK).map(([tool, work]) => [letters(tool), work]),
);

function PulsingDot({ color, delay }: { color: string; delay: number }) {
  const opacity = useRef(new Animated.Value(0.3)).current;

  useEffect(() => {
    const pulse = Animated.loop(
      Animated.sequence([
        Animated.timing(opacity, {
          toValue: 1,
          duration: 400,
          delay,
          useNativeDriver: true,
        }),
        Animated.timing(opacity, {
          toValue: 0.3,
          duration: 400,
          useNativeDriver: true,
        }),
      ]),
    );
    pulse.start();
    return () => pulse.stop();
  }, [opacity, delay]);

  return (
    <Animated.View style={[styles.dot, { backgroundColor: color, opacity }]} />
  );
}

export function TypingIndicator({ toolName }: TypingIndicatorProps) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const label = toolName
    ? t(`chat.working.${WORK_BY_LETTERS.get(letters(toolName)) ?? "other"}`)
    : t("chat.working.thinking");

  return (
    <View
      style={styles.row}
      accessibilityLiveRegion="polite"
      accessibilityLabel={label}
    >
      <View style={styles.dots}>
        <PulsingDot color={colors.textTertiary} delay={0} />
        <PulsingDot color={colors.textTertiary} delay={150} />
        <PulsingDot color={colors.textTertiary} delay={300} />
      </View>
      {toolName ? (
        <Text style={[styles.text, { color: colors.textSecondary }]}>
          {label}
        </Text>
      ) : null}
    </View>
  );
}

const styles = StyleSheet.create({
  row: {
    flexDirection: "row",
    alignItems: "center",
    gap: space.sm,
    minHeight: 24,
    marginBottom: space.md,
  },
  dots: { flexDirection: "row", gap: space.xs, alignItems: "center" },
  dot: { width: 6, height: 6, borderRadius: 3 },
  text: { fontFamily: fonts.mono, fontSize: 13 },
});
