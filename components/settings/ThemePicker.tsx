import { Pressable, StyleSheet, View } from "react-native";
import { Monitor, Moon, Sun } from "lucide-react-native";
import { useTranslation } from "react-i18next";
import { Text } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

const OPTIONS = [
  { mode: "light", Icon: Sun },
  { mode: "dark", Icon: Moon },
  { mode: "system", Icon: Monitor },
] as const;

export function ThemePicker() {
  const { t } = useTranslation();
  const { colors, mode, setMode } = useTheme();
  return (
    <View
      accessibilityRole="radiogroup"
      accessibilityLabel={t("settings.appearance.title")}
      style={styles.row}
    >
      {OPTIONS.map(({ mode: option, Icon }) => {
        const chosen = mode === option;
        const tint = chosen ? colors.accent : colors.textSecondary;
        return (
          <Pressable
            key={option}
            onPress={() => setMode(option)}
            accessibilityRole="radio"
            aria-checked={chosen}
            testID={`theme-${option}`}
            style={[
              styles.option,
              {
                borderColor: chosen ? colors.accent : colors.borderStrong,
                backgroundColor: chosen ? colors.accentSoft : "transparent",
              },
            ]}
          >
            <Icon color={tint} size={18} />
            <Text style={[styles.label, { color: tint }]}>
              {t(`settings.appearance.${option}`)}
            </Text>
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
});
