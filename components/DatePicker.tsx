import { View, Pressable, StyleSheet, Platform } from "react-native";
import { Text } from "@/components/ui/Text";
import { useState } from "react";
import { useTheme } from "@/lib/theme";
import { fonts, radius, space } from "@/lib/design";

interface DatePickerProps {
  value: string; // "YYYY-MM-DD" or ""
  onChange: (date: string) => void; // "YYYY-MM-DD" or ""
  placeholder?: string;
  label?: string;
}

function formatDateToString(date: Date): string {
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, "0");
  const d = String(date.getDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

function parseDateString(value: string): Date | undefined {
  if (!value) return undefined;
  const [y, m, d] = value.split("-").map(Number);
  if (!y || !m || !d) return undefined;
  return new Date(y, m - 1, d);
}

function WebDatePicker({ value, onChange, placeholder, label }: DatePickerProps) {
  const { colors } = useTheme();
  return (
    <View>
      {label ? <Text style={[styles.label, { color: colors.textPrimary }]}>{label}</Text> : null}
      <input
        type="date"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        aria-label={label}
        style={{
          borderWidth: 1,
          borderColor: colors.inputBorder,
          borderStyle: "solid",
          borderRadius: radius.control,
          padding: space.md,
          minHeight: 48,
          fontSize: 16,
          // Not fonts.body: its "System" fallback only means something to react-native-web's own styles.
          fontFamily: "Inter_400Regular, system-ui, sans-serif",
          color: colors.textPrimary,
          backgroundColor: colors.inputBg,
          width: "100%",
          boxSizing: "border-box" as const,
        }}
      />
    </View>
  );
}

function NativeDatePicker({ value, onChange, placeholder, label }: DatePickerProps) {
  const { colors } = useTheme();
  const [showPicker, setShowPicker] = useState(false);

  const displayText = value || placeholder || "Select date";

  return (
    <View>
      {label ? <Text style={[styles.label, { color: colors.textPrimary }]}>{label}</Text> : null}
      <Pressable
        style={[styles.nativeInput, { backgroundColor: colors.inputBg, borderColor: colors.inputBorder }]}
        onPress={() => setShowPicker(true)}
        accessibilityRole="button"
        accessibilityLabel={label ? `${label}: ${displayText}` : displayText}
      >
        <Text style={[styles.nativeInputText, { color: value ? colors.textPrimary : colors.textTertiary }]}>
          {displayText}
        </Text>
      </Pressable>
      {showPicker && (
        <NativeDateTimePickerModal
          value={value}
          onChange={(date) => {
            onChange(date);
            setShowPicker(false);
          }}
          onDismiss={() => setShowPicker(false)}
        />
      )}
    </View>
  );
}

function NativeDateTimePickerModal({
  value,
  onChange,
  onDismiss,
}: {
  value: string;
  onChange: (date: string) => void;
  onDismiss: () => void;
}) {
  // eslint-disable-next-line @typescript-eslint/no-var-requires
  const DateTimePicker = require("@react-native-community/datetimepicker").default;

  return (
    <DateTimePicker
      value={parseDateString(value) ?? new Date()}
      mode="date"
      display="default"
      onChange={(_event: unknown, selectedDate?: Date) => {
        if (selectedDate) {
          onChange(formatDateToString(selectedDate));
        } else {
          onDismiss();
        }
      }}
    />
  );
}

export function DatePicker(props: DatePickerProps) {
  if (Platform.OS === "web") {
    return <WebDatePicker {...props} />;
  }
  return <NativeDatePicker {...props} />;
}

const styles = StyleSheet.create({
  label: {
    fontFamily: fonts.bodySemibold,
    fontSize: 13,
    marginBottom: 6,
  },
  nativeInput: {
    minHeight: 48,
    justifyContent: "center",
    borderWidth: 1,
    borderRadius: radius.control,
    padding: space.md,
  },
  nativeInputText: {
    fontSize: 16,
  },
});
