import type { FlatList, ScrollView } from "react-native";

/**
 * Brings the newest message into view. The list's own scrollToEnd works from
 * row heights it has estimated, which on the web leaves a history that has
 * just arrived at the top; the scroll view under it measures the real content.
 */
export function scrollToLatest(list: FlatList | null, animated: boolean) {
  const scroller = list?.getScrollResponder() as ScrollView | null | undefined;
  scroller?.scrollToEnd({ animated });
}
