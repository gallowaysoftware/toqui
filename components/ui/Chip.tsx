import type { ReactNode } from "react";
import { Pressable, StyleSheet } from "react-native";
import { Text } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

type Props = {
  label: string;
  onPress: () => void;
  icon?: (color: string) => ReactNode;
  testID?: string;
};

/** A suggestion the user can take with one tap: quieter than a button, and several sit in a row. */
export function Chip({ label, onPress, icon, testID }: Props) {
  const { colors } = useTheme();
  return (
    <Pressable
      onPress={onPress}
      testID={testID}
      accessibilityRole="button"
      accessibilityLabel={label}
      style={({ pressed }) => [
        styles.chip,
        { borderColor: colors.borderStrong },
        pressed && { backgroundColor: colors.surfaceTertiary },
      ]}
    >
      {icon?.(colors.textSecondary)}
      <Text style={[styles.label, { color: colors.textPrimary }]}>{label}</Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  chip: {
    minHeight: 44,
    paddingHorizontal: 14,
    borderRadius: radius.pill,
    borderWidth: 1,
    flexDirection: "row",
    alignItems: "center",
    gap: space.sm,
  },
  label: { fontFamily: fonts.body, fontSize: 14 },
});
