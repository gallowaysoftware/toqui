import {
  Camera,
  Hotel,
  MapPin,
  Plane,
  Ticket,
  Utensils,
} from "lucide-react-native";

const ICONS: [fragment: string, icon: typeof MapPin][] = [
  ["restaurant", Utensils],
  ["food", Utensils],
  ["dining", Utensils],
  ["activity", Ticket],
  ["attraction", Camera],
  ["sightseeing", Camera],
  ["hotel", Hotel],
  ["accommodation", Hotel],
  ["flight", Plane],
  ["transport", Plane],
];

/** The icon for an itinerary item's free-text type; a pin when nothing matches. */
export function itemIcon(type: string): typeof MapPin {
  const lower = type.toLowerCase();
  return ICONS.find(([fragment]) => lower.includes(fragment))?.[1] ?? MapPin;
}
