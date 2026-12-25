package booking

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func TestParseBookingTime(t *testing.T) {
	cases := []struct {
		name, in, tz string
		want         string // RFC 3339 in UTC; "" means not parseable
	}{
		{"rfc3339 keeps its offset", "2027-03-20T15:00:00-06:00", "Asia/Tokyo", "2027-03-20T21:00:00Z"},
		{"local time in the booking's zone", "2027-03-20T15:00:00", "America/Mexico_City", "2027-03-20T21:00:00Z"},
		{"local time without seconds", "2027-03-20T15:00", "America/Mexico_City", "2027-03-20T21:00:00Z"},
		{"space separator", "2027-03-20 15:00", "America/Mexico_City", "2027-03-20T21:00:00Z"},
		{"date only is local midnight", "2027-03-20", "America/Mexico_City", "2027-03-20T06:00:00Z"},
		{"rfc3339 needs no zone", "2027-03-20T15:00:00Z", "", "2027-03-20T15:00:00Z"},
		{"local time without a zone", "2027-03-20T15:00:00", "", ""},
		{"local time in an unknown zone", "2027-03-20T15:00:00", "CST", ""},
		{"local time in the server's zone", "2027-03-20T15:00:00", "Local", ""},
		{"surrounding space", " 2027-03-20T15:00:00Z ", "", "2027-03-20T15:00:00Z"},
		{"empty", "", "America/Mexico_City", ""},
		{"prose", "March 20th at 3pm", "America/Mexico_City", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := parseBookingTime(c.in, c.tz)
			if c.want == "" {
				if ok {
					t.Fatalf("parsed %q as %v, want no time", c.in, got)
				}
				return
			}
			if !ok {
				t.Fatalf("%q in %q did not parse", c.in, c.tz)
			}
			if s := got.UTC().Format(time.RFC3339); s != c.want {
				t.Errorf("got %s, want %s", s, c.want)
			}
		})
	}
}

// The shape GLM returns: an offset-less local time plus a separate zone.
const localTimeBooking = `{
	"type": "hotel",
	"confirmation_code": "HY123",
	"provider": "Hyatt",
	"title": "Hyatt Regency Mexico City",
	"start_time": "2027-03-20T15:00:00",
	"end_time": "2027-03-23T12:00:00",
	"timezone": "America/Mexico_City"
}`

func wantUTC(t *testing.T, field string, got time.Time, valid bool, want string) {
	t.Helper()
	if !valid {
		t.Errorf("%s: not set, want %s", field, want)
		return
	}
	if s := got.UTC().Format(time.RFC3339); s != want {
		t.Errorf("%s: got %s, want %s", field, s, want)
	}
}

func TestIngest_LocalTimesAreStoredOnCreate(t *testing.T) {
	q := &stubQueries{tb: t,
		findBookingByConfirmationCodeFn: func(context.Context, dbgen.FindBookingByConfirmationCodeParams) (dbgen.Booking, error) {
			return dbgen.Booking{}, pgx.ErrNoRows
		},
		findBookingFuzzyFn: func(context.Context, dbgen.FindBookingFuzzyParams) (dbgen.Booking, error) {
			return dbgen.Booking{}, pgx.ErrNoRows
		},
		createBookingForOwnerOrEditorFn: func(_ context.Context, arg dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
			wantUTC(t, "StartTime", arg.StartTime.Time, arg.StartTime.Valid, "2027-03-20T21:00:00Z")
			wantUTC(t, "EndTime", arg.EndTime.Time, arg.EndTime.Valid, "2027-03-23T18:00:00Z")
			return dbgen.Booking{ID: uuid.New(), Type: "hotel"}, nil
		},
	}
	svc := newTestService(q, &stubAIProvider{tb: t, chatStream: streamingResponse(localTimeBooking)})
	if _, err := svc.IngestEmail(context.Background(), uuid.New(), uuid.New().String(), "", "raw"); err != nil {
		t.Fatal(err)
	}
	if len(q.createBookingCalls) != 1 {
		t.Fatalf("CreateBooking called %d times, want 1", len(q.createBookingCalls))
	}
}

