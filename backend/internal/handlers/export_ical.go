package handlers

import (
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/clock"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// ICalExportHandler handles iCal/ICS export of trip itineraries.
type ICalExportHandler struct {
	tripSvc *trip.Service
	authSvc *auth.Service
	queries *dbgen.Queries
}

// NewICalExportHandler creates a new ICalExportHandler.
func NewICalExportHandler(tripSvc *trip.Service, authSvc *auth.Service, pool *pgxpool.Pool) *ICalExportHandler {
	return &ICalExportHandler{
		tripSvc: tripSvc,
		authSvc: authSvc,
		queries: dbgen.New(pool),
	}
}

// HandleExportICal handles GET /api/trips/{id}/export/ical.
// Returns an ICS file of the trip's itinerary items and bookings that have a
// date of their own; see GenerateICS.
func (h *ICalExportHandler) HandleExportICal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	userID, ok := authenticateRESTRequest(r, h.authSvc)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	// Extract trip ID from URL path: /api/trips/{id}/export/ical
	tripID, ok := parseTripIDFromExportPath(r.URL.Path)
	if !ok {
		http.Error(w, "invalid trip ID", http.StatusBadRequest)
		return
	}

	t, _, err := h.tripSvc.Authorize(r.Context(), userID, tripID, trip.RoleViewer)
	if err != nil {
		writeTripErr(w, r, "ical export: authorize", err, "access denied")
		return
	}

	// Load itinerary items
	items, err := h.tripSvc.GetItinerary(r.Context(), tripID)
	if err != nil {
		slog.Error("ical export: failed to load itinerary", "trip_id", tripID, "error", err)
		http.Error(w, "failed to load itinerary", http.StatusInternalServerError)
		return
	}

	// Load bookings
	bookings, err := h.queries.ListBookingsByTrip(r.Context(), dbgen.ListBookingsByTripParams{
		TripID: uuidToPgtype(tripID),
		UserID: userID,
	})
	if err != nil {
		slog.Error("ical export: failed to load bookings", "trip_id", tripID, "error", err)
		http.Error(w, "failed to load bookings", http.StatusInternalServerError)
		return
	}

	ics := GenerateICS(t, items, bookings, time.Now())

	// Sanitize title for filename
	filename := sanitizeFilename(t.Title)

	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="trip-%s.ics"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(ics))
}

// parseTripIDFromExportPath extracts the trip UUID from a path like
// /api/trips/{id}/export/ical or /api/trips/{id}/export/pdf.
func parseTripIDFromExportPath(path string) (uuid.UUID, bool) {
	// Expected: /api/trips/<uuid>/export/{format}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	// parts: [api, trips, <uuid>, export, ical|pdf]
	if len(parts) < 5 || parts[0] != "api" || parts[1] != "trips" || parts[3] != "export" {
		return uuid.Nil, false
	}
	// Validate the export format
	switch parts[4] {
	case "ical", "pdf":
		// valid
	default:
		return uuid.Nil, false
	}
	id, err := uuid.Parse(parts[2])
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}

