import type { ReactNode } from "react";
import {
  Pressable,
  StyleSheet,
  View,
  type StyleProp,
  type ViewStyle,
} from "react-native";

/** A row that opens something, or only a row: a disabled Pressable would be read out as unavailable. */
export function MaybeLink({
  onOpen,
  style,
  testID,
  children,
}: {
  onOpen?: () => void;
  style: StyleProp<ViewStyle>;
  testID?: string;
  children: ReactNode;
}) {
  if (!onOpen) return <View style={style}>{children}</View>;
  return (
    <Pressable
      onPress={onOpen}
      accessibilityRole="link"
      style={({ pressed }) => [style, pressed && styles.pressed]}
      testID={testID}
    >
      {children}
    </Pressable>
  );
}

const styles = StyleSheet.create({ pressed: { opacity: 0.7 } });
