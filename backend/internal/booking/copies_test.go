package booking

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func booked(kind, code, title, start, end string, with ...func(*dbgen.Booking)) dbgen.Booking {
	at := func(s string) pgtype.Timestamptz {
		t, err := time.Parse("2006-01-02T15:04", s)
		return pgtype.Timestamptz{Time: t, Valid: err == nil}
	}
	b := dbgen.Booking{ID: uuid.New(), UserID: uuid.New(), Type: kind, Title: title, StartTime: at(start), EndTime: at(end),
		ConfirmationCode: pgtype.Text{String: code, Valid: code != ""}, DetailsJson: json.RawMessage("{}")}
	for _, f := range with {
		f(&b)
	}
	return b
}

func mailed(day int) func(*dbgen.Booking) {
	return func(b *dbgen.Booking) {
		b.MailIssuedAt = pgtype.Timestamptz{Time: time.Date(2027, 1, day, 9, 0, 0, 0, time.UTC), Valid: true}
	}
}

func costing(cents int64) func(*dbgen.Booking) {
	return func(b *dbgen.Booking) { b.PriceCents = pgtype.Int8{Int64: cents, Valid: true} }
}

func details(s string) func(*dbgen.Booking) {
	return func(b *dbgen.Booking) { b.DetailsJson = json.RawMessage(s) }
}

func byHand(b *dbgen.Booking) { b.EditedByPerson = true }

func flying(number, leaves string) func(*dbgen.Booking) {
	return details(`{"flight_number":"` + number + `","legs":[{"flight_number":"` + number + `","departure_airport":"Ottawa (YOW)","arrival_airport":"Cancun (CUN)","departure_time":"` + leaves + `:00"}]}`)
}

func priorTo(bookings ...dbgen.Booking) map[uuid.UUID]dbgen.Booking {
	before := map[uuid.UUID]dbgen.Booking{}
	for _, b := range bookings {
		before[b.ID] = b
	}
	return before
}

