package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// The day the export is made; no event may land on it.
var icsNow = time.Date(2026, 12, 23, 15, 30, 0, 0, time.UTC)

// exportedEvents generates the calendar, checks every VEVENT against what
// RFC 5545 requires of one, and returns the events by SUMMARY.
func exportedEvents(t *testing.T, trip *dbgen.Trip, items []dbgen.ItineraryItem, bookings []dbgen.Booking) map[string]map[string]string {
	t.Helper()
	ics := GenerateICS(trip, items, bookings, icsNow)
	unfolded := strings.ReplaceAll(ics, "\r\n ", "")

	events := map[string]map[string]string{}
	uids := map[string]bool{}
	var ev map[string]string
	for _, line := range strings.Split(unfolded, "\r\n") {
		switch {
		case line == "BEGIN:VEVENT":
			ev = map[string]string{}
		case line == "END:VEVENT":
			checkEventShape(t, ev)
			if uids[ev["UID"]] {
				t.Errorf("UID %q used twice", ev["UID"])
			}
			uids[ev["UID"]] = true
			if _, dup := events[ev["SUMMARY"]]; dup {
				t.Fatalf("test gave two events the summary %q", ev["SUMMARY"])
			}
			events[ev["SUMMARY"]] = ev
			ev = nil
		case ev != nil:
			name, value, _ := strings.Cut(line, ":")
			if _, dup := ev[name]; dup {
				t.Errorf("%s given twice in one event", name)
			}
			ev[name] = value
		}
	}
	return events
}

func checkEventShape(t *testing.T, ev map[string]string) {
	t.Helper()
	for _, required := range []string{"UID", "DTSTAMP", "SUMMARY"} {
		if ev[required] == "" {
			t.Errorf("event %v has no %s", ev, required)
		}
	}
	if ev["DTSTAMP"] != "20261223T153000Z" {
		t.Errorf("DTSTAMP = %q, want the time of the export", ev["DTSTAMP"])
	}

	const date = "20060102"
	dateTime := "20060102T150405Z"
	if !strings.HasSuffix(ev["DTSTART"], "Z") {
		dateTime = "20060102T150405"
	}
	if day, allDay := ev["DTSTART;VALUE=DATE"]; allDay {
		start, err := time.Parse(date, day)
		if err != nil {
			t.Errorf("all-day DTSTART %q: %v", day, err)
		}
		if want := start.AddDate(0, 0, 1).Format(date); ev["DTEND;VALUE=DATE"] != want {
			t.Errorf("all-day event on %s ends %q, want the next day %s", day, ev["DTEND;VALUE=DATE"], want)
		}
		if _, timed := ev["DTSTART"]; timed {
			t.Errorf("event %v has two DTSTARTs", ev)
		}
		if _, timedEnd := ev["DTEND"]; timedEnd {
			t.Errorf("all-day event %v has a timed DTEND", ev)
		}
		return
	}

	start, err := time.Parse(dateTime, ev["DTSTART"])
	if err != nil {
		t.Errorf("event %v: DTSTART: %v", ev, err)
	}
	if _, dateEnd := ev["DTEND;VALUE=DATE"]; dateEnd {
		t.Errorf("timed event %v has an all-day DTEND", ev)
	}
	if endValue, hasEnd := ev["DTEND"]; hasEnd {
		end, err := time.Parse(dateTime, endValue)
		if err != nil {
			t.Errorf("event %v: DTEND: %v", ev, err)
		}
		if !end.After(start) {
			t.Errorf("event %v ends at or before its start", ev)
		}
	}
}

func textOf(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }

func timeOf(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func dayOf(n int32) pgtype.Int4 { return pgtype.Int4{Int32: n, Valid: true} }

func TestGenerateICS_EmptyItinerary(t *testing.T) {
	trip := &dbgen.Trip{
		ID:    uuid.New(),
		Title: "Empty Trip",
	}

	ics := GenerateICS(trip, nil, nil, icsNow)

	if !strings.Contains(ics, "BEGIN:VCALENDAR") {
		t.Error("missing VCALENDAR begin")
	}
	if !strings.Contains(ics, "END:VCALENDAR") {
		t.Error("missing VCALENDAR end")
	}
	if !strings.Contains(ics, "X-WR-CALNAME:Empty Trip") {
		t.Error("missing calendar name")
	}
	if !strings.Contains(ics, "PRODID:-//Toqui//Trip Export//EN") {
		t.Error("missing PRODID")
	}
	if !strings.Contains(ics, "VERSION:2.0") {
		t.Error("missing VERSION")
	}
	if strings.Contains(ics, "BEGIN:VEVENT") {
		t.Error("should not have any events for empty itinerary")
	}
}

func TestGenerateICS_ItineraryWithTimes(t *testing.T) {
	tripID := uuid.New()
	itemID := uuid.New()
	startTime := time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)
	endTime := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)

	trip := &dbgen.Trip{
		ID:    tripID,
		Title: "Japan Trip",
	}

	items := []dbgen.ItineraryItem{
		{
			ID:     itemID,
			TripID: tripID,
			Title:  pgtype.Text{String: "Visit Kinkaku-ji Temple", Valid: true},
			Description: pgtype.Text{
				String: "Golden Pavilion temple visit",
				Valid:  true,
			},
			StartTime: pgtype.Timestamptz{Time: startTime, Valid: true},
			EndTime:   pgtype.Timestamptz{Time: endTime, Valid: true},
		},
	}

	ics := GenerateICS(trip, items, nil, icsNow)

	if !strings.Contains(ics, "BEGIN:VEVENT") {
		t.Fatal("missing VEVENT")
	}
	if !strings.Contains(ics, "UID:"+itemID.String()+"@toqui.travel") {
		t.Error("missing or incorrect UID")
	}
	if !strings.Contains(ics, "DTSTART:20261005T090000Z") {
		t.Error("missing or incorrect DTSTART")
	}
	if !strings.Contains(ics, "DTEND:20261005T120000Z") {
		t.Error("missing or incorrect DTEND")
	}
	if !strings.Contains(ics, "SUMMARY:Visit Kinkaku-ji Temple") {
		t.Error("missing or incorrect SUMMARY")
	}
	if !strings.Contains(ics, "DESCRIPTION:Golden Pavilion temple visit") {
		t.Error("missing or incorrect DESCRIPTION")
	}
}

func TestGenerateICS_ItineraryWithoutTimes_UseDayNumber(t *testing.T) {
	tripID := uuid.New()
	itemID := uuid.New()
	tripStart := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

	trip := &dbgen.Trip{
		ID:        tripID,
		Title:     "Greece Trip",
		StartDate: pgtype.Date{Time: tripStart, Valid: true},
	}

	items := []dbgen.ItineraryItem{
		{
			ID:        itemID,
			TripID:    tripID,
			Title:     pgtype.Text{String: "Explore Athens", Valid: true},
			DayNumber: pgtype.Int4{Int32: 3, Valid: true},
		},
	}

	ics := GenerateICS(trip, items, nil, icsNow)

	// Day 3 of a trip starting Oct 1 = Oct 3 (1-based: day 1 = Oct 1, day 2 = Oct 2, day 3 = Oct 3)
	if !strings.Contains(ics, "DTSTART;VALUE=DATE:20261003") {
		t.Error("expected all-day event on Oct 3 for day_number=3")
	}
	if !strings.Contains(ics, "DTEND;VALUE=DATE:20261004") {
		t.Error("expected DTEND on Oct 4 for all-day event")
	}
}

