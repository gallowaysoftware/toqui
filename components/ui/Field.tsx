import type { ComponentProps } from "react";
import { StyleSheet, View } from "react-native";
import { Text, TextInput } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

type Props = ComponentProps<typeof TextInput> & {
  label: string;
  /** A line under the input: what the field is for, or what it will accept. */
  hint?: string;
};

/** A labelled text input. The label is the input's accessible name. */
export function Field({ label, hint, style, ...input }: Props) {
  const { colors } = useTheme();
  return (
    <View style={styles.field}>
      <Text style={[styles.label, { color: colors.textPrimary }]}>{label}</Text>
      <TextInput
        accessibilityLabel={label}
        placeholderTextColor={colors.textTertiary}
        {...input}
        style={[
          styles.input,
          {
            borderColor: colors.inputBorder,
            backgroundColor: colors.inputBg,
            color: colors.textPrimary,
          },
          style,
        ]}
      />
      {hint ? (
        <Text style={[styles.hint, { color: colors.textSecondary }]}>
          {hint}
        </Text>
      ) : null}
    </View>
  );
}

const styles = StyleSheet.create({
  field: { gap: 6 },
  label: { fontFamily: fonts.bodySemibold, fontSize: 13 },
  input: {
    minHeight: 48,
    borderWidth: 1,
    borderRadius: radius.control,
    paddingHorizontal: space.md,
    paddingVertical: space.md,
    // 16px keeps iOS Safari from zooming the page when the field takes focus.
    fontSize: 16,
  },
  hint: { fontSize: 13, lineHeight: 18 },
});