// GenerateICS produces an RFC 5545 iCalendar document from a trip's itinerary
// items and bookings, stamped at now. Only what has a date of its own goes on
// the calendar: a start time, or a day of a trip that has a start date.
// Anything else is left out, since any date given to it would be invented.
// The clock time of a planned item on such a day is read in the trip's zone;
// where the trip has none it is written floating, the same clock time in
// whatever zone the calendar is read.
func GenerateICS(t *dbgen.Trip, items []dbgen.ItineraryItem, bookings []dbgen.Booking, now time.Time) string {
	var b strings.Builder

	calName := t.Title
	if calName == "" {
		calName = "Toqui Trip"
	}

	b.WriteString("BEGIN:VCALENDAR\r\n")
	b.WriteString("VERSION:2.0\r\n")
	b.WriteString("PRODID:-//Toqui//Trip Export//EN\r\n")
	b.WriteString("CALSCALE:GREGORIAN\r\n")
	b.WriteString("METHOD:PUBLISH\r\n")
	writeICSLine(&b, "X-WR-CALNAME", calName)

	byID := make(map[uuid.UUID]*dbgen.Booking, len(bookings))
	for i := range bookings {
		byID[bookings[i].ID] = &bookings[i]
	}

	// A booking is not exported again beside the item that stands for it. One
	// whose item was left out still is: it may have a start time that its
	// unscheduled item lacks.
	covered := make(map[uuid.UUID]bool)
	for i := range items {
		var bk *dbgen.Booking
		if items[i].BookingID.Valid {
			bk = byID[items[i].BookingID.Bytes]
		}
		ev, ok := itineraryEvent(t, &items[i], bk)
		if !ok {
			continue
		}
		writeICSEvent(&b, ev, now)
		if bk != nil && standsForBooking(ev, bk) {
			covered[bk.ID] = true
		}
	}
	for i := range bookings {
		if covered[bookings[i].ID] {
			continue
		}
		if ev, ok := bookingEvent(&bookings[i]); ok {
			writeICSEvent(&b, ev, now)
		}
	}

	b.WriteString("END:VCALENDAR\r\n")
	return b.String()
}

// icsEvent is one VEVENT. A timed event whose end is not a later second than
// its start has no known end and is written with DTSTART alone, which RFC 5545
// reads as an event that ends when it starts.
type icsEvent struct {
	uid         string
	start, end  time.Time
	allDay      bool
	floating    bool
	summary     string
	description string
	location    string
}

func writeICSEvent(b *strings.Builder, ev icsEvent, now time.Time) {
	b.WriteString("BEGIN:VEVENT\r\n")
	writeICSLine(b, "UID", ev.uid)
	fmt.Fprintf(b, "DTSTAMP:%s\r\n", formatICSDateTime(now))
	at := formatICSDateTime
	if ev.floating {
		at = func(t time.Time) string { return t.Format("20060102T150405") }
	}
	switch {
	case ev.allDay:
		fmt.Fprintf(b, "DTSTART;VALUE=DATE:%s\r\n", ev.start.Format("20060102"))
		fmt.Fprintf(b, "DTEND;VALUE=DATE:%s\r\n", ev.start.AddDate(0, 0, 1).Format("20060102"))
	case ev.end.Unix() > ev.start.Unix():
		fmt.Fprintf(b, "DTSTART:%s\r\n", at(ev.start))
		fmt.Fprintf(b, "DTEND:%s\r\n", at(ev.end))
	default:
		fmt.Fprintf(b, "DTSTART:%s\r\n", at(ev.start))
	}
	writeICSLine(b, "SUMMARY", ev.summary)
	if ev.description != "" {
		writeICSLine(b, "DESCRIPTION", ev.description)
	}
	if ev.location != "" {
		writeICSLine(b, "LOCATION", ev.location)
	}
	b.WriteString("END:VEVENT\r\n")
}

// itineraryEvent builds the event for an itinerary item; bk is the booking
// the item was made from, or nil when that is not one of the exporter's own.
// ok is false for an item with no date of its own, or with nothing to call it.
func itineraryEvent(t *dbgen.Trip, item *dbgen.ItineraryItem, bk *dbgen.Booking) (ev icsEvent, ok bool) {
	ev.uid = item.ID.String() + "@toqui.travel"

	switch {
	case item.StartTime.Valid:
		ev.start = item.StartTime.Time
		ev.end = eventEnd(ev.start, item.EndTime, item.Type.String, bk)
	case t.StartDate.Valid && item.DayNumber.Valid && item.DayNumber.Int32 > 0:
		ev.start = t.StartDate.Time.AddDate(0, 0, int(item.DayNumber.Int32)-1)
		if item.LocalStartTime.Valid() {
			ev.start, ev.end, ev.floating = plannedTimes(t, item, ev.start)
		} else {
			ev.allDay = true
		}
	default:
		return ev, false
	}

	ev.summary = strings.TrimSpace(item.Title.String)
	if ev.summary == "" && bk != nil {
		ev.summary = firstNonBlank(bk.Title, bk.Provider.String)
	}
	if ev.summary == "" {
		ev.summary = eventTypeLabel(item.Type.String)
	}
	if ev.summary == "" {
		return ev, false
	}

	ev.description = item.Description.String
	return ev, true
}

