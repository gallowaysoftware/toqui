import { ChevronLeft } from "lucide-react-native";
import { useRouter, type Href } from "expo-router";
import { useTranslation } from "react-i18next";
import { IconButton } from "@/components/ui/IconButton";

// A stack offers no back button on the first screen it opens (a reload, a link), which strands a phone.
export function HeaderBack({ fallback }: { fallback: Href }) {
  const { t } = useTranslation();
  const router = useRouter();
  return (
    <IconButton
      label={t("tripPage.back")}
      icon={(color) => <ChevronLeft color={color} size={24} />}
      onPress={() =>
        router.canGoBack() ? router.back() : router.replace(fallback)
      }
    />
  );
}