func TestGenerateICS_UndatedTripLeavesOutWhatHasNoDate(t *testing.T) {
	trip := &dbgen.Trip{ID: uuid.New(), Title: "Somewhere Trip"}
	items := []dbgen.ItineraryItem{
		{ID: uuid.New(), Title: textOf("No day")},
		{ID: uuid.New(), Title: textOf("Unscheduled"), DayNumber: dayOf(0)},
		{ID: uuid.New(), Title: textOf("Day three"), DayNumber: dayOf(3)},
		{ID: uuid.New(), Title: textOf("Timed"), StartTime: timeOf(time.Date(2027, 3, 14, 9, 0, 0, 0, time.UTC))},
	}
	bookings := []dbgen.Booking{
		{ID: uuid.New(), Type: "transfer", Title: "Transfer voucher"},
	}

	events := exportedEvents(t, trip, items, bookings)

	if len(events) != 1 || events["Timed"] == nil {
		t.Fatalf("got events %v, want only the timed item", events)
	}
	if ics := GenerateICS(trip, items, bookings, icsNow); strings.Contains(ics, ":20261223\r\n") || strings.Contains(ics, ":20261224\r\n") {
		t.Errorf("an event is dated the day of the export:\n%s", ics)
	}
}

func TestGenerateICS_DatedTripUntimedItems(t *testing.T) {
	trip := &dbgen.Trip{
		ID:        uuid.New(),
		Title:     "March break",
		StartDate: pgtype.Date{Time: time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC), Valid: true},
	}
	items := []dbgen.ItineraryItem{
		{ID: uuid.New(), Title: textOf("Park day"), DayNumber: dayOf(4)},
		{ID: uuid.New(), Title: textOf("No day")},
		{ID: uuid.New(), Title: textOf("Unscheduled"), DayNumber: dayOf(0)},
	}
	bookings := []dbgen.Booking{
		{ID: uuid.New(), Type: "transfer", Title: "Transfer voucher"},
	}

	events := exportedEvents(t, trip, items, bookings)

	if len(events) != 1 {
		t.Fatalf("got events %v, want only the item with a day", events)
	}
	if got := events["Park day"]["DTSTART;VALUE=DATE"]; got != "20270316" {
		t.Errorf("day 4 of a trip starting Mar 13 is on %q, want 20270316", got)
	}
}

func TestGenerateICS_Bookings(t *testing.T) {
	tripID := uuid.New()
	bookingID := uuid.New()
	startTime := time.Date(2026, 10, 10, 14, 30, 0, 0, time.UTC)
	endTime := time.Date(2026, 10, 10, 16, 0, 0, 0, time.UTC)

	trip := &dbgen.Trip{
		ID:    tripID,
		Title: "Barcelona Trip",
	}

	bookings := []dbgen.Booking{
		{
			ID:               bookingID,
			UserID:           uuid.New(),
			TripID:           pgtype.UUID{Bytes: tripID, Valid: true},
			Type:             "activity",
			Title:            "Sagrada Familia Tour",
			StartTime:        pgtype.Timestamptz{Time: startTime, Valid: true},
			EndTime:          pgtype.Timestamptz{Time: endTime, Valid: true},
			Provider:         pgtype.Text{String: "GetYourGuide", Valid: true},
			ConfirmationCode: pgtype.Text{String: "SGF-12345", Valid: true},
			Address:          pgtype.Text{String: "Carrer de Mallorca 401, Barcelona", Valid: true},
		},
	}

	ics := GenerateICS(trip, nil, bookings, icsNow)

	if !strings.Contains(ics, "BEGIN:VEVENT") {
		t.Fatal("missing VEVENT for booking")
	}
	if !strings.Contains(ics, "UID:"+bookingID.String()+"@toqui.travel") {
		t.Error("missing booking UID")
	}
	if !strings.Contains(ics, "DTSTART:20261010T143000Z") {
		t.Error("missing booking DTSTART")
	}
	if !strings.Contains(ics, "DTEND:20261010T160000Z") {
		t.Error("missing booking DTEND")
	}
	if !strings.Contains(ics, "SUMMARY:[Activity] Sagrada Familia Tour") {
		t.Error("missing or incorrect booking SUMMARY")
	}
	if !strings.Contains(ics, "Provider: GetYourGuide") {
		t.Error("missing provider in DESCRIPTION")
	}
	if !strings.Contains(ics, "Confirmation: SGF-12345") {
		t.Error("missing confirmation code in DESCRIPTION")
	}
	if !strings.Contains(ics, `DESCRIPTION:Provider: GetYourGuide\nConfirmation: SGF-12345`+"\r\n") {
		t.Error("DESCRIPTION lines should be joined by one escaped newline")
	}
	if !strings.Contains(ics, "LOCATION:Carrer de Mallorca 401\\, Barcelona") {
		t.Error("missing or incorrectly escaped LOCATION")
	}
}

func TestGenerateICS_BookingWithFlightLocations(t *testing.T) {
	tripID := uuid.New()

	trip := &dbgen.Trip{
		ID:    tripID,
		Title: "Flight Trip",
	}

	bookings := []dbgen.Booking{
		{
			ID:                uuid.New(),
			UserID:            uuid.New(),
			TripID:            pgtype.UUID{Bytes: tripID, Valid: true},
			Type:              "flight",
			Title:             "NYC to Barcelona",
			StartTime:         pgtype.Timestamptz{Time: time.Date(2026, 10, 5, 8, 0, 0, 0, time.UTC), Valid: true},
			DepartureLocation: pgtype.Text{String: "JFK Airport", Valid: true},
			ArrivalLocation:   pgtype.Text{String: "Barcelona El Prat", Valid: true},
		},
	}

	ics := GenerateICS(trip, nil, bookings, icsNow)

	if !strings.Contains(ics, "LOCATION:JFK Airport -> Barcelona El Prat") {
		t.Error("missing departure -> arrival LOCATION for flight booking")
	}
}

func TestGenerateICS_TimedWithoutEndHasNoInventedEnd(t *testing.T) {
	trip := &dbgen.Trip{ID: uuid.New(), Title: "Short Trip"}
	start := time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)
	items := []dbgen.ItineraryItem{
		{ID: uuid.New(), Type: textOf("activity"), Title: textOf("Walk"), StartTime: timeOf(start)},
		{ID: uuid.New(), Type: textOf("train"), Title: textOf("Train"), StartTime: timeOf(start)},
		{ID: uuid.New(), Title: textOf("Ends before it starts"), StartTime: timeOf(start), EndTime: timeOf(start.Add(-time.Hour))},
		{ID: uuid.New(), Title: textOf("Ends in the second it starts"), StartTime: timeOf(start), EndTime: timeOf(start.Add(time.Millisecond))},
	}
	bookings := []dbgen.Booking{
		{ID: uuid.New(), Type: "activity", Title: "Quick Tour", StartTime: timeOf(start)},
	}

	events := exportedEvents(t, trip, items, bookings)

	for _, summary := range []string{"Walk", "Train", "Ends before it starts", "Ends in the second it starts", "[Activity] Quick Tour"} {
		ev := events[summary]
		if ev["DTSTART"] != "20261005T140000Z" {
			t.Errorf("%s: DTSTART = %q", summary, ev["DTSTART"])
		}
		if end, has := ev["DTEND"]; has {
			t.Errorf("%s: DTEND = %q, want none when the end is not known", summary, end)
		}
	}
}