// Two bookings, the second just imported.
func TestCopiesOf_ANewBooking(t *testing.T) {
	const in, out = "2027-05-10T15:00", "2027-05-14T11:00"
	room := func(with ...func(*dbgen.Booking)) dbgen.Booking {
		return booked("hotel", "H1", "Hotel Noma", in, out, with...)
	}
	flight := func(number, leaves string, with ...func(*dbgen.Booking)) dbgen.Booking {
		return booked("flight", "F1", "Flight", leaves, "", append(with, flying(number, leaves))...)
	}
	const morning, noon = "2027-05-10T08:00", "2027-05-10T12:00"
	for _, tc := range []struct {
		name          string
		first, second dbgen.Booking
		// shown is which of the two is, or 0 for both.
		shown int
	}{
		{"one hotel", room(), room(), 1},
		{"the code in another spelling", room(), booked("hotel", "h 1", "Noma Copenhagen", in, out), 1},
		{"check-in with no hour", room(), booked("vacation_rental", "H1", "Hotel Noma", "2027-05-10T00:00", "2027-05-14T00:00"), 1},
		{"no check-out in one", room(), booked("hotel", "H1", "Hotel Noma", in, ""), 1},
		{"another code", room(), booked("hotel", "H2", "Hotel Noma", in, out), 0},
		{"a code in one alone", room(), booked("hotel", "", "Hotel Noma", in, out), 0},
		{"other nights", room(), booked("hotel", "H1", "Hotel Noma", "2027-05-11T15:00", out), 0},
		{"another type under a package's code", room(), booked("activity", "H1", "Hotel Noma", in, out), 0},
		{"no codes, one name and time", booked("restaurant", "", "Noma", in, ""), booked("restaurant", "", "noma ", in, ""), 1},
		{"no codes, two names", booked("restaurant", "", "Noma", in, ""), booked("restaurant", "", "Geranium", in, ""), 0},
		{"no codes, two prices", booked("hotel", "", "Noma", in, out, costing(100)), booked("hotel", "", "Noma", in, out, costing(200)), 0},
		{"no codes and no dates", booked("other", "", "Insurance", "", ""), booked("other", "", "Insurance", "", ""), 0},
		{"two things of no type under a code", booked("other", "P1", "Lounge pass", in, ""), booked("other", "P1", "Insurance", in, ""), 0},
		{"two tours of a day under an agency's code", booked("tour", "P1", "Old town", "2027-05-10T00:00", ""), booked("activity", "P1", "Harbour", "2027-05-10T00:00", ""), 0},
		{"one tour told in two ways", booked("tour", "P1", "Old town", in, ""), booked("activity", "P1", "Old town walking tour", in, ""), 1},
		{"a cancellation alone", room(mailed(1)), booked("hotel", "H1", "Cancelled: Hotel Noma", in, out, mailed(2)), 0},
		{"a table an hour later", booked("restaurant", "R1", "Noma", in, ""), booked("restaurant", "R1", "Noma", "2027-05-10T16:00", ""), 0},

		{"one flight", flight("MA 1", morning), flight("MA1", morning), 1},
		{"another flight", flight("MA 1", morning), flight("MA 2", morning), 0},
		{"another time, with nothing to say which is newer", flight("MA 1", morning), flight("MA 1", noon), 0},
		{"moved by a later mail", flight("MA 1", morning, mailed(1)), flight("MA 1", noon, mailed(2)), 2},
		{"the mail from before it moved", flight("MA 1", noon, mailed(2)), flight("MA 1", morning, mailed(1)), 0},
		{"moved, but the first was edited", flight("MA 1", morning, mailed(1), byHand), flight("MA 1", noon, mailed(2)), 0},
		{"a flight and its receipt", flight("MA 1", morning), booked("flight", "F1", "Flight", "", ""), 0},
		{"a later mail that agrees", flight("MA 1", morning, mailed(1)), flight("MA 1", morning, mailed(2)), 1},
		{"other nights by a later mail", room(mailed(1)), booked("hotel", "H1", "Hotel Noma", "2027-05-11T15:00", out, mailed(2)), 0},
		{"a later mail with no check-out", room(mailed(1)), booked("hotel", "H1", "Hotel Noma", "2027-05-11T15:00", "", mailed(2)), 0},
		{"another hotel of a package by a later mail", room(mailed(1)), booked("hotel", "H1", "Hotel Tivoli", "2027-05-14T15:00", "2027-05-16T11:00", mailed(2)), 0},

		{"the rides of one transfer", booked("transfer", "T1", "Shuttle", in, "", details(`{"trips":[{"pickup_time":"2027-05-10T15:00:00"},{"pickup_time":"2027-05-14T09:00:00"}]}`)),
			booked("transfer", "T1", "Shuttle", in, "", details(`{"trips":[{"pickup_time":"2027-05-10T15:00:00"},{"pickup_time":"2027-05-14T10:00:00"}]}`)), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			both := []dbgen.Booking{tc.first, tc.second}
			made := bookingChange{booking: tc.second.ID, imported: true}
			copies := copiesOf(both, priorTo(both...), made)
			shown := 0
			if copies[tc.second.ID].shown == tc.first.ID {
				shown = 1
			} else if copies[tc.first.ID].shown == tc.second.ID {
				shown = 2
			}
			if shown != tc.shown || (shown == 0) != (len(copies) == 0) {
				t.Errorf("shown: %d, want %d (%v)", shown, tc.shown, copies)
			}
			tc.second.UserID = tc.first.UserID
			if own := copiesOf([]dbgen.Booking{tc.first, tc.second}, nil, made); len(own) != 0 {
				t.Errorf("two bookings of one person are copies: %v", own)
			}
		})
	}
}

