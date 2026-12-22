import { useEffect, useRef } from "react";
import { Platform, Pressable, StyleSheet, View } from "react-native";
import { Text } from "@/components/ui/Text";
import { fonts, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

export type SectionTab<Key extends string> = {
  key: Key;
  label: string;
  count?: number;
};

/**
 * A row of tabs that swap what one part of a screen shows; the screen keeps
 * which one is open. On the web the arrows, Home and End move between tabs
 * and open the one they land on, and only the open tab is a Tab stop.
 */
export function SectionTabs<Key extends string>({
  label,
  tabs,
  active,
  onChange,
}: {
  label: string;
  tabs: SectionTab<Key>[];
  active: Key;
  onChange: (key: Key) => void;
}) {
  const { colors } = useTheme();
  const tabRefs = useRef(new Map<Key, View | null>());

  // Focus follows the open tab, whether the arrows moved it or something
  // elsewhere on the screen did; that control may be gone by now.
  const opened = useRef(active);
  useEffect(() => {
    if (opened.current === active) return;
    opened.current = active;
    if (Platform.OS === "web") tabRefs.current.get(active)?.focus();
  }, [active]);

  const onKeyDown = (event: {
    key: string;
    altKey: boolean;
    ctrlKey: boolean;
    metaKey: boolean;
    preventDefault: () => void;
  }) => {
    // Alt+Left and its like belong to the browser.
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    const at = tabs.findIndex((tab) => tab.key === active);
    const last = tabs.length - 1;
    const to = {
      ArrowRight: at === last ? 0 : at + 1,
      ArrowLeft: at === 0 ? last : at - 1,
      Home: 0,
      End: last,
    }[event.key];
    // Space on a tab would otherwise scroll the page.
    if (to === undefined && event.key !== " ") return;
    event.preventDefault();
    if (to !== undefined && tabs[to]) onChange(tabs[to].key);
  };
  // Web only. `onKeyDown` is not in React Native's Pressable props, and a
  // `tabIndex` of -1 there makes the view unfocusable, which on Android also
  // takes away its click from a keyboard or a screen reader.
  const webKeys = (selected: boolean) =>
    Platform.OS === "web"
      ? ({ onKeyDown, tabIndex: selected ? 0 : -1 } as object)
      : null;

  return (
    <View
      role="tablist"
      aria-label={label}
      style={[styles.row, { borderBottomColor: colors.border }]}
    >
      {tabs.map((tab) => {
        const selected = tab.key === active;
        return (
          <Pressable
            key={tab.key}
            ref={(node) => {
              tabRefs.current.set(tab.key, node);
            }}
            role="tab"
            aria-selected={selected}
            // Read from the content, the label and count run together as "Bookings5".
            aria-label={
              tab.count === undefined ? undefined : `${tab.label}, ${tab.count}`
            }
            onPress={() => onChange(tab.key)}
            style={[
              styles.tab,
              { borderBottomColor: selected ? colors.accent : "transparent" },
            ]}
            testID={`tab-${tab.key}`}
            {...webKeys(selected)}
          >
            <Text
              style={[
                styles.label,
                selected && styles.labelSelected,
                { color: selected ? colors.textPrimary : colors.textSecondary },
              ]}
            >
              {tab.label}
            </Text>
            {tab.count === undefined ? null : (
              <Text style={[styles.count, { color: colors.textSecondary }]}>
                {tab.count}
              </Text>
            )}
          </Pressable>
        );
      })}
    </View>
  );
}

const styles = StyleSheet.create({
  row: {
    flexDirection: "row",
    flexWrap: "wrap",
    gap: space.xs,
    borderBottomWidth: 1,
  },
  tab: {
    minHeight: 44,
    flexDirection: "row",
    alignItems: "center",
    gap: space.sm,
    paddingHorizontal: 14,
    borderBottomWidth: 2,
    // Sits on the row's own rule so the selected tab's line replaces it.
    marginBottom: -1,
  },
  label: { fontFamily: fonts.body, fontSize: 15 },
  labelSelected: { fontFamily: fonts.bodySemibold },
  count: { fontFamily: fonts.mono, fontSize: 12 },
});
