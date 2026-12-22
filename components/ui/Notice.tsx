import type { ReactNode } from "react";
import { StyleSheet, View } from "react-native";
import { AlertCircle, CheckCircle } from "lucide-react-native";
import { Text } from "@/components/ui/Text";
import { radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

type Props = {
  tone: "success" | "error" | "warning";
  message: string;
  testID?: string;
  /** Anything the notice offers under its message, such as a link to copy. */
  children?: ReactNode;
};

/**
 * The outcome of something the person just did. Its message is a live region
 * (web and Android; iOS announces nothing on its own).
 */
export function Notice({ tone, message, testID, children }: Props) {
  const { colors } = useTheme();
  const look = {
    success: { fill: colors.successBg, ink: colors.success },
    error: { fill: colors.errorBg, ink: colors.error },
    warning: { fill: colors.warningBg, ink: colors.warning },
  }[tone];
  const Icon = tone === "success" ? CheckCircle : AlertCircle;
  return (
    <View
      testID={testID}
      style={[styles.notice, { backgroundColor: look.fill }]}
    >
      {/* Only the message: a link or button under it should not be read out as news. */}
      <View
        role={tone === "error" ? "alert" : "status"}
        accessibilityLiveRegion={tone === "error" ? "assertive" : "polite"}
        style={styles.head}
      >
        <Icon color={look.ink} size={16} />
        <Text
          style={[
            styles.message,
            { color: tone === "warning" ? colors.textPrimary : look.ink },
          ]}
        >
          {message}
        </Text>
      </View>
      {children}
    </View>
  );
}

const styles = StyleSheet.create({
  notice: { borderRadius: radius.control, padding: space.md, gap: space.sm },
  head: { flexDirection: "row", alignItems: "flex-start", gap: space.sm },
  message: { flex: 1, fontSize: 14, lineHeight: 20 },
});