func TestGenerateICS_LinkedBookingNotDuplicated(t *testing.T) {
	tripID := uuid.New()
	bookingID := uuid.New()
	itemID := uuid.New()
	startTime := time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)

	trip := &dbgen.Trip{
		ID:    tripID,
		Title: "No Dupes Trip",
	}

	items := []dbgen.ItineraryItem{
		{
			ID:        itemID,
			TripID:    tripID,
			Title:     pgtype.Text{String: "Hotel Check-in", Valid: true},
			StartTime: pgtype.Timestamptz{Time: startTime, Valid: true},
			BookingID: pgtype.UUID{Bytes: bookingID, Valid: true},
		},
	}

	bookings := []dbgen.Booking{
		{
			ID:        bookingID,
			UserID:    uuid.New(),
			TripID:    pgtype.UUID{Bytes: tripID, Valid: true},
			Type:      "hotel",
			Title:     "Hotel Arts Barcelona",
			StartTime: pgtype.Timestamptz{Time: startTime, Valid: true},
		},
	}

	ics := GenerateICS(trip, items, bookings, icsNow)

	// Should only have ONE VEVENT (from the itinerary item), not two
	count := strings.Count(ics, "BEGIN:VEVENT")
	if count != 1 {
		t.Errorf("expected 1 VEVENT (linked booking should be deduplicated), got %d", count)
	}
}

func TestGenerateICS_MixedItemsAndBookings(t *testing.T) {
	tripID := uuid.New()
	tripStart := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

	trip := &dbgen.Trip{
		ID:        tripID,
		Title:     "Mixed Trip",
		StartDate: pgtype.Date{Time: tripStart, Valid: true},
	}

	items := []dbgen.ItineraryItem{
		{
			ID:        uuid.New(),
			TripID:    tripID,
			Title:     pgtype.Text{String: "Morning Walk", Valid: true},
			DayNumber: pgtype.Int4{Int32: 1, Valid: true},
		},
		{
			ID:     uuid.New(),
			TripID: tripID,
			Title:  pgtype.Text{String: "Afternoon Tour", Valid: true},
			StartTime: pgtype.Timestamptz{
				Time:  time.Date(2026, 10, 1, 14, 0, 0, 0, time.UTC),
				Valid: true,
			},
			EndTime: pgtype.Timestamptz{
				Time:  time.Date(2026, 10, 1, 17, 0, 0, 0, time.UTC),
				Valid: true,
			},
		},
	}

	bookings := []dbgen.Booking{
		{
			ID:     uuid.New(),
			UserID: uuid.New(),
			TripID: pgtype.UUID{Bytes: tripID, Valid: true},
			Type:   "hotel",
			Title:  "Hotel Check-in",
			StartTime: pgtype.Timestamptz{
				Time:  time.Date(2026, 10, 1, 15, 0, 0, 0, time.UTC),
				Valid: true,
			},
		},
	}

	ics := GenerateICS(trip, items, bookings, icsNow)

	count := strings.Count(ics, "BEGIN:VEVENT")
	if count != 3 {
		t.Errorf("expected 3 VEVENTs (2 items + 1 booking), got %d", count)
	}
}

