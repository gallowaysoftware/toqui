import { Platform } from "react-native";
import { FontDisplay, useFonts } from "expo-font";
// One face per import: a package's root index requires every weight it ships,
// and Metro would bundle them all.
import { Inter_400Regular } from "@expo-google-fonts/inter/400Regular";
import { Inter_400Regular_Italic } from "@expo-google-fonts/inter/400Regular_Italic";
import { Inter_500Medium } from "@expo-google-fonts/inter/500Medium";
import { Inter_600SemiBold } from "@expo-google-fonts/inter/600SemiBold";
import { Inter_700Bold } from "@expo-google-fonts/inter/700Bold";
import { SpaceGrotesk_600SemiBold } from "@expo-google-fonts/space-grotesk/600SemiBold";
import { SpaceGrotesk_700Bold } from "@expo-google-fonts/space-grotesk/700Bold";
import { IBMPlexMono_400Regular } from "@expo-google-fonts/ibm-plex-mono/400Regular";
import { IBMPlexMono_500Medium } from "@expo-google-fonts/ibm-plex-mono/500Medium";

export const FACES = {
  Inter_400Regular,
  Inter_400Regular_Italic,
  Inter_500Medium,
  Inter_600SemiBold,
  Inter_700Bold,
  SpaceGrotesk_600SemiBold,
  SpaceGrotesk_700Bold,
  IBMPlexMono_400Regular,
  IBMPlexMono_500Medium,
};

const SOURCES = Object.fromEntries(
  Object.entries(FACES).map(([name, uri]) => [
    name,
    { uri, display: FontDisplay.SWAP },
  ]),
);

/**
 * True once the app can draw. On native the fonts ship in the bundle, so waiting
 * for them avoids a flash of the system face. On the web they are a download, so
 * the page draws at once in the fallback and swaps when they arrive. A font that
 * fails to load never holds the app back.
 */
export function useAppFonts(): boolean {
  const [loaded, error] = useFonts(SOURCES);
  return loaded || !!error || Platform.OS === "web";
}
