import { Stack, useLocalSearchParams, type Href } from "expo-router";
import { useTranslation } from "react-i18next";
import { HeaderBack } from "@/components/shell/HeaderBack";
import { fonts } from "@/lib/design";
import { useTheme } from "@/lib/theme";

export default function TripDetailLayout() {
  const { colors } = useTheme();
  const { t } = useTranslation();
  const { tripId } = useLocalSearchParams<{ tripId: string }>();
  const tripPage = `/trips/${encodeURIComponent(tripId)}` as Href;

  return (
    <Stack
      screenOptions={{
        headerStyle: { backgroundColor: colors.surfaceSecondary },
        headerTintColor: colors.textPrimary,
        headerTitleStyle: { fontFamily: fonts.display, fontSize: 20 },
        headerShadowVisible: false,
        contentStyle: { backgroundColor: colors.surfaceSecondary },
        headerLeft: () => <HeaderBack fallback={tripPage} />,
      }}
    >
      <Stack.Screen
        name="index"
        options={{
          title: "Trip",
          headerLeft: () => <HeaderBack fallback="/" />,
        }}
      />
      <Stack.Screen name="chat" options={{ title: "Chat" }} />
      <Stack.Screen name="bookings" options={{ title: t("bookings.title") }} />
      <Stack.Screen
        name="booking/[bookingId]"
        options={{ title: t("bookings.detailTitle") }}
      />
      <Stack.Screen name="members" options={{ title: t("collaborators.title") }} />
      <Stack.Screen name="settings" options={{ title: t("tripSettings.title") }} />
    </Stack>
  );
}