func TestEscapeICSValue(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"simple text", "simple text"},
		{"text with, comma", "text with\\, comma"},
		{"text with; semicolon", "text with\\; semicolon"},
		{"line one\nline two", "line one\\nline two"},
		{"backslash\\here", "backslash\\\\here"},
		{"combo,;\n\\", "combo\\,\\;\\n\\\\"},
	}

	for _, tt := range tests {
		got := escapeICSValue(tt.input)
		if got != tt.expected {
			t.Errorf("escapeICSValue(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}

func TestSanitizeFilename(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"My Trip", "My-Trip"},
		{"", "export"},
		{"Japan 2026!", "Japan-2026"},
		{"Hello/World<>Test", "HelloWorldTest"},
		{"---leading---trailing---", "leading-trailing"},
		{"   spaces   ", "spaces"},
	}

	for _, tt := range tests {
		got := sanitizeFilename(tt.input)
		if got != tt.expected {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}

func TestParseTripIDFromExportPath(t *testing.T) {
	validID := uuid.New()

	tests := []struct {
		path   string
		wantOK bool
		wantID uuid.UUID
	}{
		{"/api/trips/" + validID.String() + "/export/ical", true, validID},
		{"/api/trips/" + validID.String() + "/export/pdf", true, validID},
		{"/api/trips/not-a-uuid/export/ical", false, uuid.Nil},
		{"/api/trips/not-a-uuid/export/pdf", false, uuid.Nil},
		{"/api/trips/" + validID.String() + "/export/csv", false, uuid.Nil},
		{"/api/trips/", false, uuid.Nil},
		{"/api/trips/" + validID.String() + "/invite", false, uuid.Nil},
		{"/something/else", false, uuid.Nil},
	}

	for _, tt := range tests {
		gotID, gotOK := parseTripIDFromExportPath(tt.path)
		if gotOK != tt.wantOK {
			t.Errorf("parseTripIDFromExportPath(%q) ok = %v, want %v", tt.path, gotOK, tt.wantOK)
		}
		if gotOK && gotID != tt.wantID {
			t.Errorf("parseTripIDFromExportPath(%q) id = %v, want %v", tt.path, gotID, tt.wantID)
		}
	}
}

func TestWriteICSLine_Folding(t *testing.T) {
	var b strings.Builder
	// Create a value that when combined with property will exceed 73 chars
	longValue := strings.Repeat("A", 100)
	writeICSLine(&b, "SUMMARY", longValue)

	result := b.String()
	// Should contain a fold (CRLF + space)
	if !strings.Contains(result, "\r\n ") {
		t.Error("expected line folding for long property value")
	}
	// The unfolded content should equal the original
	unfolded := strings.ReplaceAll(result, "\r\n ", "")
	unfolded = strings.TrimSuffix(unfolded, "\r\n")
	if unfolded != "SUMMARY:"+longValue {
		t.Errorf("unfolded content mismatch: got %q", unfolded)
	}
}

func TestWriteICSLine_FoldsBetweenCharacters(t *testing.T) {
	values := []string{
		"東京スカイツリーと浅草寺を巡る一日ツアー、夜は新宿で居酒屋めぐり",
		"Dîner à l'Hôtel de la Côte d'Azur après la visite du château",
		"Flight ✈️ and a family 👨‍👩‍👧‍👦 dinner, then the night train",
	}
	for _, value := range values {
		// Every alignment of the text against the fold, not only the one a fixed prefix gives.
		for pad := 0; pad < 80; pad++ {
			padded := strings.Repeat("a", pad) + strings.Repeat(value, 3)
			var b strings.Builder
			writeICSLine(&b, "SUMMARY", padded)

			physical := strings.Split(strings.TrimSuffix(b.String(), "\r\n"), "\r\n")
			for i, line := range physical {
				if !utf8.ValidString(line) {
					t.Fatalf("pad %d: line %d is cut inside a character: %q", pad, i, line)
				}
				if len(line) > 75 {
					t.Fatalf("pad %d: line %d is %d octets", pad, i, len(line))
				}
			}
			unfolded := strings.ReplaceAll(strings.TrimSuffix(b.String(), "\r\n"), "\r\n ", "")
			if unfolded != "SUMMARY:"+escapeICSValue(padded) {
				t.Fatalf("pad %d: unfolded content differs: %q", pad, unfolded)
			}
		}
	}
}

func TestFormatICSDateTime(t *testing.T) {
	tm := time.Date(2026, 10, 5, 9, 30, 15, 0, time.UTC)
	got := formatICSDateTime(tm)
	want := "20261005T093015Z"
	if got != want {
		t.Errorf("formatICSDateTime() = %q, want %q", got, want)
	}
}

func TestFormatICSDateTime_NonUTC(t *testing.T) {
	// Should convert to UTC
	loc := time.FixedZone("EST", -5*3600)
	tm := time.Date(2026, 10, 5, 9, 0, 0, 0, loc)
	got := formatICSDateTime(tm)
	want := "20261005T140000Z" // 9 AM EST = 2 PM UTC
	if got != want {
		t.Errorf("formatICSDateTime() = %q, want %q", got, want)
	}
}

func TestGenerateICS_SpecialCharactersInTitle(t *testing.T) {
	trip := &dbgen.Trip{
		ID:    uuid.New(),
		Title: "Trip, with; special\nchars",
	}

	items := []dbgen.ItineraryItem{
		{
			ID:     uuid.New(),
			TripID: trip.ID,
			Title:  pgtype.Text{String: "Dinner at Café & Bar, Downtown", Valid: true},
			StartTime: pgtype.Timestamptz{
				Time:  time.Date(2026, 10, 5, 19, 0, 0, 0, time.UTC),
				Valid: true,
			},
		},
	}

	ics := GenerateICS(trip, items, nil, icsNow)

	// Calendar name should have special chars escaped
	if !strings.Contains(ics, "X-WR-CALNAME:Trip\\, with\\; special\\nchars") {
		t.Error("calendar name should have special characters escaped")
	}
	// Item title should have comma escaped
	if !strings.Contains(ics, "SUMMARY:Dinner at Caf") {
		t.Error("expected escaped summary in output")
	}
}

func TestGenerateICS_BookingTypeOther(t *testing.T) {
	tripID := uuid.New()

	trip := &dbgen.Trip{
		ID:    tripID,
		Title: "Other Booking Trip",
	}

	bookings := []dbgen.Booking{
		{
			ID:     uuid.New(),
			UserID: uuid.New(),
			TripID: pgtype.UUID{Bytes: tripID, Valid: true},
			Type:   "other",
			Title:  "Generic Booking",
			StartTime: pgtype.Timestamptz{
				Time:  time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC),
				Valid: true,
			},
		},
	}

	ics := GenerateICS(trip, nil, bookings, icsNow)

	// Type "other" should not add a prefix
	if !strings.Contains(ics, "SUMMARY:Generic Booking") {
		t.Error("booking with type 'other' should not have type prefix in summary")
	}
	if strings.Contains(ics, "[Other]") {
		t.Error("type 'other' should not be shown as prefix")
	}
}

func TestGenerateICS_CRLFLineEndings(t *testing.T) {
	trip := &dbgen.Trip{
		ID:    uuid.New(),
		Title: "CRLF Test",
	}

	ics := GenerateICS(trip, nil, nil, icsNow)

	// All lines should end with \r\n per RFC 5545
	lines := strings.Split(ics, "\r\n")
	if len(lines) < 5 {
		t.Fatal("expected at least 5 lines in minimal ICS output")
	}

	// The raw string should not contain bare \n (without preceding \r)
	cleaned := strings.ReplaceAll(ics, "\r\n", "")
	if strings.Contains(cleaned, "\n") {
		t.Error("found bare \\n without \\r - ICS requires CRLF line endings")
	}
}

// Ottawa to Cancun and back, each way through Toronto. Only departures carry
// a zone: the arrivals borrow theirs from the leg that leaves the same airport.
const roundTripLegs = `{"legs": [
	{"flight_number": "MA 451", "departure_airport": "Ottawa (YOW)", "arrival_airport": "Toronto (YYZ)", "departure_time": "2027-03-13T06:10:00", "arrival_time": "2027-03-13T07:15:00", "departure_timezone": "America/Toronto"},
	{"flight_number": "MA 1812", "departure_airport": "Toronto (YYZ)", "arrival_airport": "Cancun (CUN)", "departure_time": "2027-03-13T09:05:00", "arrival_time": "2027-03-13T12:40:00", "departure_timezone": "America/Toronto"},
	{"flight_number": "MA 1813", "departure_airport": "Cancun (CUN)", "arrival_airport": "Toronto (YYZ)", "departure_time": "2027-03-21T13:55:00", "arrival_time": "2027-03-21T19:20:00", "departure_timezone": "America/Cancun"},
	{"flight_number": "MA 468", "departure_airport": "Toronto (YYZ)", "arrival_airport": "Ottawa (YOW)", "departure_time": "2027-03-21T21:10:00", "arrival_time": "2027-03-21T22:14:00", "departure_timezone": "America/Toronto"}
]}`

var (
	outboundDeparts = time.Date(2027, 3, 13, 11, 10, 0, 0, time.UTC)
	returnDeparts   = time.Date(2027, 3, 21, 18, 55, 0, 0, time.UTC)
	returnLands     = time.Date(2027, 3, 22, 2, 14, 0, 0, time.UTC)
)

func TestGenerateICS_RoundTripEndsEachWayAtItsOwnArrival(t *testing.T) {
	trip := &dbgen.Trip{ID: uuid.New(), Title: "March break"}
	flight := dbgen.Booking{
		ID:          uuid.New(),
		Type:        "flight",
		Title:       "Ottawa to Cancun round trip",
		StartTime:   timeOf(outboundDeparts),
		EndTime:     timeOf(returnLands),
		DetailsJson: []byte(roundTripLegs),
	}
	linked := pgtype.UUID{Bytes: flight.ID, Valid: true}
	items := []dbgen.ItineraryItem{
		{ID: uuid.New(), Type: textOf("flight"), Title: textOf("Out"), StartTime: timeOf(outboundDeparts), BookingID: linked},
		{ID: uuid.New(), Type: textOf("flight"), Title: textOf("Back"), StartTime: timeOf(returnDeparts), BookingID: linked},
	}

	events := exportedEvents(t, trip, items, []dbgen.Booking{flight})

	if len(events) != 2 {
		t.Fatalf("got events %v, want the outbound and the return", events)
	}
	if out := events["Out"]; out["DTSTART"] != "20270313T111000Z" || out["DTEND"] != "20270313T174000Z" {
		t.Errorf("outbound runs %s to %s, want 20270313T111000Z to 20270313T174000Z", out["DTSTART"], out["DTEND"])
	}
	if back := events["Back"]; back["DTSTART"] != "20270321T185500Z" || back["DTEND"] != "20270322T021400Z" {
		t.Errorf("return runs %s to %s, want 20270321T185500Z to 20270322T021400Z", back["DTSTART"], back["DTEND"])
	}
}

func TestGenerateICS_RoundTripBookingWithoutItemsEndsAtOutboundArrival(t *testing.T) {
	trip := &dbgen.Trip{ID: uuid.New(), Title: "March break"}
	flight := dbgen.Booking{
		ID:          uuid.New(),
		Type:        "flight",
		Title:       "Ottawa to Cancun round trip",
		StartTime:   timeOf(outboundDeparts),
		EndTime:     timeOf(returnLands),
		DetailsJson: []byte(roundTripLegs),
	}

	events := exportedEvents(t, trip, nil, []dbgen.Booking{flight})

	if got := events["[Flight] Ottawa to Cancun round trip"]["DTEND"]; got != "20270313T174000Z" {
		t.Errorf("DTEND = %q, want the outbound's arrival 20270313T174000Z, not the return's", got)
	}
}

func TestGenerateICS_OneWayFlightEndsAtArrival(t *testing.T) {
	// 13:00 in Los Angeles is 21:00Z; 21:30 in New York is 02:30Z the next day.
	departs := time.Date(2027, 3, 13, 21, 0, 0, 0, time.UTC)
	const legs = `{"legs": [
		{"departure_airport": "LAX", "arrival_airport": "ORD", "departure_time": "2027-03-13T13:00:00", "arrival_time": "2027-03-13T19:05:00", "departure_timezone": "America/Los_Angeles"},
		{"departure_airport": "ORD", "arrival_airport": "JFK", "departure_time": "2027-03-13T20:10:00", "arrival_time": "%s", "departure_timezone": "America/Chicago"%s}
	]}`

	cases := []struct {
		name        string
		arrivalTime string
		arrivalZone string
		wantEnd     string
	}{
		{"arrival zone on the leg", "2027-03-13T21:30:00", `, "arrival_timezone": "America/New_York"`, "20270314T023000Z"},
		{"arrival time with an offset", "2027-03-13T21:30:00-05:00", "", "20270314T023000Z"},
		{"arrival zone unknown", "2027-03-13T21:30:00", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			trip := &dbgen.Trip{ID: uuid.New(), Title: "East"}
			flight := dbgen.Booking{
				ID:          uuid.New(),
				Type:        "flight",
				Title:       "LAX to JFK",
				StartTime:   timeOf(departs),
				DetailsJson: fmt.Appendf(nil, legs, c.arrivalTime, c.arrivalZone),
			}
			items := []dbgen.ItineraryItem{{
				ID:        uuid.New(),
				Type:      textOf("flight"),
				Title:     textOf("Fly east"),
				StartTime: timeOf(departs),
				BookingID: pgtype.UUID{Bytes: flight.ID, Valid: true},
			}}

			linked := exportedEvents(t, trip, items, []dbgen.Booking{flight})["Fly east"]
			unlinked := exportedEvents(t, trip, nil, []dbgen.Booking{flight})["[Flight] LAX to JFK"]

			for name, ev := range map[string]map[string]string{"item": linked, "booking": unlinked} {
				if ev["DTSTART"] != "20270313T210000Z" {
					t.Errorf("%s: DTSTART = %q, want 20270313T210000Z", name, ev["DTSTART"])
				}
				if ev["DTEND"] != c.wantEnd {
					t.Errorf("%s: DTEND = %q, want %q", name, ev["DTEND"], c.wantEnd)
				}
			}
		})
	}
}

func TestGenerateICS_ItemEndTimeWinsOverLegs(t *testing.T) {
	trip := &dbgen.Trip{ID: uuid.New(), Title: "March break"}
	flight := dbgen.Booking{ID: uuid.New(), Type: "flight", Title: "Round trip", StartTime: timeOf(outboundDeparts), DetailsJson: []byte(roundTripLegs)}
	items := []dbgen.ItineraryItem{{
		ID:        uuid.New(),
		Title:     textOf("Out"),
		StartTime: timeOf(outboundDeparts),
		EndTime:   timeOf(outboundDeparts.Add(5 * time.Hour)),
		BookingID: pgtype.UUID{Bytes: flight.ID, Valid: true},
	}}

	events := exportedEvents(t, trip, items, []dbgen.Booking{flight})

	if got := events["Out"]["DTEND"]; got != "20270313T161000Z" {
		t.Errorf("DTEND = %q, want the item's own end 20270313T161000Z", got)
	}
}

func TestGenerateICS_UntitledEvents(t *testing.T) {
	trip := &dbgen.Trip{
		ID:        uuid.New(),
		Title:     "Untitled things",
		StartDate: pgtype.Date{Time: time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC), Valid: true},
	}
	start := time.Date(2027, 3, 14, 9, 0, 0, 0, time.UTC)
	link := func(b dbgen.Booking) pgtype.UUID { return pgtype.UUID{Bytes: b.ID, Valid: true} }
	hotel := dbgen.Booking{ID: uuid.New(), Type: "hotel", Title: " Hacienda Tres Ceibas ", Provider: textOf("Ceibas Hotels")}
	shuttle := dbgen.Booking{ID: uuid.New(), Type: "transfer", Provider: textOf("Riviera Shuttle Co.")}
	newsletter := dbgen.Booking{ID: uuid.New(), Type: "other"}
	items := []dbgen.ItineraryItem{
		{ID: uuid.New(), Type: textOf("activity"), DayNumber: dayOf(1)},
		{ID: uuid.New(), Type: textOf("car_rental"), Title: textOf("  "), DayNumber: dayOf(2)},
		{ID: uuid.New(), Type: textOf("éclair"), DayNumber: dayOf(2)},
		{ID: uuid.New(), Type: textOf("hotel"), DayNumber: dayOf(3), BookingID: link(hotel)},
		{ID: uuid.New(), Type: textOf("transfer"), DayNumber: dayOf(3), BookingID: link(shuttle)},
		{ID: uuid.New(), Type: textOf("booking"), DayNumber: dayOf(4), BookingID: link(newsletter)},
		{ID: uuid.New(), DayNumber: dayOf(5)},
		{ID: uuid.New(), Type: textOf("_"), DayNumber: dayOf(5)},
		{ID: uuid.New(), Type: textOf("Other"), DayNumber: dayOf(5)},
		{ID: uuid.New(), Type: textOf(" BOOKING "), DayNumber: dayOf(5)},
	}
	bookings := []dbgen.Booking{
		hotel,
		shuttle,
		newsletter,
		{ID: uuid.New(), Type: "flight", Provider: textOf("Maple Air"), StartTime: timeOf(start)},
		{ID: uuid.New(), Type: "train", StartTime: timeOf(start)},
		{ID: uuid.New(), Type: "other", StartTime: timeOf(start)},
	}

	events := exportedEvents(t, trip, items, bookings)

	want := []string{"Activity", "Car rental", "Éclair", "Hacienda Tres Ceibas", "Riviera Shuttle Co.", "[Flight] Maple Air", "Train"}
	if len(events) != len(want) {
		t.Errorf("got %d events, want %d: %v", len(events), len(want), events)
	}
	for _, summary := range want {
		if events[summary] == nil {
			t.Errorf("no event called %q in %v", summary, events)
		}
	}
}

