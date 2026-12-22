import { Monitor, Moon, Sun } from "lucide-react-native";
import { useTranslation } from "react-i18next";
import { ChoiceGroup } from "@/components/ui/ChoiceGroup";
import { useTheme } from "@/lib/theme";

export function ThemePicker() {
  const { t } = useTranslation();
  const { mode, setMode } = useTheme();
  return (
    <ChoiceGroup
      label={t("settings.appearance.title")}
      value={mode}
      onChange={setMode}
      testID="theme"
      options={[
        {
          value: "light",
          label: t("settings.appearance.light"),
          icon: (color) => <Sun color={color} size={18} />,
        },
        {
          value: "dark",
          label: t("settings.appearance.dark"),
          icon: (color) => <Moon color={color} size={18} />,
        },
        {
          value: "system",
          label: t("settings.appearance.system"),
          icon: (color) => <Monitor color={color} size={18} />,
        },
      ]}
    />
  );
}
