import type { ReactNode } from "react";
import {
  KeyboardAvoidingView,
  Platform,
  Pressable,
  ScrollView,
  StyleSheet,
  View,
} from "react-native";
import { Link } from "expo-router";
import { useTranslation } from "react-i18next";
import { BrandMark } from "@/components/ui/BrandMark";
import { Eyebrow } from "@/components/ui/Eyebrow";
import { Text } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { useIsWide } from "@/lib/hooks/useIsWide";
import { useTheme } from "@/lib/theme";

type Props = {
  title: string;
  subtitle?: string;
  titleTestID?: string;
  /**
   * Makes the panel's name a link to the landing page. For the screens reached
   * from it; the first-run screens are sent straight back, so there it would loop.
   */
  homeLink?: boolean;
  children: ReactNode;
};

/**
 * The frame of a signed-out screen: the form in a narrow column, and on a wide
 * screen a dark panel beside it that carries the name, since there is no rail yet.
 */
export function AuthShell({
  title,
  subtitle,
  titleTestID,
  homeLink = false,
  children,
}: Props) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const wide = useIsWide();
  const mark = <BrandMark color={colors.railText} backdrop={colors.rail} />;

  return (
    <KeyboardAvoidingView
      style={[styles.screen, { backgroundColor: colors.surfaceSecondary }]}
      behavior={Platform.OS === "ios" ? "padding" : undefined}
    >
      {wide ? (
        <View
          style={[styles.panel, { backgroundColor: colors.rail }]}
          testID="auth-panel"
        >
          {homeLink ? (
            // With the header gone on a wide screen, the name is the way back.
            <Link href="/" dismissTo asChild>
              <Pressable
                accessibilityRole="link"
                accessibilityLabel={t("auth.shell.home")}
                style={styles.home}
              >
                {mark}
              </Pressable>
            </Link>
          ) : (
            mark
          )}
          <View style={styles.pitch}>
            <Eyebrow style={{ color: colors.railMuted }}>
              {t("auth.shell.eyebrow")}
            </Eyebrow>
            <Text style={[styles.pitchLine, { color: colors.railText }]}>
              {t("auth.shell.pitch")}
            </Text>
          </View>
        </View>
      ) : null}
      <ScrollView
        style={styles.scroller}
        contentContainerStyle={styles.scroll}
        keyboardShouldPersistTaps="handled"
      >
        <View style={styles.column}>
          {wide ? null : (
            <View style={styles.brand}>
              <BrandMark
                color={colors.textPrimary}
                backdrop={colors.surfaceSecondary}
              />
            </View>
          )}
          <Text
            accessibilityRole="header"
            style={[styles.title, { color: colors.textPrimary }]}
            testID={titleTestID}
          >
            {title}
          </Text>
          {subtitle ? (
            <Text style={[styles.subtitle, { color: colors.textSecondary }]}>
              {subtitle}
            </Text>
          ) : null}
          <View style={styles.body}>{children}</View>
        </View>
      </ScrollView>
    </KeyboardAvoidingView>
  );
}

/** What went wrong, in a box that is announced when it appears. */
export function AuthError({
  message,
  testID,
}: {
  message: string | null;
  testID?: string;
}) {
  const { colors } = useTheme();
  if (!message) return null;
  return (
    <View
      style={[
        styles.error,
        { backgroundColor: colors.errorBg, borderColor: colors.error },
      ]}
    >
      <Text
        style={[styles.errorText, { color: colors.error }]}
        testID={testID}
        accessibilityLiveRegion="assertive"
      >
        {message}
      </Text>
    </View>
  );
}

/** A rule with a few words in it, between two ways of doing the same thing. */
export function AuthDivider({ label }: { label: string }) {
  const { colors } = useTheme();
  return (
    <View style={styles.divider}>
      <View style={[styles.rule, { backgroundColor: colors.border }]} />
      <Eyebrow>{label}</Eyebrow>
      <View style={[styles.rule, { backgroundColor: colors.border }]} />
    </View>
  );
}

/** The line under a form that leads to the other one: "No account? Create one". */
export function AuthSwitch({
  prompt,
  children,
}: {
  prompt: string;
  children: ReactNode;
}) {
  const { colors } = useTheme();
  return (
    <View style={styles.switchRow}>
      <Text style={[styles.switchText, { color: colors.textSecondary }]}>
        {prompt}
      </Text>
      {children}
    </View>
  );
}

const styles = StyleSheet.create({
  screen: { flex: 1, flexDirection: "row" },
  panel: {
    width: "42%",
    maxWidth: 560,
    padding: space.xxxl,
    justifyContent: "space-between",
  },
  home: { alignSelf: "flex-start", minHeight: 44, justifyContent: "center" },
  pitch: { gap: space.md },
  pitchLine: {
    fontFamily: fonts.display,
    fontSize: 40,
    lineHeight: 44,
    letterSpacing: -1,
  },
  scroller: { flex: 1 },
  scroll: {
    flexGrow: 1,
    justifyContent: "center",
    alignItems: "center",
    padding: space.xl,
  },
  column: { width: "100%", maxWidth: 400 },
  brand: { marginBottom: space.xxl },
  title: {
    fontFamily: fonts.display,
    fontSize: 32,
    lineHeight: 36,
    letterSpacing: -0.6,
  },
  subtitle: { fontSize: 15, lineHeight: 22, marginTop: space.sm },
  body: { marginTop: space.xl, gap: space.lg },
  error: {
    borderWidth: 1,
    borderRadius: radius.control,
    paddingHorizontal: space.md,
    paddingVertical: 10,
  },
  errorText: { fontSize: 14, lineHeight: 20 },
  divider: { flexDirection: "row", alignItems: "center", gap: space.md },
  rule: { flex: 1, height: 1 },
  switchRow: {
    flexDirection: "row",
    flexWrap: "wrap",
    justifyContent: "center",
    alignItems: "center",
    gap: 6,
    marginTop: space.sm,
  },
  switchText: { fontSize: 14 },
});