// A booking can have a start time its itinerary item lacks: the item was made
// before the booking had one, or was moved to Unscheduled.
func TestGenerateICS_BookingIsExportedWhenItsItemIsLeftOut(t *testing.T) {
	trip := &dbgen.Trip{
		ID:        uuid.New(),
		Title:     "March break",
		StartDate: pgtype.Date{Time: time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC), Valid: true},
	}
	hotel := dbgen.Booking{
		ID:        uuid.New(),
		Type:      "hotel",
		Title:     "Hacienda",
		StartTime: timeOf(time.Date(2027, 3, 14, 20, 0, 0, 0, time.UTC)),
		EndTime:   timeOf(time.Date(2027, 3, 22, 16, 0, 0, 0, time.UTC)),
	}
	items := []dbgen.ItineraryItem{{
		ID:        uuid.New(),
		Type:      textOf("hotel"),
		Title:     textOf("Hacienda"),
		DayNumber: dayOf(0),
		BookingID: pgtype.UUID{Bytes: hotel.ID, Valid: true},
	}}

	events := exportedEvents(t, trip, items, []dbgen.Booking{hotel})

	ev := events["[Hotel] Hacienda"]
	if len(events) != 1 || ev["DTSTART"] != "20270314T200000Z" || ev["DTEND"] != "20270322T160000Z" {
		t.Errorf("got events %v, want the booking from 20270314T200000Z to 20270322T160000Z", events)
	}
}

