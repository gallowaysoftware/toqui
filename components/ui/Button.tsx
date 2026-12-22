import type { ReactNode } from "react";
import { Pressable, StyleSheet } from "react-native";
import type { StyleProp, ViewStyle } from "react-native";
import { Text } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

type Variant = "primary" | "inverse" | "outline" | "danger";

type Props = {
  label: string;
  onPress: () => void;
  /** primary: the one loud action on a screen. inverse: a strong second. outline: everything else. danger: what cannot be undone. */
  variant?: Variant;
  icon?: (color: string) => ReactNode;
  disabled?: boolean;
  testID?: string;
  accessibilityLabel?: string;
  style?: StyleProp<ViewStyle>;
};

export function Button({
  label,
  onPress,
  variant = "primary",
  icon,
  disabled,
  testID,
  accessibilityLabel,
  style,
}: Props) {
  const { colors } = useTheme();
  const look = {
    primary: {
      fill: colors.accent,
      text: colors.onAccent,
      border: colors.accent,
    },
    inverse: {
      fill: colors.inverse,
      text: colors.onInverse,
      border: colors.inverse,
    },
    outline: {
      fill: "transparent",
      text: colors.textPrimary,
      border: colors.borderStrong,
    },
    danger: {
      fill: "transparent",
      text: colors.error,
      border: colors.error,
    },
  }[variant];

  return (
    <Pressable
      onPress={onPress}
      disabled={disabled}
      testID={testID}
      accessibilityRole="button"
      accessibilityLabel={accessibilityLabel ?? label}
      accessibilityState={{ disabled: !!disabled }}
      style={({ pressed }) => [
        styles.button,
        { backgroundColor: look.fill, borderColor: look.border },
        pressed && styles.pressed,
        disabled && styles.disabled,
        style,
      ]}
    >
      {icon?.(look.text)}
      <Text style={[styles.label, { color: look.text }]}>{label}</Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  button: {
    minHeight: 44,
    paddingHorizontal: 18,
    borderRadius: radius.control,
    borderWidth: 1,
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "center",
    gap: space.sm,
  },
  pressed: { opacity: 0.85 },
  disabled: { opacity: 0.5 },
  label: { fontFamily: fonts.bodySemibold, fontSize: 15 },
});