// A re-import of a booking stored without times fills them in.
func TestIngest_LocalTimesAreStoredOnMerge(t *testing.T) {
	existingID := uuid.New()
	merged := false
	q := &stubQueries{tb: t,
		findBookingByConfirmationCodeFn: func(context.Context, dbgen.FindBookingByConfirmationCodeParams) (dbgen.Booking, error) {
			return dbgen.Booking{ID: existingID, Type: "hotel"}, nil
		},
		mergeBookingFn: func(_ context.Context, arg dbgen.MergeBookingParams) (dbgen.Booking, error) {
			merged = true
			wantUTC(t, "StartTime", arg.StartTime.Time, arg.StartTime.Valid, "2027-03-20T21:00:00Z")
			wantUTC(t, "EndTime", arg.EndTime.Time, arg.EndTime.Valid, "2027-03-23T18:00:00Z")
			return dbgen.Booking{ID: existingID, Type: "hotel"}, nil
		},
	}
	svc := newTestService(q, &stubAIProvider{tb: t, chatStream: streamingResponse(localTimeBooking)})
	if _, err := svc.IngestEmail(context.Background(), uuid.New(), uuid.New().String(), "", "raw"); err != nil {
		t.Fatal(err)
	}
	if !merged {
		t.Fatal("MergeBooking was not called")
	}
}

func TestIngest_LocalTimeReachesFuzzyMatch(t *testing.T) {
	const noCode = `{"type": "hotel", "provider": "Hyatt", "start_time": "2027-03-20T15:00:00", "timezone": "America/Mexico_City"}`
	looked := false
	q := &stubQueries{tb: t,
		findBookingFuzzyFn: func(_ context.Context, arg dbgen.FindBookingFuzzyParams) (dbgen.Booking, error) {
			looked = true
			wantUTC(t, "fuzzy StartTime", arg.StartTime.Time, arg.StartTime.Valid, "2027-03-20T21:00:00Z")
			return dbgen.Booking{}, pgx.ErrNoRows
		},
		createBookingForOwnerOrEditorFn: func(context.Context, dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
			return dbgen.Booking{ID: uuid.New(), Type: "hotel"}, nil
		},
	}
	svc := newTestService(q, &stubAIProvider{tb: t, chatStream: streamingResponse(noCode)})
	if _, err := svc.IngestText(context.Background(), uuid.New(), uuid.New().String(), "", "raw"); err != nil {
		t.Fatal(err)
	}
	if !looked {
		t.Error("a local start_time skipped the fuzzy match")
	}
}