// Out and back inside a day reads as one journey with a long connection, so
// neither the legs nor the booking's end say when the first flight lands.
func TestGenerateICS_SameDayReturnHasNoInventedEnd(t *testing.T) {
	trip := &dbgen.Trip{ID: uuid.New(), Title: "Day trip"}
	departs := time.Date(2027, 3, 13, 12, 0, 0, 0, time.UTC)
	returnLands := timeOf(time.Date(2027, 3, 14, 0, 5, 0, 0, time.UTC))
	flight := dbgen.Booking{
		ID:        uuid.New(),
		Type:      "flight",
		Title:     "Toronto for the day",
		StartTime: timeOf(departs),
		EndTime:   returnLands,
		DetailsJson: []byte(`{"legs":[
			{"departure_airport":"YOW","arrival_airport":"YYZ","departure_time":"2027-03-13T07:00:00","arrival_time":"2027-03-13T08:05:00","departure_timezone":"America/Toronto"},
			{"departure_airport":"YYZ","arrival_airport":"YOW","departure_time":"2027-03-13T18:00:00","arrival_time":"2027-03-13T19:05:00","departure_timezone":"America/Toronto"}]}`),
	}
	items := []dbgen.ItineraryItem{{
		ID:        uuid.New(),
		Type:      textOf("flight"),
		Title:     textOf("Out"),
		StartTime: timeOf(departs),
		EndTime:   returnLands,
		BookingID: pgtype.UUID{Bytes: flight.ID, Valid: true},
	}}

	linked := exportedEvents(t, trip, items, []dbgen.Booking{flight})["Out"]
	unlinked := exportedEvents(t, trip, nil, []dbgen.Booking{flight})["[Flight] Toronto for the day"]

	for name, ev := range map[string]map[string]string{"item": linked, "booking": unlinked} {
		if ev["DTSTART"] != "20270313T120000Z" {
			t.Errorf("%s: DTSTART = %q, want 20270313T120000Z", name, ev["DTSTART"])
		}
		if end, has := ev["DTEND"]; has {
			t.Errorf("%s: DTEND = %q, want none: that is when the return lands", name, end)
		}
	}
}

func TestGenerateICS_OnlyAFlightsStoredEndIsDoubted(t *testing.T) {
	trip := &dbgen.Trip{ID: uuid.New(), Title: "Long things"}
	start := time.Date(2027, 3, 13, 11, 10, 0, 0, time.UTC)
	nineDays := timeOf(start.Add(9 * 24 * time.Hour))
	theirs := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	retyped := dbgen.Booking{ID: uuid.New(), Type: "flight", Title: "Retyped", StartTime: timeOf(start), EndTime: nineDays}
	items := []dbgen.ItineraryItem{
		{ID: uuid.New(), Type: textOf("flight"), Title: textOf("Someone else's flight"), StartTime: timeOf(start), EndTime: nineDays, BookingID: theirs},
		{ID: uuid.New(), Type: textOf(" Flight "), Title: textOf("Flight typed by hand"), StartTime: timeOf(start), EndTime: nineDays},
		{ID: uuid.New(), Type: textOf("transport"), Title: textOf("Flight filed as transport"), StartTime: timeOf(start), EndTime: nineDays, BookingID: pgtype.UUID{Bytes: retyped.ID, Valid: true}},
		{ID: uuid.New(), Type: textOf("hotel"), Title: textOf("Hotel stay"), StartTime: timeOf(start), EndTime: nineDays},
	}
	bookings := []dbgen.Booking{
		retyped,
		{ID: uuid.New(), Type: "flight", Title: "Round trip", StartTime: timeOf(start), EndTime: nineDays},
		{ID: uuid.New(), Type: "cruise", Title: "Cruise", StartTime: timeOf(start), EndTime: nineDays},
	}

	events := exportedEvents(t, trip, items, bookings)

	for _, flight := range []string{"Someone else's flight", "Flight typed by hand", "Flight filed as transport", "[Flight] Round trip"} {
		if events[flight] == nil {
			t.Fatalf("no event called %q in %v", flight, events)
		}
		if end, has := events[flight]["DTEND"]; has {
			t.Errorf("%s: DTEND = %q, want none for a nine-day flight", flight, end)
		}
	}
	for _, stay := range []string{"Hotel stay", "[Cruise] Cruise"} {
		if got := events[stay]["DTEND"]; got != "20270322T111000Z" {
			t.Errorf("%s: DTEND = %q, want its stored end 20270322T111000Z", stay, got)
		}
	}
}

// A booking left on the trip by someone no longer on it is not handed to the
// exporter, so their flight is there as its item alone.
func TestGenerateICS_FlightItemWithoutItsBookingKeepsAStoredEnd(t *testing.T) {
	trip := &dbgen.Trip{ID: uuid.New(), Title: "Shared"}
	start := time.Date(2027, 3, 13, 11, 10, 0, 0, time.UTC)
	item := dbgen.ItineraryItem{
		ID: uuid.New(), Type: textOf("flight"), Title: textOf("Their flight"),
		StartTime: timeOf(start), EndTime: timeOf(start.Add(5 * time.Hour)),
		BookingID: pgtype.UUID{Bytes: uuid.New(), Valid: true},
	}

	events := exportedEvents(t, trip, []dbgen.ItineraryItem{item}, nil)

	if got := events["Their flight"]["DTEND"]; got != "20270313T161000Z" {
		t.Errorf("DTEND = %q, want the item's stored end 20270313T161000Z", got)
	}
}

