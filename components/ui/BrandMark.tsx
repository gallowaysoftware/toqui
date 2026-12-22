import { StyleSheet, View } from "react-native";
import Svg, { Circle, Path } from "react-native-svg";
import { Text } from "@/components/ui/Text";
import { fonts } from "@/lib/design";

// The mark keeps its own colour in both themes; only the arrow follows what is behind it.
const MARK_FILL = "#ff7a5c";

type Props = {
  /** The wordmark's colour. */
  color: string;
  /** What the mark sits on, which the arrow is cut out in. */
  backdrop: string;
};

export function BrandMark({ color, backdrop }: Props) {
  return (
    <View style={styles.brand}>
      <Svg width={22} height={22} viewBox="0 0 24 24" aria-hidden>
        <Circle cx={12} cy={12} r={11} fill={MARK_FILL} />
        <Path
          d="M7 17 17 7M17 7h-6M17 7v6"
          fill="none"
          stroke={backdrop}
          strokeWidth={2.4}
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </Svg>
      <Text style={[styles.wordmark, { color }]}>toqui</Text>
    </View>
  );
}

const styles = StyleSheet.create({
  brand: { flexDirection: "row", alignItems: "center", gap: 10 },
  wordmark: { fontFamily: fonts.display, fontSize: 24, letterSpacing: -0.5 },
});
