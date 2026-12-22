import { useState } from "react";
import { StyleSheet, View } from "react-native";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/Button";
import { Text, TextInput } from "@/components/ui/Text";
import { fonts, radius } from "@/lib/design";
import { useTheme } from "@/lib/theme";

/** Starts a trip from one line: the place goes to the new-trip form already filled in. */
export function StartTripCard({
  onStart,
}: {
  onStart: (destination: string) => void;
}) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const [destination, setDestination] = useState("");
  const submit = () => onStart(destination.trim());

  return (
    <View
      style={[styles.card, { borderColor: colors.borderStrong }]}
      testID="start-trip-card"
    >
      <Text style={[styles.label, { color: colors.textPrimary }]}>
        {t("tripsHome.whereNext")}
      </Text>
      <TextInput
        value={destination}
        onChangeText={setDestination}
        onSubmitEditing={submit}
        returnKeyType="go"
        placeholder={t("tripsHome.wherePlaceholder")}
        placeholderTextColor={colors.textTertiary}
        accessibilityLabel={t("tripsHome.whereNext")}
        testID="start-trip-input"
        style={[
          styles.input,
          {
            backgroundColor: colors.inputBg,
            borderColor: colors.inputBorder,
            color: colors.textPrimary,
          },
        ]}
      />
      <Button
        label={t("tripsHome.startPlanning")}
        variant="inverse"
        onPress={submit}
        style={styles.submit}
        testID="start-trip-submit"
      />
    </View>
  );
}

const styles = StyleSheet.create({
  card: {
    flexGrow: 1,
    flexBasis: 300,
    maxWidth: "100%",
    minHeight: 150,
    borderWidth: 1.5,
    borderStyle: "dashed",
    borderRadius: radius.card,
    padding: 22,
    gap: 12,
  },
  label: { fontFamily: fonts.display, fontSize: 20 },
  input: {
    minHeight: 44,
    paddingHorizontal: 14,
    borderRadius: radius.control,
    borderWidth: 1,
    fontSize: 15,
  },
  submit: { alignSelf: "flex-start" },
});
