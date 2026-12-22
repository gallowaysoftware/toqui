import { View, StyleSheet, ActivityIndicator } from "react-native";
import { Share2 } from "lucide-react-native";
import { useTranslation } from "react-i18next";
import { Text } from "@/components/ui/Text";
import { Button } from "@/components/ui/Button";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

interface SharePromptCardProps {
  onShare: () => void;
  isSharing?: boolean;
}

/** Shown once per trip, after the assistant first adds to the plan; the screen remembers it was shown. */
export function SharePromptCard({ onShare, isSharing }: SharePromptCardProps) {
  const { t } = useTranslation();
  const { colors } = useTheme();

  return (
    <View
      style={[
        styles.card,
        { backgroundColor: colors.surface, borderColor: colors.border },
      ]}
      testID="share-prompt-card"
    >
      <View style={styles.words}>
        <Text style={[styles.title, { color: colors.textPrimary }]}>
          {t("share.promptTitle")}
        </Text>
        <Text style={[styles.subtitle, { color: colors.textSecondary }]}>
          {t("share.promptSubtitle")}
        </Text>
      </View>
      <Button
        label={t("share.button")}
        onPress={onShare}
        variant="inverse"
        disabled={isSharing}
        icon={(color) =>
          isSharing ? (
            <ActivityIndicator size="small" color={color} />
          ) : (
            <Share2 color={color} size={16} />
          )
        }
      />
    </View>
  );
}

const styles = StyleSheet.create({
  card: {
    flexDirection: "row",
    flexWrap: "wrap",
    alignItems: "center",
    gap: space.md,
    borderWidth: 1,
    borderRadius: radius.card,
    padding: space.lg,
    marginBottom: space.lg,
  },
  words: { flex: 1, minWidth: 180, gap: 2 },
  title: { fontFamily: fonts.bodySemibold, fontSize: 15 },
  subtitle: { fontSize: 13 },
});
