import { View, StyleSheet } from "react-native";
import type { LucideIcon } from "lucide-react-native";
import { Chip } from "@/components/ui/Chip";
import { space } from "@/lib/design";

interface Suggestion {
  key: string;
  icon: LucideIcon;
  label: string;
}

interface SuggestionChipsProps {
  suggestions: Suggestion[];
  onSelect: (label: string) => void;
}

export function SuggestionChips({
  suggestions,
  onSelect,
}: SuggestionChipsProps) {
  return (
    <View style={styles.row}>
      {suggestions.map(({ key, icon: Icon, label }) => (
        <Chip
          key={key}
          label={label}
          onPress={() => onSelect(label)}
          icon={(color) => <Icon color={color} size={16} />}
        />
      ))}
    </View>
  );
}

const styles = StyleSheet.create({
  row: { flexDirection: "row", flexWrap: "wrap", gap: space.sm },
});
