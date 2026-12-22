import { StyleSheet } from "react-native";
import type { ComponentProps } from "react";
import { Text } from "@/components/ui/Text";
import { fonts } from "@/lib/design";
import { useTheme } from "@/lib/theme";

type Props = ComponentProps<typeof Text> & { tone?: "muted" | "accent" };

/** The small mono capitals above a title: a date, a count, a section name. */
export function Eyebrow({ tone = "muted", style, ...rest }: Props) {
  const { colors } = useTheme();
  const color = tone === "accent" ? colors.accent : colors.textSecondary;
  return <Text {...rest} style={[styles.eyebrow, { color }, style]} />;
}

const styles = StyleSheet.create({
  eyebrow: {
    fontFamily: fonts.mono,
    fontSize: 12,
    letterSpacing: 1.2,
    textTransform: "uppercase",
  },
});
