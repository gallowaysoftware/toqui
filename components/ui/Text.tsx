import {
  createContext,
  useContext,
  type ComponentProps,
  type Ref,
} from "react";
import {
  Text as RNText,
  TextInput as RNTextInput,
  type StyleProp,
  type TextStyle,
} from "react-native";
import { fonts } from "@/lib/design";

// Each weight is its own font file, so a weight has to pick a family: asking a
// single-weight face for bold makes the platform smear a synthetic one.
const BODY_FAMILY: Record<string, string> = {
  "500": fonts.bodyMedium,
  "600": fonts.bodySemibold,
  "700": fonts.bodyBold,
  "800": fonts.bodyBold,
  "900": fonts.bodyBold,
  bold: fonts.bodyBold,
};

const SYSTEM_MONO = new Set(["monospace", "Menlo", "Courier", "Courier New"]);

const InheritedFamily = createContext<string | null>(null);

function flatten(style: StyleProp<TextStyle>): TextStyle {
  if (!style) return {};
  if (Array.isArray(style)) {
    return Object.assign({}, ...(style as StyleProp<TextStyle>[]).map(flatten));
  }
  return typeof style === "object" ? (style as TextStyle) : {};
}

/** The family for a style, or null when the style leaves the choice to its parent. */
export function fontFamilyFor(style: StyleProp<TextStyle>): string | null {
  const { fontFamily, fontWeight, fontStyle } = flatten(style);
  if (fontFamily) {
    if (!SYSTEM_MONO.has(fontFamily)) return fontFamily;
    return fontWeight != null && BODY_FAMILY[String(fontWeight)]
      ? fonts.monoMedium
      : fonts.mono;
  }
  // One italic is loaded, so a style asking for bold italic draws italic.
  if (fontStyle === "italic") return fonts.bodyItalic;
  if (fontWeight == null) return null;
  return BODY_FAMILY[String(fontWeight)] ?? fonts.body;
}

const LOADED_FAMILIES = new Set<string>(Object.values(fonts));

// A loaded file already is its weight and slant. Asked for either again, the web
// would synthesize it on top and Android would swap in the system font.
function faceOverride(family: string): TextStyle {
  return LOADED_FAMILIES.has(family)
    ? { fontFamily: family, fontWeight: "normal", fontStyle: "normal" }
    : { fontFamily: family };
}

export function Text({ style, ...rest }: ComponentProps<typeof RNText>) {
  const inherited = useContext(InheritedFamily);
  const own = fontFamilyFor(style);
  const family = own ?? inherited ?? fonts.body;
  // Nested text with no face of its own inherits its parent's natively.
  const override = own || !inherited ? faceOverride(family) : null;
  return (
    <InheritedFamily.Provider value={family}>
      <RNText {...rest} style={[style, override]} />
    </InheritedFamily.Provider>
  );
}

export function TextInput({
  style,
  ...rest
}: ComponentProps<typeof RNTextInput> & { ref?: Ref<RNTextInput> }) {
  return (
    <RNTextInput
      {...rest}
      style={[style, faceOverride(fontFamilyFor(style) ?? fonts.body)]}
    />
  );
}
