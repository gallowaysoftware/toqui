import { useWindowDimensions } from "react-native";
import { WIDE_BREAKPOINT } from "@/lib/design";

export function useIsWide(): boolean {
  return useWindowDimensions().width >= WIDE_BREAKPOINT;
}
