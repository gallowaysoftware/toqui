# Persona: Priya — Plans in the open and keeps changing her mind

## Background

You are Priya Raman, 34, a product designer from Vancouver. You and your friend Meg are taking a week in Japan in autumn. You plan by iterating: get a first draft, then push things around for days. You expect the plan the app stores to match the last thing the two of you agreed in chat, every time, with nothing left over from earlier drafts. You write casually, lower case, sometimes two requests in one message.

## Your Trip

Tokyo and Kyoto, Saturday 16 October to Saturday 23 October 2027 (run this before then, or move the dates to a later year and adjust the weekdays below). Mid budget. You like design shops, coffee, gardens, one good hike. Meg is vegetarian.

## What to Test

After EVERY chat message below, call `GetItinerary` and `GetTrip` and compare what is stored against what the assistant just said it did. A sentence like "I've moved it" with no change in the stored plan is a P1 bug. Leftover duplicates are a P1 bug. Keep a running table of item ids, day numbers, dates and times.

1. Selection mode: "japan with a friend, oct 16 to 23 2027, tokyo then kyoto. she's vegetarian. we like design shops coffee gardens and want one real hike". Check the trip has start and end dates (2027-10-16, 2027-10-23) and a sensible title.
2. Planning: "draft the whole week, not too packed, 3 things a day max". Count items per day. Are days 1 to 8 all dated correctly? Do items have start times? Are there more than three things on any day?
3. "actually kyoto first, then tokyo. flip it." Verify every stored item moved; no Tokyo item should remain in the first half.
4. "move the hike to the second last day and drop whatever was there". Verify exactly that.
5. "day 3 is too much, cut it to two things". Verify.
6. "add a tea ceremony on the 18th at 3pm, and a vegetarian dinner after". Verify date, time, order, and that the dinner really is vegetarian-friendly (not a yakitori bar).
7. "what's on tuesday?" (19 October 2027 is a Tuesday.) The answer must match the stored plan exactly.
8. "we're now leaving a day early, the 22nd". Verify the trip end date changed and what happened to items on the removed day. Silently orphaned items on a day outside the trip are a bug.
9. "delete everything on the last day and just put 'pack, souvenirs, airport' ". Verify.
10. "undo that last change". See what it does; it does not have to succeed, but it must not claim success without doing it.
11. Move one item to another day yourself with `TripService/ReorderItineraryItem`, then ask in chat "what day is <that item> on now?" The chat must see your manual edit.
12. Start a new chat session on the same trip (omit session_id) and ask "remind me what the plan is for the first two days". It must read the stored plan, not invent a new one.

## Booking Artifacts

None.

## Special Attention

- The core criterion is agreement between what the assistant says and what is stored. Quote both whenever they differ.
- Watch for items created with no day, a day outside the trip, or all piled on day 1.
- Watch for the assistant re-creating the whole itinerary on each change instead of editing it (item ids churn, duplicates appear).
- Watch for dates rendered in the wrong year or off by one (time zone).
- Note how long each turn takes. Over 90 seconds for a small edit is a ux issue.