func TestIngest_FlightArrivalNeedsAnOffset(t *testing.T) {
	cases := []struct {
		name, endTime string
		want          string // "" means end_time stays unset
	}{
		{"local arrival is in an unknown zone", "2027-03-20T15:30:00", ""},
		{"arrival with its own offset", "2027-03-20T15:30:00-06:00", "2027-03-20T21:30:00Z"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			flight := `{"type": "flight", "provider": "Air Canada", "start_time": "2027-03-20T09:00:00", "details": {"flight_number": "AC 1"},
				"end_time": "` + c.endTime + `", "timezone": "America/Vancouver"}`
			q := &stubQueries{tb: t,
				findBookingFuzzyFn: func(context.Context, dbgen.FindBookingFuzzyParams) (dbgen.Booking, error) {
					return dbgen.Booking{}, pgx.ErrNoRows
				},
				createBookingForOwnerOrEditorFn: func(_ context.Context, arg dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
					wantUTC(t, "StartTime", arg.StartTime.Time, arg.StartTime.Valid, "2027-03-20T16:00:00Z")
					if c.want == "" {
						if arg.EndTime.Valid {
							t.Errorf("EndTime: got %v, want unset", arg.EndTime.Time)
						}
					} else {
						wantUTC(t, "EndTime", arg.EndTime.Time, arg.EndTime.Valid, c.want)
					}
					return dbgen.Booking{ID: uuid.New(), Type: "flight"}, nil
				},
			}
			svc := newTestService(q, &stubAIProvider{tb: t, chatStream: streamingResponse(flight)})
			if _, err := svc.IngestText(context.Background(), uuid.New(), uuid.New().String(), "", "raw"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Two hotels of one chain a few days apart, booked separately.
func TestIngest_DifferentConfirmationCodesNeverFuzzyMerge(t *testing.T) {
	const second = `{"type": "hotel", "confirmation_code": "OAX-2", "provider": "Hyatt",
		"start_time": "2027-03-23T15:00:00", "timezone": "America/Mexico_City"}`
	q := &stubQueries{tb: t,
		findBookingByConfirmationCodeFn: func(context.Context, dbgen.FindBookingByConfirmationCodeParams) (dbgen.Booking, error) {
			return dbgen.Booking{}, pgx.ErrNoRows
		},
		findBookingFuzzyFn: func(context.Context, dbgen.FindBookingFuzzyParams) (dbgen.Booking, error) {
			return dbgen.Booking{
				ID: uuid.New(), Type: "hotel",
				Provider:         pgtype.Text{String: "Hyatt", Valid: true},
				ConfirmationCode: pgtype.Text{String: "CDMX-1", Valid: true},
			}, nil
		},
		mergeBookingFn: func(context.Context, dbgen.MergeBookingParams) (dbgen.Booking, error) {
			t.Error("merged a booking with a different confirmation code")
			return dbgen.Booking{}, nil
		},
		createBookingForOwnerOrEditorFn: func(context.Context, dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
			return dbgen.Booking{ID: uuid.New(), Type: "hotel"}, nil
		},
	}
	svc := newTestService(q, &stubAIProvider{tb: t, chatStream: streamingResponse(second)})
	if _, err := svc.IngestEmail(context.Background(), uuid.New(), uuid.New().String(), "", "raw"); err != nil {
		t.Fatal(err)
	}
	if len(q.createBookingCalls) != 1 {
		t.Errorf("CreateBooking called %d times, want 1", len(q.createBookingCalls))
	}
}

func TestFuzzyMatch_SameCodeDifferentCaseStillMerges(t *testing.T) {
	const reForward = `{"type": "hotel", "confirmation_code": " hy123 ", "provider": "Hyatt",
		"start_time": "2027-03-20T15:00:00", "timezone": "America/Mexico_City"}`
	merged := false
	q := &stubQueries{tb: t,
		findBookingByConfirmationCodeFn: func(context.Context, dbgen.FindBookingByConfirmationCodeParams) (dbgen.Booking, error) {
			return dbgen.Booking{}, pgx.ErrNoRows
		},
		findBookingFuzzyFn: func(context.Context, dbgen.FindBookingFuzzyParams) (dbgen.Booking, error) {
			return dbgen.Booking{
				ID: uuid.New(), Type: "hotel",
				Provider:         pgtype.Text{String: "Hyatt", Valid: true},
				ConfirmationCode: pgtype.Text{String: "HY123", Valid: true},
			}, nil
		},
		mergeBookingFn: func(_ context.Context, arg dbgen.MergeBookingParams) (dbgen.Booking, error) {
			merged = true
			return dbgen.Booking{ID: arg.ID, Type: "hotel"}, nil
		},
	}
	svc := newTestService(q, &stubAIProvider{tb: t, chatStream: streamingResponse(reForward)})
	if _, err := svc.IngestEmail(context.Background(), uuid.New(), uuid.New().String(), "", "raw"); err != nil {
		t.Fatal(err)
	}
	if !merged {
		t.Error("the same code in another case was treated as a different booking")
	}
}

func TestTimesFromLegs(t *testing.T) {
	legsJSON := func(legs []FlightLeg) json.RawMessage {
		b, err := json.Marshal(FlightDetails{Legs: legs})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	noZones := make([]FlightLeg, len(cancunLegs))
	for i, l := range cancunLegs {
		l.DepartureTimezone = ""
		noZones[i] = l
	}
	lateFromCancun := []FlightLeg{
		{DepartureAirport: "CUN", ArrivalAirport: "YYZ", DepartureTime: "2027-03-13T22:00:00", ArrivalTime: "2027-03-14T03:25:00", DepartureTimezone: "America/Cancun"},
		{DepartureAirport: "YYZ", ArrivalAirport: "YOW", DepartureTime: "2027-03-14T07:00:00", ArrivalTime: "2027-03-14T08:05:00", DepartureTimezone: "America/Toronto"},
	}

	cases := []struct {
		name               string
		in                 ParsedBooking
		start, end, wantTZ string
	}{
		{
			name:  "no top-level time or zone: the outbound's departure and arrival",
			in:    ParsedBooking{Type: "flight", Details: legsJSON(cancunLegs)},
			start: "2027-03-13T11:10:00Z", end: "2027-03-13T17:40:00Z", wantTZ: "America/Toronto",
		},
		{
			name:  "top-level local time with no zone",
			in:    ParsedBooking{Type: "flight", StartTime: "2027-03-13T06:10:00", EndTime: "2027-03-13T12:40:00", Details: legsJSON(cancunLegs)},
			start: "2027-03-13T11:10:00Z", end: "2027-03-13T17:40:00Z", wantTZ: "America/Toronto",
		},
		{
			name:  "evening departure keeps its own zone",
			in:    ParsedBooking{Type: "flight", Details: legsJSON(lateFromCancun)},
			start: "2027-03-14T03:00:00Z", wantTZ: "America/Cancun",
		},
		{
			name:  "a leg with no zone is read in the booking's",
			in:    ParsedBooking{Type: "flight", Timezone: "America/Toronto", Details: legsJSON(noZones)},
			start: "2027-03-13T11:10:00Z", wantTZ: "America/Toronto",
		},
		{
			name: "no zone anywhere: no time",
			in:   ParsedBooking{Type: "flight", StartTime: "2027-03-13T06:10:00", Details: legsJSON(noZones)},
		},
		{
			name:  "a readable top-level time is kept",
			in:    ParsedBooking{Type: "flight", StartTime: "2027-03-13T06:00:00", Timezone: "America/Halifax", Details: legsJSON(cancunLegs)},
			start: "2027-03-13T10:00:00Z", end: "2027-03-13T17:40:00Z", wantTZ: "America/Halifax",
		},
		{
			name: "an arrival with its own offset needs no zone",
			in: ParsedBooking{Type: "flight", Details: legsJSON([]FlightLeg{
				{DepartureAirport: "CUN", ArrivalAirport: "YYZ", DepartureTime: "2027-03-13T22:00:00", ArrivalTime: "2027-03-14T03:25:00-04:00", DepartureTimezone: "America/Cancun"},
			})},
			start: "2027-03-14T03:00:00Z", end: "2027-03-14T07:25:00Z", wantTZ: "America/Cancun",
		},
		{
			name: "a connection with no arrival time may be the return: no end",
			in: ParsedBooking{Type: "flight", Details: legsJSON([]FlightLeg{
				{DepartureAirport: "YOW", ArrivalAirport: "CUN", DepartureTime: "2027-03-13T09:05:00", DepartureTimezone: "America/Toronto"},
				{DepartureAirport: "CUN", ArrivalAirport: "YOW", DepartureTime: "2027-03-21T13:55:00", ArrivalTime: "2027-03-21T19:20:00", DepartureTimezone: "America/Cancun"},
			})},
			start: "2027-03-13T14:05:00Z", wantTZ: "America/Toronto",
		},
		{
			name:  "a readable top-level end is kept too",
			in:    ParsedBooking{Type: "flight", StartTime: "2027-03-13T06:00:00", EndTime: "2027-03-13T13:00:00-03:00", Timezone: "America/Halifax", Details: legsJSON(cancunLegs)},
			start: "2027-03-13T10:00:00Z", end: "2027-03-13T16:00:00Z", wantTZ: "America/Halifax",
		},
		{
			name: "an arrival that is not after the departure is no end",
			in: ParsedBooking{Type: "flight", Details: legsJSON([]FlightLeg{
				{DepartureAirport: "CDG", ArrivalAirport: "LYS", DepartureTime: "2027-06-10T10:00:00+02:00", ArrivalTime: "2027-06-10T08:00:00+02:00"},
			})},
			start: "2027-06-10T08:00:00Z",
		},
		{
			name: "nor is one more than two days after it: a return the legs could not be split at",
			in: ParsedBooking{Type: "flight", Details: legsJSON([]FlightLeg{
				{DepartureAirport: "CDG", ArrivalAirport: "LYS", DepartureTime: "2027-06-10T10:00:00+02:00", ArrivalTime: "2027-06-12T10:00:01+02:00"},
			})},
			start: "2027-06-10T08:00:00Z",
		},
		{
			name: "two days to the second is one",
			in: ParsedBooking{Type: "flight", Details: legsJSON([]FlightLeg{
				{DepartureAirport: "CDG", ArrivalAirport: "LYS", DepartureTime: "2027-06-10T10:00:00+02:00", ArrivalTime: "2027-06-12T10:00:00+02:00"},
			})},
			start: "2027-06-10T08:00:00Z", end: "2027-06-12T08:00:00Z",
		},
		{
			name: "legs out of order do not say which is first",
			in:   ParsedBooking{Type: "flight", Details: legsJSON([]FlightLeg{cancunLegs[2], cancunLegs[3], cancunLegs[0], cancunLegs[1]})},
		},
		{
			name: "legs of another kind of booking are not read",
			in:   ParsedBooking{Type: "train", Details: legsJSON(cancunLegs)},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := c.in
			timesFromLegs(&p)
			if p.Timezone != c.wantTZ {
				t.Errorf("timezone = %q, want %q", p.Timezone, c.wantTZ)
			}
			for _, f := range []struct {
				field string
				got   pgtype.Timestamptz
				want  string
			}{
				{"start", bookingTimestamptz(p.StartTime, p.Timezone), c.start},
				{"end", bookingTimestamptz(p.EndTime, endTimezone(&p)), c.end},
			} {
				if f.want == "" {
					if f.got.Valid {
						t.Errorf("%s = %s, want none", f.field, f.got.Time.UTC().Format(time.RFC3339))
					}
					continue
				}
				wantUTC(t, f.field, f.got.Time, f.got.Valid, f.want)
			}
		})
	}
}

func TestIngest_FlightTimesFallBackToItsLegs(t *testing.T) {
	details, err := json.Marshal(FlightDetails{Legs: cancunLegs})
	if err != nil {
		t.Fatal(err)
	}
	parsed := `{"type": "flight", "confirmation_code": "QX7RTM", "details": ` + string(details) + `}`
	q := &stubQueries{tb: t,
		findBookingByConfirmationCodeFn: func(context.Context, dbgen.FindBookingByConfirmationCodeParams) (dbgen.Booking, error) {
			return dbgen.Booking{}, pgx.ErrNoRows
		},
		findBookingFuzzyFn: func(_ context.Context, arg dbgen.FindBookingFuzzyParams) (dbgen.Booking, error) {
			wantUTC(t, "fuzzy StartTime", arg.StartTime.Time, arg.StartTime.Valid, "2027-03-13T11:10:00Z")
			return dbgen.Booking{}, pgx.ErrNoRows
		},
		createBookingForOwnerOrEditorFn: func(_ context.Context, arg dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
			wantUTC(t, "StartTime", arg.StartTime.Time, arg.StartTime.Valid, "2027-03-13T11:10:00Z")
			wantUTC(t, "EndTime", arg.EndTime.Time, arg.EndTime.Valid, "2027-03-13T17:40:00Z")
			if arg.Timezone.String != "America/Toronto" {
				t.Errorf("Timezone = %q, want America/Toronto", arg.Timezone.String)
			}
			return dbgen.Booking{ID: uuid.New(), Type: "flight"}, nil
		},
	}
	svc := newTestService(q, &stubAIProvider{tb: t, chatStream: streamingResponse(parsed)})
	if _, err := svc.IngestText(context.Background(), uuid.New(), uuid.New().String(), "", "raw"); err != nil {
		t.Fatal(err)
	}
	if len(q.createBookingCalls) != 1 {
		t.Fatalf("CreateBooking called %d times, want 1", len(q.createBookingCalls))
	}
}

// The start and the first leg are one departure, and either may have come with
// no time of day.
func TestTimesFromLegs_TheOneWithATimeCounts(t *testing.T) {
	for _, tc := range []struct{ start, zone, leg, wantStart, wantLeg string }{
		{"2027-03-13", "America/Toronto", "2027-03-13T08:00", "2027-03-13T08:00", "2027-03-13T08:00"},
		{"2027-02-05", "America/Toronto", "2027-03-13T08:00", "2027-03-13T08:00", "2027-03-13T08:00"},
		{"2027-03-13T08:00", "America/Toronto", "2027-03-13", "2027-03-13T08:00", "2027-03-13T08:00"},
		{"2027-03-13T13:00:00Z", "America/Toronto", "2027-03-13", "2027-03-13T13:00:00Z", "2027-03-13T08:00"},
		{"2027-02-05T08:00", "America/Toronto", "2027-03-13", "2027-02-05T08:00", "2027-03-13"},
		{"2027-03-13", "America/Toronto", "2027-03-13", "2027-03-13", "2027-03-13"},
		{"2027-03-13", "America/Toronto", "Saturday", "2027-03-13", "Saturday"},
	} {
		p := ParsedBooking{Type: "flight", StartTime: tc.start, Timezone: tc.zone, Details: withLegs(nil, []FlightLeg{{DepartureTime: tc.leg}}, false)}
		timesFromLegs(&p)
		if got := flightLegs("flight", p.Details)[0].DepartureTime; p.StartTime != tc.wantStart || got != tc.wantLeg {
			t.Errorf("%s and leg %s: %s and %s, want %s and %s", tc.start, tc.leg, p.StartTime, got, tc.wantStart, tc.wantLeg)
		}
	}
}

// The parser gives the zone of the arrival as the booking's now and then.
func TestTimesFromLegs_TheLegKnowsItsZone(t *testing.T) {
	for _, tc := range []struct{ start, zone, legZone, wantZone, want string }{
		{"2027-07-13T09:25", "America/Cancun", "America/Toronto", "America/Toronto", "13:25"},
		{"2027-07-13T09:25:00", "", "America/Toronto", "America/Toronto", "13:25"},
		{"2027-07-13T10:25", "America/Cancun", "America/Toronto", "America/Cancun", "15:25"},
		{"2027-07-13T09:25", "America/Cancun", "", "America/Cancun", "14:25"},
		{"2027-07-13T09:25-04:00", "", "nowhere", "", "13:25"},
	} {
		p := ParsedBooking{Type: "flight", StartTime: tc.start, Timezone: tc.zone, Details: withLegs(nil, []FlightLeg{{DepartureTime: "2027-07-13T09:25", DepartureTimezone: tc.legZone}}, false)}
		timesFromLegs(&p)
		if got, ok := parseBookingTime(p.StartTime, p.Timezone); !ok || got.UTC().Format("15:04") != tc.want || p.Timezone != tc.wantZone {
			t.Errorf("%s in %q, its leg in %q: %s %s, want %s in %q", tc.start, tc.zone, tc.legZone, p.StartTime, p.Timezone, tc.want, tc.wantZone)
		}
	}
}

// A mail's date alone is no news of a time the booking has.
func TestKeepKnownTimes(t *testing.T) {
	at := func(s string) pgtype.Timestamptz { return bookingTimestamptz(s, "America/Cancun") }
	hotel := dbgen.Booking{Type: "hotel", StartTime: at("2027-03-13T22:00"), EndTime: at("2027-03-20T11:00"), Timezone: pgtype.Text{String: "America/Cancun", Valid: true}}
	for _, tc := range []struct{ start, end, wantStart, wantEnd string }{
		{"2027-03-13", "2027-03-20", "", ""},
		{"2027-03-14", "2027-03-21", "2027-03-14", "2027-03-21"},
		{"2027-03-13T16:00", "2027-03-20T12:00", "2027-03-13T16:00", "2027-03-20T12:00"},
	} {
		p := ParsedBooking{Type: "hotel", StartTime: tc.start, EndTime: tc.end, Timezone: "America/Cancun"}
		keepKnownTimes(hotel, &p)
		if p.StartTime != tc.wantStart || p.EndTime != tc.wantEnd {
			t.Errorf("%s to %s: takes %q to %q, want %q to %q", tc.start, tc.end, p.StartTime, p.EndTime, tc.wantStart, tc.wantEnd)
		}
	}
	// In the mail's zone where the booking has none.
	hotel.Timezone.Valid, hotel.Timezone.String = false, ""
	p := ParsedBooking{Type: "hotel", StartTime: "2027-03-13", Timezone: "America/Cancun"}
	if keepKnownTimes(hotel, &p); p.StartTime != "" {
		t.Errorf("takes %q", p.StartTime)
	}
	p = ParsedBooking{Type: "hotel", StartTime: "2027-03-13", Timezone: "America/Cancun"}
	if keepKnownTimes(dbgen.Booking{Type: "hotel"}, &p); p.StartTime == "" {
		t.Error("a booking with no start did not take one")
	}
}

func TestAsBooked(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		mail                 ParsedBooking
		wantStart, wantLeg   string
		wantArrival, wantEnd string
	}{
		{"a flight on a date", ParsedBooking{Type: "flight", StartTime: "2027-03-13", EndTime: "2027-03-14", Timezone: "UTC", Details: []byte(`{"flight_number":"M1"}`)}, "", "2027-03-13", "2027-03-14", "2027-03-14"},
		{"a flight with a time", ParsedBooking{Type: "flight", StartTime: "2027-03-13T08:00", Details: []byte(`{"flight_number":"M1"}`)}, "2027-03-13T08:00", "", "", ""},
		{"legs with a date of their own", ParsedBooking{Type: "flight", StartTime: "2027-03-12", Details: []byte(`{"legs":[{"departure_time":"2027-03-13"}]}`)}, "", "2027-03-13", "", ""},
		{"legs with no date", ParsedBooking{Type: "flight", StartTime: "2027-03-12", Details: []byte(`{"legs":[{"flight_number":"M1","arrival_time":"2027-03-13"}]}`)}, "", "2027-03-12", "2027-03-13", ""},
		{"a receipt", ParsedBooking{Type: "flight", StartTime: "2027-02-05T10:00", EndTime: "2027-02-05T11:00Z"}, "", "", "", ""},
		{"a hotel", ParsedBooking{Type: "hotel", StartTime: "2027-03-13", EndTime: "2027-03-14"}, "2027-03-13", "", "", "2027-03-14"},
	} {
		got := tc.mail.asBooked()
		var leg FlightLeg
		if legs := flightLegs(got.Type, got.Details); len(legs) > 0 {
			leg = legs[0]
		}
		if got.StartTime != tc.wantStart || got.EndTime != tc.wantEnd || leg.DepartureTime != tc.wantLeg || leg.ArrivalTime != tc.wantArrival {
			t.Errorf("%s: %q to %q, legs %s", tc.name, got.StartTime, got.EndTime, got.Details)
		}
	}
}

func TestLegTime_AnOffsetWithNoSeconds(t *testing.T) {
	if got, ok := legTime("2027-03-13T08:00-05:00"); !ok || got.Hour() != 8 {
		t.Errorf("read as %v, %v", got, ok)
	}
	if got, ok := parseBookingTime("2027-03-13T08:00-05:00", ""); !ok || got.UTC().Hour() != 13 {
		t.Errorf("read as %v, %v", got, ok)
	}
}
