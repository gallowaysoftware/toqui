import { Tabs } from "expo-router";
import { Map, MessageCircle, Settings } from "lucide-react-native";
import { useTranslation } from "react-i18next";
import { useAuth } from "@/lib/auth";
import { fonts } from "@/lib/design";
import { useIsWide } from "@/lib/hooks/useIsWide";
import { useShowRail } from "@/lib/hooks/useShowRail";
import { useTheme } from "@/lib/theme";

export default function TabLayout() {
  const { colors } = useTheme();
  const { t } = useTranslation();
  const isWide = useIsWide();
  const railIsNav = useShowRail();
  const { isLoading: authLoading } = useAuth();
  // Until the saved session is read, a wide screen cannot tell which navigation it gets; show neither.
  const hideTabBar = railIsNav || (isWide && authLoading);
  return (
    <Tabs
      screenOptions={{
        tabBarActiveTintColor: colors.accent,
        tabBarInactiveTintColor: colors.textTertiary,
        tabBarStyle: hideTabBar
          ? { display: "none" }
          : { backgroundColor: colors.surface, borderTopColor: colors.border },
        tabBarLabelStyle: { fontFamily: fonts.bodyMedium },
        headerStyle: { backgroundColor: colors.surfaceSecondary },
        headerTintColor: colors.textPrimary,
        headerTitleStyle: { fontFamily: fonts.display, fontSize: isWide ? 28 : 20 },
        headerTitleAlign: "left",
        headerShadowVisible: false,
        sceneStyle: { backgroundColor: colors.surfaceSecondary },
      }}
    >
      <Tabs.Screen
        name="index"
        options={{
          title: t("nav.trips"),
          // The trips home draws its own title, beside its New trip button.
          headerShown: false,
          tabBarIcon: ({ color, size }) => <Map color={color} size={size} />,
        }}
      />
      <Tabs.Screen
        name="companion"
        options={{
          title: t("nav.companion"),
          tabBarIcon: ({ color, size }) => <MessageCircle color={color} size={size} />,
        }}
      />
      <Tabs.Screen
        name="settings"
        options={{
          title: t("nav.settings"),
          tabBarIcon: ({ color, size }) => <Settings color={color} size={size} />,
        }}
      />
    </Tabs>
  );
}
