import { Pressable, StyleSheet, View } from "react-native";
import { MessageCircle } from "lucide-react-native";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/Button";
import { Eyebrow } from "@/components/ui/Eyebrow";
import { Text } from "@/components/ui/Text";
import { radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

export type AskPrompt = { label: string; prompt: string };

/** The way into the trip's chat from beside the plan, with a few questions worth asking next. */
export function AskCard({
  note,
  prompts,
  onAsk,
}: {
  note: string;
  prompts: AskPrompt[];
  onAsk: (prompt?: string) => void;
}) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  return (
    <View
      style={[
        styles.card,
        { backgroundColor: colors.surface, borderColor: colors.border },
      ]}
      testID="ask-card"
    >
      <Eyebrow role="heading" aria-level={2}>
        {t("tripPage.ask.title")}
      </Eyebrow>
      <Text style={[styles.note, { color: colors.textSecondary }]}>{note}</Text>
      {prompts.map(({ label, prompt }) => (
        <Pressable
          key={label}
          role="button"
          onPress={() => onAsk(prompt)}
          style={[
            styles.prompt,
            {
              backgroundColor: colors.surfaceSecondary,
              borderColor: colors.border,
            },
          ]}
        >
          <Text style={[styles.promptText, { color: colors.textPrimary }]}>
            {label}
          </Text>
        </Pressable>
      ))}
      <Button
        label={t("tripPage.ask.button")}
        variant="inverse"
        icon={(color) => <MessageCircle color={color} size={16} />}
        onPress={() => onAsk()}
      />
    </View>
  );
}

const styles = StyleSheet.create({
  card: {
    borderWidth: 1,
    borderRadius: radius.card,
    padding: space.lg,
    gap: space.md,
  },
  note: { fontSize: 14, lineHeight: 20 },
  prompt: {
    minHeight: 44,
    justifyContent: "center",
    paddingHorizontal: space.md,
    paddingVertical: space.sm,
    borderWidth: 1,
    borderRadius: radius.control,
  },
  promptText: { fontSize: 14, lineHeight: 20 },
});
