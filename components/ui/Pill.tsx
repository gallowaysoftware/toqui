import { StyleSheet, View } from "react-native";
import { Text } from "@/components/ui/Text";
import { fonts, radius } from "@/lib/design";
import { useTheme } from "@/lib/theme";

type Tone = "neutral" | "teal" | "accent";

export function Pill({
  label,
  tone = "neutral",
}: {
  label: string;
  tone?: Tone;
}) {
  const { colors } = useTheme();
  const look = {
    neutral: { fill: colors.surfaceTertiary, text: colors.textSecondary },
    teal: { fill: colors.tealSoft, text: colors.teal },
    accent: { fill: colors.accentSoft, text: colors.accent },
  }[tone];
  return (
    <View style={[styles.pill, { backgroundColor: look.fill }]}>
      <Text style={[styles.label, { color: look.text }]}>{label}</Text>
    </View>
  );
}

const styles = StyleSheet.create({
  pill: {
    borderRadius: radius.pill,
    paddingHorizontal: 10,
    paddingVertical: 4,
  },
  label: { fontFamily: fonts.bodySemibold, fontSize: 12 },
});
