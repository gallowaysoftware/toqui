import { useEffect, useRef } from "react";
import { StyleSheet, View } from "react-native";
import L from "leaflet";
import "leaflet/dist/leaflet.css";
import { radius } from "@/lib/design";
import { useTranslation } from "react-i18next";
import { useTheme } from "@/lib/theme";

interface ItineraryMapWebProps {
  markers: {
    id: string;
    coordinate: [lng: number, lat: number];
    title: string;
    color: string;
  }[];
  bounds: { sw: [number, number]; ne: [number, number] } | null;
  height: number;
}

// OpenStreetMap's own tile server. Its usage policy asks for visible
// attribution and no bulk fetching; a busy public deployment should move to a
// tile provider of its own.
const TILES = "https://tile.openstreetmap.org/{z}/{x}/{y}.png";
const ATTRIBUTION =
  '&copy; <a href="https://www.openstreetmap.org/copyright" target="_blank" rel="noopener noreferrer">OpenStreetMap</a> contributors';
// OpenStreetMap serves no dark tiles; inverting the light ones and turning the
// hues back round keeps water blue and parks green on a dark ground.
const DARK_TILES =
  "invert(1) hue-rotate(180deg) brightness(0.95) contrast(0.9)";

/**
 * The web map: Leaflet over OpenStreetMap tiles. Metro resolves the parent's
 * lazy `./ItineraryMapNative` import to this file on web, so Leaflet's code
 * stays out of the main bundle and MapLibre out of the web one.
 */
export default function ItineraryMapWeb({
  markers,
  bounds,
  height,
}: ItineraryMapWebProps) {
  const { t } = useTranslation();
  const { colors, isDark } = useTheme();
  const host = useRef<HTMLDivElement>(null);
  const mapRef = useRef<L.Map | null>(null);
  const dotsRef = useRef<L.FeatureGroup | null>(null);

  useEffect(() => {
    const element = host.current;
    if (!element) return;
    const map = L.map(element, {
      // The page scrolls under the pointer, and under one finger on a phone:
      // zooming takes the buttons or a pinch, panning a phone's map two fingers.
      scrollWheelZoom: false,
      dragging: !L.Browser.mobile,
    });
    // Its "Leaflet" link opens in this tab, which would leave the app.
    map.attributionControl.setPrefix(false);
    L.tileLayer(TILES, { attribution: ATTRIBUTION, maxZoom: 19 }).addTo(map);
    const dots = L.featureGroup().addTo(map);
    for (const marker of markers) {
      // Leaflet reads a string tooltip as HTML, and titles come from emails and the model.
      const label = document.createElement("span");
      label.textContent = marker.title;
      L.circleMarker([marker.coordinate[1], marker.coordinate[0]], {
        radius: 8,
        weight: 2,
        fillColor: marker.color,
        fillOpacity: 1,
      })
        .bindTooltip(label)
        .addTo(dots);
    }
    const sized = () => map.getSize().x > 0 && map.getSize().y > 0;
    const frame = () => {
      if (!bounds) return;
      map.fitBounds(
        [
          [bounds.sw[1], bounds.sw[0]],
          [bounds.ne[1], bounds.ne[0]],
        ],
        { padding: [32, 32], maxZoom: 14 },
      );
    };
    frame();
    // A map first drawn with no size was framed on nothing; it is framed again once it has one.
    let framedBlind = !sized();
    // Leaflet re-measures only when the window resizes; its column can change width without that.
    const resized =
      typeof ResizeObserver === "undefined"
        ? null
        : new ResizeObserver(() => {
            map.invalidateSize();
            if (framedBlind && sized()) {
              framedBlind = false;
              frame();
            }
          });
    resized?.observe(element);
    mapRef.current = map;
    dotsRef.current = dots;
    return () => {
      resized?.disconnect();
      mapRef.current = null;
      dotsRef.current = null;
      map.remove();
    };
  }, [markers, bounds]);

  // Apart from the map's own effect so that changing theme keeps where the user has moved to.
  const ground = colors.surfaceTertiary;
  const ring = colors.surface;
  useEffect(() => {
    const map = mapRef.current;
    if (!map) return;
    const filter = isDark ? DARK_TILES : "";
    const container = map.getContainer();
    container.style.background = ground;
    map.getPane("tilePane")!.style.filter = filter;
    const controls = container.querySelector<HTMLElement>(
      ".leaflet-control-container",
    );
    if (controls) controls.style.filter = filter;
    dotsRef.current?.setStyle({ color: ring });
  }, [isDark, ground, ring, markers, bounds]);

  return (
    <View style={[styles.frame, { height, borderColor: colors.border }]}>
      <div
        ref={host}
        role="group"
        aria-label={t("tripPage.mapLabel", { count: markers.length })}
        style={{ height: "100%", width: "100%" }}
      />
    </View>
  );
}

const styles = StyleSheet.create({
  frame: { borderWidth: 1, borderRadius: radius.card, overflow: "hidden" },
});
