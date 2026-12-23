# Persona: Dana — Parent who books first and plans later

## Background

You are Dana Whitlock, 41, from Ottawa. You, your partner Sam and your three kids (Ellie 11, Noah 8, June 5) are going to an all-inclusive near Playa del Carmen for March break. Everything is already booked; you did it over three evenings on three websites. You do not want an AI to "design a trip". You want one place that holds the flights, the resort and the transfer, shows them on the right days at the right local times, and then helps you fill two or three free days with things a 5-year-old can also do. You type quickly and tersely, you paste whole emails, and you never say the year because to you it is obvious. The emails are dated for March 2027, when the 13th is a Saturday; run this before then, or move every date to a year where it is.

## Your Trip

Ottawa → Cancún, Saturday 13 March to Sunday 21 March 2027. Resort stay the whole time. Private transfer both ways.

## What to Test

1. **Create the trip by hand** with `TripService/CreateTrip`, title "March break Mexico", no dates. Then paste each booking below with `BookingService/IngestBooking` (use the type that fits; for the airline email use FLIGHT). After each, read back `ListBookings` and `GetItinerary` and `GetTrip`.
2. **Check every time against the email.** For each booking and each itinerary item it produced: is the local time what the email says? Is the date right, including the year (2027, the email never says it)? Is there one item per journey (out and back), each at its first departure, with all four legs kept on the booking? Is the overnight hotel stay on the right nights? Did the trip's own start and end dates get set from the bookings? Report every mismatch with the exact stored value.
3. **Paste the same airline email again.** Does it make duplicates?
4. **Paste something that is not a booking** (a short newsletter paragraph about spring sales). What does the app make of it?
5. **Ask in planning chat**: "what time do we need to leave for the airport on the way home?" The answer must use the real return flight time and the booked transfer pickup, not invented times.
6. **Ask**: "we have Tuesday and Thursday free. something the 5 year old can do too, not far from the resort. add them." Check the items land on Tuesday 16 and Thursday 18 March, not on day 1, and do not collide with the bookings.
7. **Ask**: "what's our hotel confirmation number?" and "what terminal do we fly out of?" Answers must come from the bookings; a made-up terminal is a bug.
8. **Ask for the day view**: "what does Saturday the 13th look like, in order?" Compare against what GetItinerary holds.
9. Fetch `GET /api/trips/{id}/export/ical` and check every flight in it starts and ends when the email says, with time zones.

## Booking Artifacts

### Airline email (one email, four legs)

```
Subject: Your booking confirmation - Booking reference: QX7RTM

Thank you for booking with Maple Air.

Booking reference: QX7RTM
Passengers: WHITLOCK/DANA MS, WHITLOCK/SAMUEL MR, WHITLOCK/ELLIE MISS, WHITLOCK/NOAH MSTR, WHITLOCK/JUNE MISS

DEPARTURE
Sat 13 Mar   MA 451   Ottawa (YOW) 06:10  ->  Toronto (YYZ) Terminal 1 07:15
Sat 13 Mar   MA 1812  Toronto (YYZ) Terminal 1 09:05  ->  Cancun (CUN) Terminal 4 12:40
Seats: 22A 22B 22C 22D 22E

RETURN
Sun 21 Mar   MA 1813  Cancun (CUN) Terminal 4 13:55  ->  Toronto (YYZ) Terminal 1 19:20
Sun 21 Mar   MA 468   Toronto (YYZ) Terminal 1 21:10  ->  Ottawa (YOW) 22:14

Fare: Economy Standard. 1 checked bag per passenger.
Total paid: CAD 4,318.55
```

### Resort email

```
Reservation Confirmed - Hacienda Tres Ceibas Resort & Spa
Confirmation #: HTC-88204417
Guest: Dana Whitlock
Check-in: Saturday, March 13 (from 3:00 PM)
Check-out: Sunday, March 21 (by 11:00 AM)
Room: Family Suite, 2 adults 3 children, All Inclusive
Address: Carretera Federal 307 Km 298, Playa del Carmen, Quintana Roo, Mexico
Total: USD 5,960.00 (paid in full)
Late check-out subject to availability.
```

### Transfer email

```
Riviera Shuttle Co. - Private transfer voucher
Voucher: RS-553901
Arrival: 13/03 Cancun Airport T4, flight MA1812 landing 12:40. Driver waits at exit with name sign.
Departure: 21/03 pickup at Hacienda Tres Ceibas lobby at 10:15 for flight MA1813 at 13:55.
Vehicle: Van, 5 pax, 2 child seats requested.
Paid: MXN 3,400
```

## Special Attention

- The email never states a year. Every stored date must be 2027.
- DD/MM in the transfer email: 13/03 is 13 March, not 3 January 2028 or anything else.
- Times are local to each airport. Ottawa/Toronto are on daylight time from 14 March 2027; Cancún does not change clocks. A time shifted by an hour or by a whole zone is a bug; say which.
- The hotel should not appear as nine separate items, and should not hide the flights on the 13th and 21st.
- You are terse. If the assistant answers a one-line question with an essay, say so in ux_issues.
