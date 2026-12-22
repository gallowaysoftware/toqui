import type { ReactNode } from "react";
import { Pressable, StyleSheet } from "react-native";
import { radius } from "@/lib/design";
import { useTheme } from "@/lib/theme";

type Props = {
  /** What the button does; an icon alone says nothing to a screen reader. */
  label: string;
  onPress: () => void;
  icon: (color: string) => ReactNode;
  outlined?: boolean;
  disabled?: boolean;
  testID?: string;
};

export function IconButton({
  label,
  onPress,
  icon,
  outlined,
  disabled,
  testID,
}: Props) {
  const { colors } = useTheme();
  return (
    <Pressable
      onPress={onPress}
      disabled={disabled}
      testID={testID}
      accessibilityRole="button"
      accessibilityLabel={label}
      accessibilityState={{ disabled: !!disabled }}
      style={({ pressed }) => [
        styles.button,
        outlined && { borderWidth: 1, borderColor: colors.borderStrong },
        pressed && styles.pressed,
        disabled && styles.disabled,
      ]}
    >
      {icon(colors.textPrimary)}
    </Pressable>
  );
}

const styles = StyleSheet.create({
  button: {
    width: 44,
    height: 44,
    borderRadius: radius.control,
    alignItems: "center",
    justifyContent: "center",
  },
  pressed: { opacity: 0.7 },
  disabled: { opacity: 0.5 },
});
