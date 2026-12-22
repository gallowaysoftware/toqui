import { Fragment } from "react";
import { StyleSheet, View } from "react-native";
import { useTranslation } from "react-i18next";
import { Text } from "@/components/ui/Text";
import { fonts } from "@/lib/design";
import { useTheme } from "@/lib/theme";

/** A trip's airports in order: YYG → MEX → CUN → YYG. */
export function RouteStrip({
  stops,
  size = 18,
}: {
  stops: string[];
  size?: number;
}) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  if (stops.length < 2) return null;
  return (
    <View
      style={styles.strip}
      accessible
      role="group"
      aria-label={t("tripsHome.routeLabel", {
        stops: stops.join(", "),
      })}
      testID="route-strip"
    >
      {stops.map((stop, i) => (
        <Fragment key={`${stop}-${i}`}>
          {i > 0 && (
            <Text
              style={[styles.code, { fontSize: size, color: colors.teal }]}
              aria-hidden
            >
              →
            </Text>
          )}
          <Text
            style={[styles.code, { fontSize: size, color: colors.textPrimary }]}
          >
            {stop}
          </Text>
        </Fragment>
      ))}
    </View>
  );
}

const styles = StyleSheet.create({
  strip: {
    flexDirection: "row",
    flexWrap: "wrap",
    alignItems: "center",
    gap: 10,
  },
  code: { fontFamily: fonts.monoMedium, letterSpacing: 0.7 },
});
