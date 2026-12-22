import { Stack } from "expo-router";
import { fonts } from "@/lib/design";
import { useTheme } from "@/lib/theme";

export default function TripDetailLayout() {
  const { colors } = useTheme();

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
      <Stack.Screen name="bookings" options={{ title: "Bookings" }} />
      <Stack.Screen name="members" options={{ title: "Trip Members" }} />
      <Stack.Screen name="settings" options={{ title: "Trip Settings" }} />
    </Stack>
  );
}