// What a change to one of three bookings of a reservation does to the others,
// and that settling again with nothing changed changes nothing.
func TestCopiesOf_AChange(t *testing.T) {
	const in, out = "2027-05-10T15:00", "2027-05-14T11:00"
	first := booked("hotel", "H1", "Noma", in, out, mailed(1))
	copyOfFirst := func(outdated bool) dbgen.Booking {
		b := booked("hotel", "H1", "Noma", in, out, mailed(1))
		b.SameAs, b.Outdated = pgtype.UUID{Bytes: first.ID, Valid: true}, outdated
		return b
	}
	a, b := copyOfFirst(false), copyOfFirst(false)
	moved := func(b dbgen.Booking, changes ...func(*dbgen.Booking)) dbgen.Booking {
		b.StartTime.Time = b.StartTime.Time.Add(24 * time.Hour)
		return with(b, changes...)
	}
	retitled := func(title string) func(*dbgen.Booking) { return func(b *dbgen.Booking) { b.Title = title } }
	stale := copyOfFirst(true)
	copies := func(shown dbgen.Booking, outdated bool, of ...dbgen.Booking) map[uuid.UUID]copyOf {
		m := map[uuid.UUID]copyOf{}
		for _, b := range of {
			m[b.ID] = copyOf{shown.ID, outdated}
		}
		return m
	}
	for _, tc := range []struct {
		name string
		was  []dbgen.Booking
		now  dbgen.Booking
		want map[uuid.UUID]copyOf
	}{
		{"nothing", []dbgen.Booking{first, a, b}, a, copies(first, false, a, b)},
		{"a mail moves the one shown", []dbgen.Booking{first, a, b}, moved(first, mailed(2)), copies(first, true, a, b)},
		{"a mail moves a copy", []dbgen.Booking{first, a, b}, moved(a, mailed(2)), copies(a, true, first, b)},
		{"a mail with no date moves a copy", []dbgen.Booking{first, a}, moved(a, func(b *dbgen.Booking) { b.MailIssuedAt.Valid = false }), copies(a, true, first)},
		{"a mail cancels a copy", []dbgen.Booking{first, a, b}, with(a, retitled("Cancelled: Noma"), mailed(2)), copies(a, true, first, b)},
		{"a person moves a copy", []dbgen.Booking{first, a, b}, moved(a, byHand), copies(first, false, b)},
		{"a mail words a copy anew", []dbgen.Booking{first, a}, with(a, retitled("Stay at Noma"), mailed(2), func(b *dbgen.Booking) { b.Address.String, b.Address.Valid = "1 Quay", true }), copies(first, false, a)},
		{"a mail words the one shown anew", []dbgen.Booking{first, a}, with(first, retitled("Stay at Noma"), mailed(2)), copies(first, false, a)},
		{"a person renames a copy", []dbgen.Booking{first, a}, with(a, retitled("Our hotel"), byHand), copies(first, false, a)},
		{"a person moves the one shown", []dbgen.Booking{first, a}, moved(first, byHand), copies(first, false)},
		{"a person renames the one shown", []dbgen.Booking{first, a, stale}, with(first, retitled("Our hotel"), byHand),
			map[uuid.UUID]copyOf{a.ID: {first.ID, false}, stale.ID: {first.ID, true}}},
		{"a mail moves an outdated copy elsewhere", []dbgen.Booking{moved(first), stale}, moved(moved(stale), mailed(3)), copies(first, false)},
		{"a mail moves an outdated copy to the same", []dbgen.Booking{moved(first), stale}, moved(stale, mailed(3)), copies(first, false, stale)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := slices.Clone(tc.was)
			for i := range now {
				if now[i].ID == tc.now.ID {
					now[i] = tc.now
				}
			}
			got := copiesOf(now, priorTo(tc.was...), bookingChange{booking: tc.now.ID})
			if !maps.Equal(got, tc.want) {
				t.Fatalf("copies %v, want %v", got, tc.want)
			}
			for i := range now {
				of, isCopy := got[now[i].ID]
				now[i].SameAs, now[i].Outdated = pgtype.UUID{Bytes: of.shown, Valid: isCopy}, of.outdated
			}
			if again := copiesOf(now, priorTo(now...), bookingChange{}); !maps.Equal(again, got) {
				t.Errorf("settled again: %v, want %v", again, got)
			}
		})
	}
	if left := copiesOf([]dbgen.Booking{moved(stale), a, b}, nil, bookingChange{}); !maps.Equal(left, map[uuid.UUID]copyOf{b.ID: {a.ID, false}, stale.ID: {a.ID, true}}) {
		t.Errorf("with the one shown gone: %v", left)
	}
}

func with(b dbgen.Booking, changes ...func(*dbgen.Booking)) dbgen.Booking {
	for _, f := range changes {
		f(&b)
	}
	return b
}

func TestCopiesOf_ACodeTellsTwoTicketsApart(t *testing.T) {
	ann := booked("activity", "", "Museum", "2027-05-10T10:00", "")
	ben := booked("activity", "", "Museum", "2027-05-10T10:00", "")
	ben.SameAs = pgtype.UUID{Bytes: ann.ID, Valid: true}
	coded := func(b dbgen.Booking) dbgen.Booking {
		b.ConfirmationCode = pgtype.Text{String: "MUS2", Valid: true}
		return b
	}
	for name, now := range map[string][]dbgen.Booking{"the copy": {ann, coded(ben)}, "the one shown": {coded(ann), ben}} {
		for _, b := range now {
			if got := copiesOf(now, priorTo(ann, ben), bookingChange{booking: b.ID}); b.ConfirmationCode.Valid && len(got) != 0 {
				t.Errorf("a code for %s: copies %v", name, got)
			}
		}
	}
}

// It is no news for the others' that a person calls theirs cancelled.
func TestCopiesOf_APersonsWordIsNoNews(t *testing.T) {
	ann, ben := booked("tour", "T1", "Reef", "2027-05-10T10:00", ""), booked("tour", "T1", "Reef", "2027-05-10T10:00", "")
	ben.SameAs = pgtype.UUID{Bytes: ann.ID, Valid: true}
	now := []dbgen.Booking{with(ann, func(b *dbgen.Booking) { b.Title, b.EditedFields = "Cancelled: Reef", []string{"title"} }), ben}
	if got := copiesOf(now, priorTo(ann, ben), bookingChange{booking: ann.ID, byPerson: true}); len(got) != 0 {
		t.Errorf("copies %v", got)
	}
}

