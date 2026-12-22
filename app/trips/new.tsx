import { useEffect, useMemo, useRef, useState } from "react";
import { ActivityIndicator, ScrollView, StyleSheet, View } from "react-native";
import { useLocalSearchParams, useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import { ArrowRight } from "lucide-react-native";
import { DatePicker } from "@/components/DatePicker";
import { SettingsSection } from "@/components/settings/SettingsSection";
import { Button } from "@/components/ui/Button";
import { Field } from "@/components/ui/Field";
import { Notice } from "@/components/ui/Notice";
import { Pill } from "@/components/ui/Pill";
import { Text } from "@/components/ui/Text";
import { getTemplateById } from "@/lib/data/tripTemplates";
import { fonts, READING_WIDTH, space } from "@/lib/design";
import { useCreateTrip } from "@/lib/hooks/useTrips";
import { useTheme } from "@/lib/theme";

// What the server takes.
const MAX_TITLE = 512;
const MAX_DESCRIPTION = 5000;

// A date field reports a half-typed year ("0002-05-20") as it goes, and takes
// years longer than the server does.
const whole = (date: string) => /^[1-9]\d{3}-\d{2}-\d{2}$/.test(date);

export default function NewTripScreen() {
  const { t } = useTranslation();
  const router = useRouter();
  const { colors } = useTheme();
  const { destination, template: templateId } = useLocalSearchParams<{
    // A parameter given twice arrives as a list.
    destination?: string | string[];
    template?: string;
  }>();
  // Cut by character, as the server counts, so the cut cannot split one.
  const carried = Array.from(
    (Array.isArray(destination) ? destination[0] : destination) ?? "",
  )
    .slice(0, MAX_TITLE)
    .join("");
  const createTrip = useCreateTrip();
  const template = useMemo(
    () => (templateId ? getTemplateById(templateId) : undefined),
    [templateId],
  );
  const prompt = template ? t(template.suggestedPromptKey) : undefined;

  const [title, setTitle] = useState(template ? t(template.titleKey) : carried);
  const [description, setDescription] = useState(
    template ? t(template.descriptionKey) : "",
  );
  const [startDate, setStartDate] = useState("");
  const [endDate, setEndDate] = useState("");
  // A template is made into a trip on arrival; the form is for when that fails.
  const [busy, setBusy] = useState(!!template);
  const [failed, setFailed] = useState(false);
  // Held from the first press until a failure: a second Enter, or a press while
  // the new trip's chat is opening, would make the trip twice.
  const creating = useRef(false);

  const unfinished =
    (!!startDate && !whole(startDate)) || (!!endDate && !whole(endDate));
  const reversed = whole(startDate) && whole(endDate) && endDate < startDate;
  const ready = !!title.trim() && !unfinished && !reversed && !busy;

  const create = async (trip: {
    title: string;
    description?: string;
    startDate?: string;
    endDate?: string;
  }) => {
    if (creating.current) return;
    creating.current = true;
    setBusy(true);
    setFailed(false);
    const made = await createTrip.mutateAsync(trip).catch(() => undefined);
    if (!made) {
      creating.current = false;
      setBusy(false);
      setFailed(true);
      return;
    }
    try {
      router.replace({
        pathname: `/trips/${made.id}/chat` as never,
        params: prompt ? { suggestedPrompt: prompt } : {},
      });
    } catch {
      // The trip exists, so the form stays held: offering another try would make a second one.
    }
  };

  useEffect(() => {
    if (template) void create({ title, description });
    // Once, on arrival.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const submit = () => {
    if (!ready) return;
    // Dates left empty are sent empty: an invented week would show on every
    // screen as if it had been chosen.
    void create({
      title: title.trim(),
      description: description.trim() || undefined,
      startDate: startDate || undefined,
      endDate: endDate || undefined,
    });
  };

  if (template && busy) {
    return (
      <View
        style={[styles.waiting, { backgroundColor: colors.surfaceSecondary }]}
        testID="new-trip-waiting"
      >
        <ActivityIndicator size="large" color={colors.accent} />
        <Text style={[styles.waitingText, { color: colors.textSecondary }]}>
          {t("tripCreate.submitting")}
        </Text>
      </View>
    );
  }

  return (
    <ScrollView
      style={{ backgroundColor: colors.surfaceSecondary }}
      contentContainerStyle={styles.content}
      keyboardShouldPersistTaps="handled"
      // The name takes the keyboard on arrival, which would cover the notes and the button on a phone.
      automaticallyAdjustKeyboardInsets
    >
      <View style={styles.column}>
        <SettingsSection
          title={t("tripCreate.heading")}
          description={t("tripCreate.lede")}
          testID="new-trip"
        >
          {template ? (
            <View style={styles.start}>
              <Pill tone="accent" label={t("templates.fromTemplate")} />
            </View>
          ) : null}

          <Field
            label={t("tripCreate.whereLabel")}
            placeholder={t("tripCreate.wherePlaceholder")}
            value={title}
            onChangeText={setTitle}
            maxLength={MAX_TITLE}
            editable={!busy}
            autoFocus
            returnKeyType="go"
            onSubmitEditing={submit}
            testID="new-trip-title"
          />

          <View style={styles.dates}>
            <View style={styles.date}>
              <DatePicker
                label={t("tripCreate.startDate")}
                value={startDate}
                onChange={setStartDate}
                placeholder="YYYY-MM-DD"
              />
            </View>
            <View style={styles.date}>
              <DatePicker
                label={t("tripCreate.endDate")}
                value={endDate}
                onChange={setEndDate}
                placeholder="YYYY-MM-DD"
              />
            </View>
          </View>
          {reversed ? (
            <Notice
              tone="error"
              message={t("tripCreate.dateRangeError")}
              testID="new-trip-date-error"
            />
          ) : (
            <Text style={[styles.hint, { color: colors.textSecondary }]}>
              {t(
                unfinished
                  ? "tripCreate.dateUnfinished"
                  : "tripCreate.datesHint",
              )}
            </Text>
          )}

          <Field
            label={t("tripCreate.descriptionLabel")}
            placeholder={t("tripCreate.descriptionPlaceholder")}
            value={description}
            onChangeText={setDescription}
            maxLength={MAX_DESCRIPTION}
            editable={!busy}
            multiline
            numberOfLines={3}
            style={styles.notes}
            testID="new-trip-description"
          />

          {failed ? (
            <Notice
              tone="error"
              message={t("tripCreate.createError")}
              testID="new-trip-error"
            />
          ) : null}

          <Button
            label={busy ? t("tripCreate.submitting") : t("tripCreate.submit")}
            icon={(color) => <ArrowRight color={color} size={16} />}
            onPress={submit}
            disabled={!ready}
            style={styles.start}
            testID="new-trip-create"
          />
        </SettingsSection>
      </View>
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  content: { padding: space.lg, paddingBottom: space.xxxl },
  column: { width: "100%", maxWidth: READING_WIDTH, gap: space.lg },
  start: { alignSelf: "flex-start" },
  // Side by side where each has room for a whole date, stacked on a narrow phone.
  dates: { flexDirection: "row", flexWrap: "wrap", gap: space.md },
  date: { flexGrow: 1, flexBasis: 160 },
  hint: { fontFamily: fonts.body, fontSize: 13, lineHeight: 18 },
  notes: { minHeight: 96, textAlignVertical: "top" },
  waiting: {
    flex: 1,
    alignItems: "center",
    justifyContent: "center",
    gap: space.md,
  },
  waitingText: { fontFamily: fonts.body, fontSize: 15 },
});
