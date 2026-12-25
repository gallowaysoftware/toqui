-- When a planned item is, as a clock reads at the place: it has no date and
-- no zone, so moving the item or the trip leaves it alone. An end before the
-- start is past midnight. An item that stands for a booking has neither: its
-- times are the instants in start_time and end_time.
ALTER TABLE itinerary_items ADD COLUMN local_start_time TIME;
ALTER TABLE itinerary_items ADD COLUMN local_end_time TIME;
