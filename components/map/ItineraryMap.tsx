/**
 * Itinerary map: the public entry point.
 *
 * The renderer is loaded lazily, and Metro picks it by platform:
 * `ItineraryMapNative.native.tsx` (MapLibre) on iOS and Android,
 * `ItineraryMapNative.web.tsx` (Leaflet over OpenStreetMap tiles) on the web.
 * Neither map library is evaluated until a trip with a place to show is
 * opened, and neither reaches the other platform's bundle.
 */

import { lazy, Suspense, useMemo } from "react";
import { View, StyleSheet, ActivityIndicator } from "react-native";
import { useTranslation } from "react-i18next";
import { Text } from "@/components/ui/Text";
import { useTheme } from "@/lib/theme";
import { getDayColor } from "./colors";
import type { Itinerary } from "@gen/toqui/v1/trip_pb";

const ItineraryMapNative = lazy(() => import("./ItineraryMapNative"));

interface MarkerData {
  id: string;
  coordinate: [number, number]; // [lng, lat]
  title: string;
  color: string;
  dayNumber: number;
}

/** The plan's items that have a position, coloured by day. A zero latitude or longitude counts as none. */
export function mapMarkers(itinerary: Itinerary): MarkerData[] {
  const markers: MarkerData[] = [];
  // The offline copy of a trip is not always in the shape the API gives.
  for (const day of itinerary.days ?? []) {
    const color = getDayColor(day.dayNumber);
    for (const item of day.items) {
      if (item.location && item.location.latitude !== 0 && item.location.longitude !== 0) {
        markers.push({
          id: item.id,
          coordinate: [item.location.longitude, item.location.latitude],
          title: item.title,
          color,
          dayNumber: day.dayNumber,
        });
      }
    }
  }
  return markers;
}

function computeBounds(markers: MarkerData[]): { sw: [number, number]; ne: [number, number] } | null {
  if (markers.length === 0) return null;
  let minLng = Infinity, maxLng = -Infinity, minLat = Infinity, maxLat = -Infinity;
  for (const m of markers) {
    minLng = Math.min(minLng, m.coordinate[0]);
    maxLng = Math.max(maxLng, m.coordinate[0]);
    minLat = Math.min(minLat, m.coordinate[1]);
    maxLat = Math.max(maxLat, m.coordinate[1]);
  }
  return { sw: [minLng, minLat], ne: [maxLng, maxLat] };
}

interface ItineraryMapProps {
  itinerary: Itinerary;
  height?: number;
}

export function ItineraryMap({ itinerary, height = 300 }: ItineraryMapProps) {
  const { colors } = useTheme();
  const { t } = useTranslation();
  const markers = useMemo(() => mapMarkers(itinerary), [itinerary]);
  const bounds = useMemo(() => computeBounds(markers), [markers]);

  if (markers.length === 0) {
    return (
      <View style={[styles.placeholder, { height, backgroundColor: colors.surfaceTertiary }]}>
        <Text style={[styles.placeholderText, { color: colors.textTertiary }]}>
          {t("tripPage.mapEmpty")}
        </Text>
      </View>
    );
  }

  // The fallback is the map's own size, so nothing shifts when the renderer arrives.
  return (
    <Suspense
      fallback={
        <View style={[styles.placeholder, { height, backgroundColor: colors.surfaceTertiary }]}>
          <ActivityIndicator color={colors.textTertiary} />
        </View>
      }
    >
      <ItineraryMapNative markers={markers} bounds={bounds} height={height} />
    </Suspense>
  );
}

const styles = StyleSheet.create({
  placeholder: {
    borderRadius: 12,
    justifyContent: "center",
    alignItems: "center",
  },
  placeholderText: { fontSize: 14 },
});