// A person can tell apart two bookings that only their names or prices joined.
func TestCopiesOf_APersonMakesItAnother(t *testing.T) {
	kind := func(k string) func(*dbgen.Booking) { return func(b *dbgen.Booking) { b.Type = k } }
	name := func(b *dbgen.Booking) { b.Title = "Planetarium" }
	edited := func(b *dbgen.Booking) { b.EditedFields = []string{"title", "price"} }
	const at = "2027-05-10T10:00"
	for _, tc := range []struct {
		name     string
		kind     string
		code     string
		edit     func(*dbgen.Booking)
		together bool
	}{
		{"the name, with no code", "activity", "", name, false},
		{"the price, with no code", "activity", "", costing(200), false},
		{"the type", "activity", "M1", kind("restaurant"), false},
		{"the name of what has no type", "other", "M1", name, false},
		{"the name, under a code", "activity", "M1", name, true},
	} {
		ann, ben := booked(tc.kind, tc.code, "Museum", at, "", costing(100)), booked(tc.kind, tc.code, "Museum", at, "", costing(100))
		ben.SameAs = pgtype.UUID{Bytes: ann.ID, Valid: true}
		for who, now := range map[string][]dbgen.Booking{"the copy": {ann, with(ben, tc.edit, edited)}, "the one shown": {with(ann, tc.edit, edited), ben}} {
			changed := now[0]
			if changed.EditedFields == nil {
				changed = now[1]
			}
			if got := copiesOf(now, priorTo(ann, ben), bookingChange{booking: changed.ID, byPerson: true}); (len(got) == 1) != tc.together {
				t.Errorf("%s of %s: copies %v", tc.name, who, got)
			}
		}
	}
}

func TestCopiesOf_AReissueJoinsItsLike(t *testing.T) {
	flight := func(leaves string, with ...func(*dbgen.Booking)) dbgen.Booking {
		return booked("flight", "F1", "Flight", leaves, "", append(with, flying("MA 1", leaves))...)
	}
	old, undated, reissued := flight("2027-05-10T08:00", mailed(1)), flight("2027-05-10T12:00"), flight("2027-05-10T12:00", mailed(2))
	want := map[uuid.UUID]copyOf{old.ID: {undated.ID, true}, reissued.ID: {undated.ID, false}}
	all := []dbgen.Booking{old, undated, reissued}
	if got := copiesOf(all, priorTo(all...), bookingChange{booking: reissued.ID, imported: true}); !maps.Equal(got, want) {
		t.Errorf("copies %v, want %v", got, want)
	}
}

func TestOncePerReservation(t *testing.T) {
	shown := booked("restaurant", "R1", "Noma", "2027-05-10T15:00", "")
	agrees, stale := shown, shown
	agrees.ID, agrees.UserID, agrees.SameAs = uuid.New(), uuid.New(), pgtype.UUID{Bytes: shown.ID, Valid: true}
	agrees.PriceCents = pgtype.Int8{Int64: 900, Valid: true}
	stale.ID, stale.UserID, stale.SameAs = uuid.New(), uuid.New(), pgtype.UUID{Bytes: shown.ID, Valid: true}
	stale.Outdated = true
	for who, tc := range map[string]struct{ reader, want uuid.UUID }{
		"who added the one shown":  {shown.UserID, shown.ID},
		"who has one as good":      {agrees.UserID, agrees.ID},
		"whose own is out of date": {stale.UserID, shown.ID},
		"anyone else":              {uuid.New(), shown.ID},
	} {
		got := oncePerReservation([]dbgen.Booking{stale, agrees, shown}, tc.reader)
		if len(got) != 1 || got[0].ID != tc.want {
			t.Errorf("%s reads %+v", who, got)
		} else if got[0].PriceCents.Int64 != 900 {
			t.Errorf("%s is not told the price", who)
		}
	}
}

func TestOncePerReservation_TheOneShownIsGone(t *testing.T) {
	gone := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	stale, current := booked("hotel", "H1", "Noma", "2027-05-10T15:00", ""), booked("hotel", "H1", "Noma", "2027-05-12T15:00", "")
	stale.SameAs, stale.Outdated, current.SameAs = gone, true, gone
	for _, reader := range []uuid.UUID{stale.UserID, current.UserID, uuid.New()} {
		if got := oncePerReservation([]dbgen.Booking{stale, current}, reader); len(got) != 1 || got[0].ID != current.ID {
			t.Errorf("read %+v, want the one that is up to date", got)
		}
	}
}