// A round trip has an item for each way, and its own event is its outbound.
func TestGenerateICS_RoundTripBookingStandsInForTheWayThatWasLeftOut(t *testing.T) {
	trip := &dbgen.Trip{
		ID:        uuid.New(),
		Title:     "March break",
		StartDate: pgtype.Date{Time: time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC), Valid: true},
	}
	// Without a zone the return has a date on its ticket and no instant.
	returnWithoutZone := strings.Replace(roundTripLegs, `"departure_timezone": "America/Cancun"`, `"departure_timezone": ""`, 1)
	const outboundEvent = "[Flight] Ottawa to Cancun round trip"

	cases := []struct {
		name string
		legs string
		zone string
		out  dbgen.ItineraryItem
		back dbgen.ItineraryItem
		want []string
	}{
		{
			name: "outbound unscheduled, return on its day",
			legs: returnWithoutZone,
			out:  dbgen.ItineraryItem{DayNumber: dayOf(0)},
			back: dbgen.ItineraryItem{DayNumber: dayOf(9)},
			want: []string{outboundEvent, "Back"},
		},
		{
			name: "outbound unscheduled, return timed",
			legs: roundTripLegs,
			out:  dbgen.ItineraryItem{DayNumber: dayOf(0)},
			back: dbgen.ItineraryItem{StartTime: timeOf(returnDeparts)},
			want: []string{outboundEvent, "Back"},
		},
		{
			name: "outbound unscheduled, return on its day, its instant known",
			legs: roundTripLegs,
			zone: "America/Toronto",
			out:  dbgen.ItineraryItem{DayNumber: dayOf(0)},
			back: dbgen.ItineraryItem{DayNumber: dayOf(9)},
			want: []string{outboundEvent, "Back"},
		},
		{
			name: "outbound timed, return unscheduled",
			legs: roundTripLegs,
			out:  dbgen.ItineraryItem{StartTime: timeOf(outboundDeparts)},
			back: dbgen.ItineraryItem{DayNumber: dayOf(0)},
			want: []string{"Out"},
		},
		{
			name: "outbound on its day, return unscheduled",
			legs: roundTripLegs,
			out:  dbgen.ItineraryItem{DayNumber: dayOf(1)},
			back: dbgen.ItineraryItem{DayNumber: dayOf(0)},
			want: []string{"Out"},
		},
		{
			name: "outbound on the day before the return, return unscheduled",
			legs: roundTripLegs,
			out:  dbgen.ItineraryItem{DayNumber: dayOf(8)},
			back: dbgen.ItineraryItem{DayNumber: dayOf(0)},
			want: []string{"Out"},
		},
		{
			name: "outbound timed, the return's instant unknown",
			legs: returnWithoutZone,
			out:  dbgen.ItineraryItem{StartTime: timeOf(outboundDeparts)},
			back: dbgen.ItineraryItem{DayNumber: dayOf(0)},
			want: []string{"Out"},
		},
		{
			// 01:30Z on the 21st is the evening of the 20th in Toronto.
			name: "an item late on the eve of the return, by the booking's clock",
			legs: returnWithoutZone,
			zone: "America/Toronto",
			out:  dbgen.ItineraryItem{StartTime: timeOf(time.Date(2027, 3, 21, 1, 30, 0, 0, time.UTC))},
			back: dbgen.ItineraryItem{DayNumber: dayOf(0)},
			want: []string{"Out"},
		},
		{
			name: "the same item with no zone, against the return's instant",
			legs: roundTripLegs,
			out:  dbgen.ItineraryItem{StartTime: timeOf(time.Date(2027, 3, 21, 1, 30, 0, 0, time.UTC))},
			back: dbgen.ItineraryItem{DayNumber: dayOf(0)},
			want: []string{"Out"},
		},
		{
			// However the database hands the instant over, its date is UTC's.
			name: "the same item with no zone and no instant to compare",
			legs: returnWithoutZone,
			out:  dbgen.ItineraryItem{StartTime: timeOf(time.Date(2027, 3, 20, 20, 30, 0, 0, time.FixedZone("", -5*3600)))},
			back: dbgen.ItineraryItem{DayNumber: dayOf(0)},
			want: []string{outboundEvent, "Out"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			flight := dbgen.Booking{
				ID:          uuid.New(),
				Type:        "flight",
				Title:       "Ottawa to Cancun round trip",
				StartTime:   timeOf(outboundDeparts),
				EndTime:     timeOf(returnLands),
				Timezone:    pgtype.Text{String: c.zone, Valid: c.zone != ""},
				DetailsJson: []byte(c.legs),
			}
			for item, title := range map[*dbgen.ItineraryItem]string{&c.out: "Out", &c.back: "Back"} {
				item.ID = uuid.New()
				item.Type = textOf("flight")
				item.Title = textOf(title)
				item.BookingID = pgtype.UUID{Bytes: flight.ID, Valid: true}
			}

			events := exportedEvents(t, trip, []dbgen.ItineraryItem{c.out, c.back}, []dbgen.Booking{flight})

			if len(events) != len(c.want) {
				t.Errorf("got %d events, want %v: %v", len(events), c.want, events)
			}
			for _, summary := range c.want {
				if events[summary] == nil {
					t.Errorf("no event called %q in %v", summary, events)
				}
			}
			if ev := events[outboundEvent]; ev != nil && ev["DTSTART"] != "20270313T111000Z" {
				t.Errorf("the booking's event starts %q, want the outbound's departure 20270313T111000Z", ev["DTSTART"])
			}
		})
	}
}

// The outbound leaves Ottawa in the evening, which in UTC is already the date
// on the return's ticket, and the return leg has no zone to give an instant.
func TestGenerateICS_ItemNoLaterThanTheBookingsStartStandsForIt(t *testing.T) {
	trip := &dbgen.Trip{
		ID:        uuid.New(),
		Title:     "Overnight in Toronto",
		StartDate: pgtype.Date{Time: time.Date(2027, 3, 20, 0, 0, 0, 0, time.UTC), Valid: true},
	}
	const legs = `{"legs": [
		{"departure_airport": "YOW", "arrival_airport": "YYZ", "departure_time": "2027-03-20T%s-04:00", "arrival_time": "2027-03-20T23:10:00"},
		{"departure_airport": "YYZ", "arrival_airport": "YOW", "departure_time": "2027-03-21T23:30:00", "arrival_time": "2027-03-22T00:35:00"}
	]}`
	const bookingEvent = "[Flight] Night hop"
	nineAtNight := time.Date(2027, 3, 21, 1, 0, 0, 0, time.UTC)
	eightAtNight := time.Date(2027, 3, 21, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		name    string
		departs time.Time
		zone    string
		out     dbgen.ItineraryItem
		back    dbgen.ItineraryItem
		want    []string
	}{
		{
			name:    "outbound at the booking's start, return unscheduled",
			departs: nineAtNight,
			out:     dbgen.ItineraryItem{StartTime: timeOf(nineAtNight)},
			back:    dbgen.ItineraryItem{DayNumber: dayOf(0)},
			want:    []string{"Out"},
		},
		{
			name:    "outbound at the booking's start, return on its day",
			departs: nineAtNight,
			out:     dbgen.ItineraryItem{StartTime: timeOf(nineAtNight)},
			back:    dbgen.ItineraryItem{DayNumber: dayOf(2)},
			want:    []string{"Out", "Back"},
		},
		{
			name:    "outbound unscheduled, return on its day",
			departs: nineAtNight,
			out:     dbgen.ItineraryItem{DayNumber: dayOf(0)},
			back:    dbgen.ItineraryItem{DayNumber: dayOf(2)},
			want:    []string{bookingEvent, "Back"},
		},
		{
			// The return's item is imported without a time; this one was
			// typed in, and is still not the outbound.
			name:    "outbound unscheduled, return given a time on its day",
			departs: nineAtNight,
			zone:    "America/Toronto",
			out:     dbgen.ItineraryItem{DayNumber: dayOf(0)},
			back:    dbgen.ItineraryItem{StartTime: timeOf(time.Date(2027, 3, 22, 3, 30, 0, 0, time.UTC))},
			want:    []string{bookingEvent, "Back"},
		},
		{
			name:    "outbound unscheduled, return given a time on the UTC date the booking starts",
			departs: nineAtNight,
			out:     dbgen.ItineraryItem{DayNumber: dayOf(0)},
			back:    dbgen.ItineraryItem{StartTime: timeOf(time.Date(2027, 3, 21, 20, 0, 0, 0, time.UTC))},
			want:    []string{bookingEvent, "Back"},
		},
		{
			name:    "outbound moved to half an hour before the booking's start, return unscheduled",
			departs: nineAtNight,
			out:     dbgen.ItineraryItem{StartTime: timeOf(nineAtNight.Add(-30 * time.Minute))},
			back:    dbgen.ItineraryItem{DayNumber: dayOf(0)},
			want:    []string{"Out"},
		},
		{
			name:    "outbound moved to half an hour after the booking's start, return unscheduled",
			departs: nineAtNight,
			out:     dbgen.ItineraryItem{StartTime: timeOf(nineAtNight.Add(30 * time.Minute))},
			back:    dbgen.ItineraryItem{DayNumber: dayOf(0)},
			want:    []string{"Out", bookingEvent},
		},
		{
			// An all-day event starts at 00:00Z of its date, which is when
			// this booking starts.
			name:    "outbound unscheduled, return on the day the booking starts at midnight UTC",
			departs: eightAtNight,
			out:     dbgen.ItineraryItem{DayNumber: dayOf(0)},
			back:    dbgen.ItineraryItem{DayNumber: dayOf(2)},
			want:    []string{bookingEvent, "Back"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			flight := dbgen.Booking{
				ID:          uuid.New(),
				Type:        "flight",
				Title:       "Night hop",
				StartTime:   timeOf(c.departs),
				Timezone:    pgtype.Text{String: c.zone, Valid: c.zone != ""},
				DetailsJson: []byte(fmt.Sprintf(legs, c.departs.Add(-4*time.Hour).Format("15:04:05"))),
			}
			for item, title := range map[*dbgen.ItineraryItem]string{&c.out: "Out", &c.back: "Back"} {
				item.ID = uuid.New()
				item.Type = textOf("flight")
				item.Title = textOf(title)
				item.BookingID = pgtype.UUID{Bytes: flight.ID, Valid: true}
			}

			events := exportedEvents(t, trip, []dbgen.ItineraryItem{c.out, c.back}, []dbgen.Booking{flight})

			if len(events) != len(c.want) {
				t.Errorf("got %d events, want %v: %v", len(events), c.want, events)
			}
			for _, summary := range c.want {
				if events[summary] == nil {
					t.Errorf("no event called %q in %v", summary, events)
				}
			}
		})
	}
}