// plannedTimes is when a planned item starts and ends on day; end is the zero
// time where it has none.
func plannedTimes(t *dbgen.Trip, item *dbgen.ItineraryItem, day time.Time) (start, end time.Time, floating bool) {
	zone, known := trip.LoadZone(t.Timezone.String)
	if !known {
		zone = time.UTC
	}
	on := func(days int, c clock.Time) time.Time {
		at := time.Date(day.Year(), day.Month(), day.Day()+days, 0, c.Minute(), 0, 0, zone)
		if clock.On(at) == c {
			return at
		}
		// The clocks skip c that night. RFC 5545 reads it by the offset before.
		_, offset := at.Add(-24 * time.Hour).Zone()
		return time.Date(day.Year(), day.Month(), day.Day()+days, 0, c.Minute(), -offset, 0, time.UTC).In(zone)
	}
	start = on(0, item.LocalStartTime)
	if item.LocalEndTime.Valid() {
		days := 0
		if item.LocalEndTime.Minute() <= item.LocalStartTime.Minute() {
			days = 1
		}
		end = on(days, item.LocalEndTime)
		if !end.After(start) {
			// A skipped start can be read as later than an end that is not skipped.
			end = start.Add(time.Duration(item.LocalEndTime.Minute()-item.LocalStartTime.Minute()+days*24*60) * time.Minute)
		}
	}
	return start, end, !known
}

// bookingEvent builds the event for a booking that has no itinerary item.
// ok is false for a booking with no start time, or with nothing to call it.
func bookingEvent(bk *dbgen.Booking) (ev icsEvent, ok bool) {
	if !bk.StartTime.Valid {
		return ev, false
	}
	ev.uid = bk.ID.String() + "@toqui.travel"
	ev.start = bk.StartTime.Time
	ev.end = eventEnd(ev.start, bk.EndTime, bk.Type, bk)

	name := firstNonBlank(bk.Title, bk.Provider.String)
	label := eventTypeLabel(bk.Type)
	switch {
	case name != "" && label != "":
		ev.summary = fmt.Sprintf("[%s] %s", label, name)
	case name != "":
		ev.summary = name
	case label != "":
		ev.summary = label
	default:
		return ev, false
	}

	var descParts []string
	if bk.Provider.Valid && bk.Provider.String != "" {
		descParts = append(descParts, "Provider: "+bk.Provider.String)
	}
	if bk.ConfirmationCode.Valid && bk.ConfirmationCode.String != "" {
		descParts = append(descParts, "Confirmation: "+bk.ConfirmationCode.String)
	}
	ev.description = strings.Join(descParts, "\n")

	if bk.Address.Valid && bk.Address.String != "" {
		ev.location = bk.Address.String
	} else if bk.DepartureLocation.Valid && bk.DepartureLocation.String != "" {
		ev.location = bk.DepartureLocation.String
		if bk.ArrivalLocation.Valid && bk.ArrivalLocation.String != "" {
			ev.location += " -> " + bk.ArrivalLocation.String
		}
	}
	return ev, true
}

