import { View, Image, StyleSheet } from "react-native";
import { useTranslation } from "react-i18next";
import { Text } from "@/components/ui/Text";
import { Eyebrow } from "@/components/ui/Eyebrow";
import type { PersonaIntroData } from "@/lib/hooks/useChat";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

interface PersonaIntroCardProps {
  persona: PersonaIntroData;
}

const AVATAR = 48;

/** Introduces the expert who takes over a conversation, in that expert's own colour. */
export function PersonaIntroCard({ persona }: PersonaIntroCardProps) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const accent = persona.accentColor || colors.accent;

  return (
    <View
      style={[
        styles.card,
        { backgroundColor: colors.surface, borderColor: colors.border },
      ]}
    >
      <View style={styles.header}>
        <View style={[styles.avatar, { borderColor: accent }]}>
          {persona.avatarUrl ? (
            <Image source={{ uri: persona.avatarUrl }} style={styles.fill} />
          ) : (
            <View
              style={[
                styles.fill,
                styles.initial,
                { backgroundColor: colors.surfaceTertiary },
              ]}
            >
              <Text style={[styles.initialText, { color: colors.textPrimary }]}>
                {persona.name.charAt(0).toUpperCase()}
              </Text>
            </View>
          )}
        </View>
        <View style={styles.names}>
          <Eyebrow>{t("chat.meetExpert")}</Eyebrow>
          <Text style={[styles.name, { color: colors.textPrimary }]}>
            {persona.name}
          </Text>
          {persona.specialties.length > 0 ? (
            <Text style={[styles.specialties, { color: colors.textSecondary }]}>
              {persona.specialties.join(" \u00B7 ")}
            </Text>
          ) : null}
        </View>
      </View>
      {persona.handoffMessage ? (
        <Text style={[styles.handoff, { color: colors.textSecondary }]}>
          {persona.handoffMessage}
        </Text>
      ) : null}
    </View>
  );
}

const styles = StyleSheet.create({
  card: {
    alignSelf: "stretch",
    borderWidth: 1,
    borderRadius: radius.card,
    padding: space.lg,
    gap: space.md,
    marginBottom: space.lg,
  },
  header: { flexDirection: "row", alignItems: "center", gap: space.md },
  avatar: {
    width: AVATAR,
    height: AVATAR,
    borderRadius: AVATAR / 2,
    borderWidth: 2,
    overflow: "hidden",
  },
  fill: { width: "100%", height: "100%" },
  initial: { justifyContent: "center", alignItems: "center" },
  initialText: { fontFamily: fonts.display, fontSize: 20 },
  names: { flex: 1, gap: 2 },
  name: { fontFamily: fonts.displaySemibold, fontSize: 18 },
  specialties: { fontSize: 13 },
  handoff: { fontSize: 14, lineHeight: 21 },
});
