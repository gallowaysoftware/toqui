import { StyleSheet, View } from "react-native";
import Svg, { Circle, Path, Text as SvgText } from "react-native-svg";
import { fonts } from "@/lib/design";
import { useTheme } from "@/lib/theme";

const WIDTH = 400;
const HEIGHT = 320;
const MARGIN = 56;
const MAX_STOPS = 6;

type Point = { x: number; y: number };

/** Stops spread left to right, alternating below and above the middle so the line reads as a journey. */
function routeArtPoints(count: number): Point[] {
  const step = count > 1 ? (WIDTH - 2 * MARGIN) / (count - 1) : 0;
  return Array.from({ length: count }, (_, i) => ({
    x: MARGIN + i * step,
    y: HEIGHT / 2 + (i % 2 === 0 ? 34 : -34),
  }));
}

function arc(from: Point, to: Point): string {
  const lift = Math.min(from.y, to.y) - 70;
  return `M${from.x} ${from.y} Q${(from.x + to.x) / 2} ${lift} ${to.x} ${to.y}`;
}

/** The trip's route drawn as hops between its stops. Decoration: the route strip beside it carries the words. */
export function RouteArt({ stops }: { stops: string[] }) {
  const { colors } = useTheme();
  const shown = stops.slice(0, MAX_STOPS);
  const points = routeArtPoints(shown.length);
  return (
    <View
      style={[styles.panel, { backgroundColor: colors.tealSoft }]}
      testID="route-art"
      aria-hidden
      importantForAccessibility="no-hide-descendants"
    >
      <Svg width="100%" height="100%" viewBox={`0 0 ${WIDTH} ${HEIGHT}`}>
        {points.slice(1).map((point, i) => (
          <Path
            key={`hop-${i}`}
            d={arc(points[i], point)}
            fill="none"
            stroke={colors.teal}
            strokeWidth={2}
            strokeLinecap="round"
            strokeDasharray="1 9"
          />
        ))}
        {points.map((point, i) => (
          <Circle
            key={`stop-${i}`}
            cx={point.x}
            cy={point.y}
            r={7}
            fill={i === 0 ? colors.accent : colors.teal}
            stroke={colors.tealSoft}
            strokeWidth={3}
          />
        ))}
        {points.map((point, i) => (
          <SvgText
            key={`code-${i}`}
            x={point.x}
            y={point.y + 30}
            textAnchor="middle"
            fontFamily={fonts.monoMedium}
            fontSize={15}
            fill={colors.textPrimary}
          >
            {shown[i]}
          </SvgText>
        ))}
      </Svg>
    </View>
  );
}

const styles = StyleSheet.create({
  panel: { flex: 1, minHeight: 240, justifyContent: "center" },
});
