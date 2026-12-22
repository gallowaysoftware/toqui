import {
  Car,
  Hotel,
  MoreHorizontal,
  Plane,
  Ticket,
  Train,
  Utensils,
} from "lucide-react-native";
import { BookingType } from "@gen/toqui/v1/booking_pb";

type Kind = { labelKey: string; Icon: typeof Plane };

const OTHER: Kind = { labelKey: "bookings.typeOther", Icon: MoreHorizontal };
const KINDS: Partial<Record<BookingType, Kind>> = {
  [BookingType.FLIGHT]: { labelKey: "bookings.typeFlight", Icon: Plane },
  [BookingType.HOTEL]: { labelKey: "bookings.typeHotel", Icon: Hotel },
  [BookingType.CAR_RENTAL]: { labelKey: "bookings.typeCarRental", Icon: Car },
  [BookingType.TRAIN]: { labelKey: "bookings.typeTrain", Icon: Train },
  [BookingType.ACTIVITY]: { labelKey: "bookings.typeActivity", Icon: Ticket },
  [BookingType.RESTAURANT]: {
    labelKey: "bookings.typeRestaurant",
    Icon: Utensils,
  },
  [BookingType.TOUR]: { labelKey: "bookings.typeTour", Icon: Ticket },
};

/** The name and icon for a kind of booking; "Other" for one the app does not know. */
export function bookingKind(type: BookingType): Kind {
  return KINDS[type] ?? OTHER;
}
