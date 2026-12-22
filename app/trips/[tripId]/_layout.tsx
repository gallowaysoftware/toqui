import { Stack } from "expo-router";
import { useTranslation } from "react-i18next";
import { fonts } from "@/lib/design";
import { useTheme } from "@/lib/theme";

export default function TripDetailLayout() {
  const { colors } = useTheme();
  const { t } = useTranslation();

  return (
    <Stack
      screenOptions={{
        headerStyle: { backgroundColor: colors.surfaceSecondary },
        headerTintColor: colors.textPrimary,
        headerTitleStyle: { fontFamily: fonts.display, fontSize: 20 },
        headerShadowVisible: false,
        contentStyle: { backgroundColor: colors.surfaceSecondary },
      }}
    >
      <Stack.Screen name="index" options={{ title: "Trip" }} />
      <Stack.Screen name="chat" options={{ title: "Chat" }} />
      <Stack.Screen name="bookings" options={{ title: t("bookings.title") }} />
      <Stack.Screen name="members" options={{ title: t("collaborators.title") }} />
      <Stack.Screen name="settings" options={{ title: t("tripSettings.title") }} />
    </Stack>
  );
}
