import { Pressable, StyleSheet, ScrollView } from "react-native";
import { Text } from "@/components/ui/Text";
import type { LucideIcon } from "lucide-react-native";
import { useTheme } from "@/lib/theme";

interface Suggestion {
  key: string;
  icon: LucideIcon;
  label: string;
}

interface SuggestionChipsProps {
  suggestions: Suggestion[];
  onSelect: (label: string) => void;
}

export function SuggestionChips({ suggestions, onSelect }: SuggestionChipsProps) {
  const { colors } = useTheme();

  const styles = StyleSheet.create({
    // A horizontal ScrollView grows along its parent's main axis by default,
    // which in a column stretches every chip to the parent's full height.
    scroll: { flexGrow: 0, alignSelf: "stretch" },
    row: { flexDirection: "row", gap: 8, paddingHorizontal: 16, flexGrow: 1, justifyContent: "center" },
    chip: {
      flexDirection: "row",
      alignItems: "center",
      gap: 6,
      backgroundColor: colors.surface,
      borderWidth: 1,
      borderColor: colors.accent,
      borderRadius: 20,
      paddingHorizontal: 14,
      paddingVertical: 8,
    },
    text: { fontSize: 13, color: colors.accent, fontWeight: "500" },
    chipFocused: {
      outlineWidth: 2,
      outlineColor: colors.accent,
      outlineStyle: "solid",
    },
  });

  return (
    <ScrollView
      horizontal
      showsHorizontalScrollIndicator={false}
      style={styles.scroll}
      contentContainerStyle={styles.row}
    >
      {suggestions.map(({ key, icon: Icon, label }) => (
        <Pressable
          key={key}
          style={styles.chip}
          onPress={() => onSelect(label)}
        >
          <Icon color={colors.accent} size={14} />
          <Text style={styles.text}>{label}</Text>
        </Pressable>
      ))}
    </ScrollView>
  );
}
