package booking

import (
	"context"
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
			flight := `{"type": "flight", "provider": "Air Canada", "start_time": "2027-03-20T09:00:00",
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
