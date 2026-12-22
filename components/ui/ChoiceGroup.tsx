import type { ReactNode } from "react";
import { Pressable, StyleSheet, View } from "react-native";
import { Text } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

type Option<T extends string> = {
  value: T;
  label: string;
  icon?: (color: string) => ReactNode;
};

type Props<T extends string> = {
  /** Names the group for a screen reader; the options name themselves. */
  label: string;
  options: readonly Option<T>[];
  value: T;
  onChange: (value: T) => void;
  disabled?: boolean;
  /** Each option's testID is this, a dash, and its value. */
  testID?: string;
};

export function ChoiceGroup<T extends string>({
  label,
  options,
  value,
  onChange,
  disabled,
  testID,
}: Props<T>) {
  const { colors } = useTheme();
  return (
    <View
      accessibilityRole="radiogroup"
      accessibilityLabel={label}
      style={styles.row}
    >
      {options.map((option) => {
        const chosen = option.value === value;
        const tint = chosen ? colors.accent : colors.textSecondary;
        return (
          <Pressable
            key={option.value}
            onPress={() => onChange(option.value)}
            disabled={disabled}
            accessibilityRole="radio"
            aria-checked={chosen}
            testID={testID ? `${testID}-${option.value}` : undefined}
            style={[
              styles.option,
              {
                borderColor: chosen ? colors.accent : colors.borderStrong,
                backgroundColor: chosen ? colors.accentSoft : "transparent",
              },
              disabled && styles.disabled,
            ]}
          >
            {option.icon?.(tint)}
            <Text style={[styles.label, { color: tint }]}>{option.label}</Text>
          </Pressable>
        );
      })}
    </View>
  );
}

const styles = StyleSheet.create({
  row: { flexDirection: "row", gap: space.sm },
  option: {
    flex: 1,
    minHeight: 44,
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "center",
    gap: space.sm,
    borderWidth: 1,
    borderRadius: radius.control,
    paddingHorizontal: space.sm,
  },
  label: { fontFamily: fonts.bodySemibold, fontSize: 14 },
  disabled: { opacity: 0.5 },
});
