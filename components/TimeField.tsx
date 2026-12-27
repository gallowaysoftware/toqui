import { Platform, View } from "react-native";
import { Field } from "@/components/ui/Field";
import { Text } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

type Props = {
  label: string;
  value: string; // "HH:MM" or ""
  onChange: (time: string) => void;
  testID?: string;
};

const CLOCK = /^(\d{1,2}):?(\d{2})$/;

/** "9:05" or "0905" as "09:05"; null for what is no time of day. */
export function readClock(typed: string): string | null {
  const [, hour, minute] = CLOCK.exec(typed.trim()) ?? [];
  if (!hour || !minute || Number(hour) > 23 || Number(minute) > 59) return null;
  return `${hour.padStart(2, "0")}:${minute}`;
}

/** A time of day: the browser's own control on the web, typed on a phone. */
export function TimeField({ label, value, onChange, testID }: Props) {
  const { colors } = useTheme();
  if (Platform.OS !== "web") {
    return (
      <Field
        label={label}
        value={value}
        onChangeText={onChange}
        placeholder="14:30"
        keyboardType="numbers-and-punctuation"
        maxLength={5}
        testID={testID}
      />
    );
  }
  return (
    <View>
      <Text
        style={{
          fontFamily: fonts.bodySemibold,
          fontSize: 13,
          marginBottom: 6,
          color: colors.textPrimary,
        }}
      >
        {label}
      </Text>
      <input
        type="time"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        aria-label={label}
        data-testid={testID}
        style={{
          border: `1px solid ${colors.inputBorder}`,
          borderRadius: radius.control,
          padding: space.md,
          minHeight: 48,
          fontSize: 16,
          // As in DatePicker: fonts.body falls back to a name only react-native-web knows.
          fontFamily: "Inter_400Regular, system-ui, sans-serif",
          color: colors.textPrimary,
          backgroundColor: colors.inputBg,
          width: "100%",
          boxSizing: "border-box",
        }}
      />
    </View>
  );
}