// standsForBooking reports whether ev, the event of an item made from bk,
// takes the place of bk's own event. That event is the booking's first
// journey, so on a booking with a later journey only an item that falls
// before that journey departs replaces it: the return's item does not. A
// timed item is placed by its start, an all-day one by its date against the
// date on the ticket. A timed item that starts no later than the booking
// does is the first journey whatever the dates say: an evening departure west
// of Greenwich is already on the next day in UTC. With no later journey to
// read, any item of the booking replaces it, so that an item whose time was
// changed is never joined by a second copy of the same flight.
func standsForBooking(ev icsEvent, bk *dbgen.Booking) bool {
	later := booking.LaterJourneys(*bk)
	if len(later) == 0 {
		return true
	}
	if !ev.allDay && bk.StartTime.Valid && !ev.start.After(bk.StartTime.Time) {
		return true
	}
	// A journey is only split off at a departure that can be read, so
	// ticket is always set.
	leaves, hasInstant, ticket, _ := booking.JourneyDeparture(later[0])
	if !ev.allDay && hasInstant {
		return ev.start.Before(leaves)
	}
	day := ev.start.UTC()
	if zone, ok := booking.LoadZone(bk.Timezone.String); ok && !ev.allDay {
		day = day.In(zone)
	}
	const date = "20060102"
	return day.Format(date) < ticket.Format(date)
}

// eventEnd returns when an event starting at start ends, or the zero time
// when that is not known. own is the end time stored with the item or
// booking; bk is the booking behind it, if any. A flight's stored end is not
// taken on trust: see booking.FlightEnd.
func eventEnd(start time.Time, own pgtype.Timestamptz, typ string, bk *dbgen.Booking) time.Time {
	var flight dbgen.Booking
	if bk != nil {
		flight = *bk
	}
	if !strings.EqualFold(strings.TrimSpace(typ), "flight") && flight.Type != "flight" {
		if own.Valid {
			return own.Time
		}
		return time.Time{}
	}
	end, _ := booking.FlightEnd(flight, start, own)
	return end
}

// eventTypeLabel names an event by its type, e.g. "Car rental". The catch-all
// types name nothing. Item types are free text.
func eventTypeLabel(typ string) string {
	typ = strings.TrimSpace(strings.ReplaceAll(typ, "_", " "))
	switch strings.ToLower(typ) {
	case "", "other", "booking":
		return ""
	}
	first, size := utf8.DecodeRuneInString(typ)
	return string(unicode.ToUpper(first)) + typ[size:]
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// formatICSDateTime formats a time in iCalendar UTC datetime format.
func formatICSDateTime(t time.Time) string {
	return t.UTC().Format("20060102T150405Z")
}

// writeICSLine writes a property line with proper folding per RFC 5545.
// Lines exceeding 75 octets are folded with CRLF + space.
func writeICSLine(b *strings.Builder, property, value string) {
	// Escape special characters per RFC 5545
	value = escapeICSValue(value)

	line := property + ":" + value

	// RFC 5545 requires lines be no longer than 75 octets.
	// We fold at 73 to account for the CRLF.
	const maxLen = 73
	for len(line) > maxLen {
		// Never inside a character: a reader that decodes before unfolding cannot rejoin the halves.
		cut := maxLen
		for cut > 1 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		b.WriteString(line[:cut])
		b.WriteString("\r\n ")
		line = line[cut:]
	}
	b.WriteString(line)
	b.WriteString("\r\n")
}

// escapeICSValue escapes special characters in an ICS property value.
func escapeICSValue(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, ";", "\\;")
	s = strings.ReplaceAll(s, ",", "\\,")
	s = strings.ReplaceAll(s, "\n", "\\n")
	s = strings.ReplaceAll(s, "\r", "")
	return s
}

// sanitizeFilename removes or replaces characters unsafe for filenames.
func sanitizeFilename(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "export"
	}
	// Replace spaces and common separators with hyphens
	s = strings.ReplaceAll(s, " ", "-")
	// Remove anything that's not alphanumeric, hyphen, or underscore
	re := regexp.MustCompile(`[^a-zA-Z0-9\-_]`)
	s = re.ReplaceAllString(s, "")
	// Collapse multiple hyphens
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	s = strings.Trim(s, "-")
	if s == "" {
		return "export"
	}
	// Truncate to reasonable length
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

// uuidToPgtype converts a google/uuid to pgtype.UUID.
func uuidToPgtype(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
