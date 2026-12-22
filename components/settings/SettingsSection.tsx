import type { ReactNode } from "react";
import { Pressable, StyleSheet, View } from "react-native";
import { ChevronRight } from "lucide-react-native";
import { Text } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

type Props = {
  title: string;
  description?: string;
  /** For the one section whose action cannot be undone. */
  danger?: boolean;
  testID?: string;
  children: ReactNode;
};

export function SettingsSection({
  title,
  description,
  danger,
  testID,
  children,
}: Props) {
  const { colors } = useTheme();
  return (
    <View
      testID={testID}
      style={[
        styles.card,
        {
          backgroundColor: colors.surface,
          borderColor: danger ? colors.error : colors.border,
        },
      ]}
    >
      <View style={styles.head}>
        <Text
          accessibilityRole="header"
          aria-level={2}
          style={[
            styles.title,
            { color: danger ? colors.error : colors.textPrimary },
          ]}
        >
          {title}
        </Text>
        {description ? (
          <Text style={[styles.description, { color: colors.textSecondary }]}>
            {description}
          </Text>
        ) : null}
      </View>
      {children}
    </View>
  );
}

export function SettingsLink({
  label,
  onPress,
  testID,
}: {
  label: string;
  onPress: () => void;
  testID?: string;
}) {
  const { colors } = useTheme();
  return (
    <Pressable
      onPress={onPress}
      testID={testID}
      accessibilityRole="link"
      style={({ pressed }) => [
        styles.link,
        { borderTopColor: colors.border },
        pressed && styles.pressed,
      ]}
    >
      <Text style={[styles.linkLabel, { color: colors.textPrimary }]}>
        {label}
      </Text>
      <ChevronRight color={colors.textTertiary} size={18} />
    </Pressable>
  );
}

const styles = StyleSheet.create({
  card: {
    borderWidth: 1,
    borderRadius: radius.card,
    padding: space.xl,
    gap: space.lg,
  },
  head: { gap: space.xs },
  title: { fontFamily: fonts.displaySemibold, fontSize: 18, lineHeight: 24 },
  description: { fontSize: 14, lineHeight: 20 },
  link: {
    minHeight: 48,
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: space.md,
    borderTopWidth: 1,
  },
  linkLabel: { fontSize: 15 },
  pressed: { opacity: 0.7 },
});