// Ottawa to London, on to Tokyo, and home: the booking's own event is the
// first of the three, so its items are judged against the second's departure.
func TestGenerateICS_ThreeJourneyBookingStandsInForItsFirstJourney(t *testing.T) {
	trip := &dbgen.Trip{ID: uuid.New(), Title: "Round the world"}
	const legs = `{"legs": [
		{"departure_airport": "YOW", "arrival_airport": "LHR", "departure_time": "2027-05-01T20:00:00", "arrival_time": "2027-05-02T08:00:00", "departure_timezone": "America/Toronto"},
		{"departure_airport": "LHR", "arrival_airport": "NRT", "departure_time": "2027-05-06T12:00:00", "arrival_time": "2027-05-07T08:00:00", "departure_timezone": "Europe/London"},
		{"departure_airport": "NRT", "arrival_airport": "YOW", "departure_time": "2027-05-12T17:00:00", "arrival_time": "2027-05-12T16:30:00", "departure_timezone": "Asia/Tokyo"}
	]}`
	const bookingEvent = "[Flight] Round the world"
	toLondon := time.Date(2027, 5, 2, 0, 0, 0, 0, time.UTC)
	toTokyo := time.Date(2027, 5, 6, 11, 0, 0, 0, time.UTC)
	home := time.Date(2027, 5, 12, 8, 0, 0, 0, time.UTC)

	cases := []struct {
		name          string
		bookingStarts time.Time
		firstItem     pgtype.Timestamptz
		want          []string
	}{
		{"first journey left out", toLondon, pgtype.Timestamptz{}, []string{bookingEvent, "To Tokyo", "Home"}},
		{"first journey at its departure", toLondon, timeOf(toLondon), []string{"To London", "To Tokyo", "Home"}},
		{"first journey moved an hour", toLondon, timeOf(toLondon.Add(time.Hour)), []string{"To London", "To Tokyo", "Home"}},
		// The booking's event would be a second copy at the same instant.
		{"booking stored as starting when the second journey leaves, and its item with it", toTokyo, timeOf(toTokyo), []string{"To London", "To Tokyo", "Home"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			flight := dbgen.Booking{
				ID:          uuid.New(),
				Type:        "flight",
				Title:       "Round the world",
				StartTime:   timeOf(c.bookingStarts),
				DetailsJson: []byte(legs),
			}
			var items []dbgen.ItineraryItem
			for title, start := range map[string]pgtype.Timestamptz{"To London": c.firstItem, "To Tokyo": timeOf(toTokyo), "Home": timeOf(home)} {
				items = append(items, dbgen.ItineraryItem{
					ID:        uuid.New(),
					Type:      textOf("flight"),
					Title:     textOf(title),
					StartTime: start,
					BookingID: pgtype.UUID{Bytes: flight.ID, Valid: true},
				})
			}

			events := exportedEvents(t, trip, items, []dbgen.Booking{flight})

			if len(events) != len(c.want) {
				t.Errorf("got %d events, want %v: %v", len(events), c.want, events)
			}
			for _, summary := range c.want {
				if events[summary] == nil {
					t.Errorf("no event called %q in %v", summary, events)
				}
			}
		})
	}
}

// One flight, one item: an item whose time was changed must not bring the
// booking back as a second copy.
func TestGenerateICS_OneWayBookingIsCoveredByItsItemWhateverItsTime(t *testing.T) {
	trip := &dbgen.Trip{ID: uuid.New(), Title: "East"}
	flight := dbgen.Booking{
		ID:        uuid.New(),
		Type:      "flight",
		Title:     "LAX to JFK",
		StartTime: timeOf(time.Date(2027, 3, 13, 21, 0, 0, 0, time.UTC)),
		DetailsJson: []byte(`{"legs": [
			{"departure_airport": "LAX", "arrival_airport": "ORD", "departure_time": "2027-03-13T13:00:00", "arrival_time": "2027-03-13T19:05:00", "departure_timezone": "America/Los_Angeles"},
			{"departure_airport": "ORD", "arrival_airport": "JFK", "departure_time": "2027-03-13T20:10:00", "arrival_time": "2027-03-13T23:30:00", "departure_timezone": "America/Chicago"}
		]}`),
	}
	items := []dbgen.ItineraryItem{{
		ID:        uuid.New(),
		Type:      textOf("flight"),
		Title:     textOf("Fly east"),
		StartTime: timeOf(time.Date(2027, 3, 20, 21, 0, 0, 0, time.UTC)),
		BookingID: pgtype.UUID{Bytes: flight.ID, Valid: true},
	}}

	events := exportedEvents(t, trip, items, []dbgen.Booking{flight})

	if len(events) != 1 || events["Fly east"] == nil {
		t.Errorf("got events %v, want only the item", events)
	}
}
