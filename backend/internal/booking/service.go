package booking

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/audit"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// bookingQueries is the slice of *dbgen.Queries that Service uses.
// Defining a small interface here lets unit tests inject a stub
// without spinning up Postgres. Mirrors paymentQueries (#418),
// subscriptionQueries (#424), tripQueries (#427), lifecycleQueries
// (#431). Same fail-loud test-double philosophy.
type bookingQueries interface {
	FindBookingByConfirmationCode(ctx context.Context, arg dbgen.FindBookingByConfirmationCodeParams) ([]dbgen.Booking, error)
	FindBookingFuzzy(ctx context.Context, arg dbgen.FindBookingFuzzyParams) ([]dbgen.Booking, error)
	MergeBooking(ctx context.Context, arg dbgen.MergeBookingParams) (dbgen.Booking, error)
	FillBooking(ctx context.Context, arg dbgen.FillBookingParams) (dbgen.Booking, error)
	CreateBookingForOwnerOrEditor(ctx context.Context, arg dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error)
	UpdateBooking(ctx context.Context, arg dbgen.UpdateBookingParams) (dbgen.Booking, error)
	ListBookingsByTrip(ctx context.Context, arg dbgen.ListBookingsByTripParams) ([]dbgen.Booking, error)
	SetBookingCancelled(ctx context.Context, arg dbgen.SetBookingCancelledParams) (dbgen.Booking, error)
	memberQueries
	ListConfirmationCodesByTrip(ctx context.Context, tripID pgtype.UUID) ([]string, error)
	GetBookingByID(ctx context.Context, arg dbgen.GetBookingByIDParams) (dbgen.Booking, error)
	DeleteBooking(ctx context.Context, arg dbgen.DeleteBookingParams) (int64, error)
	LinkBookingToTripForOwnerOrEditor(ctx context.Context, arg dbgen.LinkBookingToTripForOwnerOrEditorParams) (dbgen.Booking, error)

	// Used by post-ingest analysis (DetectConflicts + AnalyzeCoverage). Both
	// are best-effort — failures here log a warning but do not fail the
	// ingest, since the booking has already been written.
	GetTripByID(ctx context.Context, arg dbgen.GetTripByIDParams) (dbgen.Trip, error)
	GetTripByIDOrCollaborator(ctx context.Context, arg dbgen.GetTripByIDOrCollaboratorParams) (dbgen.Trip, error)
	ListItineraryItemsByTrip(ctx context.Context, tripID uuid.UUID) ([]dbgen.ItineraryItem, error)
}

var _ bookingQueries = (*dbgen.Queries)(nil)

type tripDater interface {
	FollowBookings(ctx context.Context, tripID uuid.UUID,
		change func(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip) error,
		datesOf func(tr dbgen.Trip, bookings []dbgen.ListBookingTimesOfTripRow) (first, last time.Time, ok bool)) error
}

type Service struct {
	queries    bookingQueries
	trips      tripDater
	aiProvider ai.Provider
	now        func() time.Time // nil means time.Now
}

func NewService(pool *pgxpool.Pool, aiProvider ai.Provider) *Service {
	return &Service{
		queries:    dbgen.New(pool),
		trips:      trip.NewService(pool),
		aiProvider: aiProvider,
	}
}

// IngestResult is the result of an IngestText or IngestEmail call.
// WasUpdated is true when an existing booking says something else than it
// did. WasUpdated is false when (a) a brand-new booking was created, or (b)
// a booking was found but the mail changed nothing of it, as the user has
// manually edited it (we never silently overwrite user edits) or as the mail
// has no news of it. PreviousID is set in every case but (a), to the ID of the
// booking that was there.
//
// Conflicts and CoverageGap are best-effort post-ingest feedback for the
// trip the booking belongs to. They surface scheduling problems
// (DetectConflicts) and the single highest-priority missing piece of
// the trip plan (AnalyzeCoverage) so the frontend / chat can prompt the
// user. Both are nil when the booking is unattached (no trip), when the
// trip lookup fails, or when no conflicts/gaps are detected.
type IngestResult struct {
	Booking    *dbgen.Booking
	WasUpdated bool
	PreviousID string
	// previous is the booking as it was before a merge, or a re-import
	// that left it alone, and merge what a mail about a flight did to it.
	previous *dbgen.Booking
	merge    flightMerge
	// stale is set when the booking changed between the look at it and the
	// merge, which then did nothing.
	stale       bool
	Conflicts   []Conflict
	CoverageGap *CoverageGap
	// Also is what became of the further bookings of a mail that has several.
	Also []*IngestResult
}

type ParsedBooking struct {
	Type              string          `json:"type"`
	ConfirmationCode  string          `json:"confirmation_code"`
	Provider          string          `json:"provider"`
	Title             string          `json:"title"`
	StartTime         string          `json:"start_time"`
	EndTime           string          `json:"end_time"`
	Address           string          `json:"address"`
	DepartureLocation string          `json:"departure_location"`
	ArrivalLocation   string          `json:"arrival_location"`
	NumGuests         int32           `json:"num_guests"`
	Price             amount          `json:"price"`
	PriceIs           string          `json:"price_is"`
	PriceCents        int64           `json:"price_cents"`
	Currency          string          `json:"currency"`
	Timezone          string          `json:"timezone"`
	ZonePlace         string          `json:"timezone_place"`
	EndTimezone       string          `json:"end_timezone"`
	guessed           bool            // Timezone is a guess (zoned)
	text              string          // the mail itself
	besides           []uuid.UUID     // what other bookings of the mail are, or were found to be
	siblings          []uuid.UUID     // what the mail has just made of its other bookings
	behindSeveral     bool            // more than one booked thing of its type has this very mail
	Details           json.RawMessage `json:"details"`
	MailKind          string          `json:"mail_kind"`
	IssuedAt          string          `json:"issued_at"`
	CancelledFlights  flightList      `json:"cancelled_flights"`
	AlsoBooked        furtherBookings `json:"also_booked"`
}

// mailItinerary is the MailKind of a confirmation or an itinerary, and
// mailNotice of a mail whose title is not what is booked. A cancellation's
// title says so, which nothing else in a booking does. mailOffer is only the
// parser's word for a mail about what is not booked: one that is stored all the
// same is a notice.
const (
	mailItinerary    = "itinerary"
	mailNotice       = "notice"
	mailCancellation = "cancellation"
	mailOffer        = "offer"
)

// issued is when a mail was issued, at the earliest and at the latest: a date
// may have no time of day. A time with no offset is read as UTC.
func (p ParsedBooking) issued() (from, to time.Time, ok bool) {
	at, err := parseInstant(strings.TrimSpace(p.IssuedAt))
	if err != nil {
		if at, ok = legTime(p.IssuedAt); !ok {
			return at, at, false
		}
	}
	if onlyDate(p.IssuedAt) {
		return at, at.Add(24*time.Hour - time.Second), true
	}
	return at, at, true
}

// issuedBefore reports whether a mail is certainly older than the latest one a
// booking was taken from.
func (p ParsedBooking) issuedBefore(b dbgen.Booking) bool {
	_, to, ok := p.issued()
	return ok && b.MailIssuedAt.Valid && to.Before(b.MailIssuedAt.Time)
}

func (p ParsedBooking) issuedAt() pgtype.Timestamptz {
	from, _, ok := p.issued()
	return pgtype.Timestamptz{Time: from, Valid: ok}
}

// withoutWhatIsBooked is a mail with only what a booking has nothing of about
// what is booked, when and where. An end goes with its start.
func (p ParsedBooking) withoutWhatIsBooked(b dbgen.Booking) ParsedBooking {
	start, end := bookingTimestamptz(p.StartTime, p.Timezone), bookingTimestamptz(p.EndTime, endTimezone(&p))
	if p.Type == "flight" && onlyDate(p.StartTime) {
		start.Valid = false
	}
	p.StartTime, p.EndTime = "", ""
	if start.Valid && !b.StartTime.Valid {
		p.StartTime = start.Time.Format(time.RFC3339)
	}
	if end.Valid && !b.EndTime.Valid && (!b.StartTime.Valid || start.Time.Equal(b.StartTime.Time)) {
		p.EndTime = end.Time.Format(time.RFC3339)
	}
	unless := func(s *string, booked string) {
		if booked != "" {
			*s = ""
		}
	}
	unless(&p.Title, b.Title)
	unless(&p.Timezone, b.Timezone.String)
	unless(&p.Address, b.Address.String)
	unless(&p.DepartureLocation, b.DepartureLocation.String)
	unless(&p.ArrivalLocation, b.ArrivalLocation.String)
	p.Details = overlay(p.Details, b.DetailsJson)
	return p
}

// withoutWhoIsBooked is withoutWhatIsBooked for who it is booked with and for,
// and at what price.
func (p ParsedBooking) withoutWhoIsBooked(b dbgen.Booking) ParsedBooking {
	if b.ConfirmationCode.String != "" {
		p.ConfirmationCode = ""
	}
	p.keepProvider(b)
	if b.NumGuests.Valid {
		p.NumGuests = 0
	}
	if b.PriceCents.Valid || p.PriceCents <= 0 {
		p.PriceCents, p.Currency = 0, ""
	}
	return p
}

// keepProvider leaves a booking the provider it has. That of a notice may be a
// guess from a flight number.
func (p *ParsedBooking) keepProvider(b dbgen.Booking) {
	if b.Provider.String != "" {
		p.Provider = ""
	}
}

// mergeOther is what a mail about anything but a flight does to the booking it
// is about.
func mergeOther(b dbgen.Booking, p ParsedBooking, key string) flightMerge {
	m := flightMerge{mail: p, key: key, older: p.olderThan(b)}
	if p.MailKind == mailNotice {
		m.mail.Title = ""
		m.mail.keepProvider(b)
	}
	if m.older {
		m.mail = m.mail.withoutWhatIsBooked(b).withoutWhoIsBooked(b)
		if p.behindSeveral {
			// It may be that of all.
			m.mail.PriceCents, m.mail.Currency = 0, ""
		}
	}
	if p.StartTime == "" && p.MailKind != mailCancellation {
		m.mail.IssuedAt = ""
	}
	if b.Type == "transfer" {
		return m.mergeTransfer(b, p)
	}
	if p.MailKind == mailNotice || p.MailKind == mailCancellation {
		var stale []string
		if start := bookingTimestamptz(p.StartTime, p.Timezone); start.Valid && b.StartTime.Valid && !start.Time.Equal(b.StartTime.Time) {
			stale = ofOneTime
		}
		m.mail.Details = overlay(overlay(b.DetailsJson, nil, stale...), p.Details)
	}
	return m
}

func (s *Service) IngestText(ctx context.Context, userID uuid.UUID, tripID string, typeHint string, rawText string) (*IngestResult, error) {
	return s.ingest(ctx, userID, tripID, typeHint, rawText, "paste")
}

// IngestEmail parses raw email text with AI and creates a booking record with source="email".
func (s *Service) IngestEmail(ctx context.Context, userID uuid.UUID, tripID string, typeHint string, rawText string) (*IngestResult, error) {
	return s.ingest(ctx, userID, tripID, typeHint, rawText, "email")
}

func (s *Service) ingest(ctx context.Context, userID uuid.UUID, tripID string, typeHint string, rawText string, source string) (*IngestResult, error) {
	var tripUUID pgtype.UUID
	if tripID != "" {
		id, err := uuid.Parse(tripID)
		if err == nil {
			tripUUID = pgtype.UUID{Bytes: id, Valid: true}
		}
	}

	today := s.today()
	tripRow, hasTrip := s.tripFor(ctx, userID, tripUUID)
	dated := hasTrip && tripRow.StartDate.Valid && tripRow.EndDate.Valid
	mail, err := s.parseWithAI(ctx, rawText, typeHint, dateContext(today, tripRow, dated))
	if err != nil {
		return nil, fmt.Errorf("parse booking: %w", err)
	}
	mail.text = rawText
	mails := mail.each()
	for i := range mails {
		mails[i].timed(tripRow, dated, today, rawText)
	}
	if tripUUID.Valid {
		booked, err := s.queries.ListBookingsByTrip(ctx, dbgen.ListBookingsByTripParams{TripID: tripUUID, UserID: userID})
		if err != nil {
			slog.WarnContext(ctx, "could not look for a mail imported before", "trip_id", tripUUID, "error", err)
		}
		for i := range mails {
			mails[i].typedAs(booked)
		}
		shareOut(mails, booked)
	}
	var results []*IngestResult
	var found, made []uuid.UUID
	var failed error
	for i := range mails {
		mails[i].besides, mails[i].siblings = append(mails[i].besides, found...), made
		one, err := s.ingestOne(ctx, userID, tripUUID, &mails[i], rawText, source)
		if one != nil {
			results = append(results, one)
			if one.PreviousID == "" {
				made = append(made, one.Booking.ID)
			} else {
				found = append(found, one.Booking.ID)
			}
		}
		failed = errors.Join(failed, err)
	}
	if failed != nil {
		// Said rather than lost; what is stored is found again on another try.
		return nil, fmt.Errorf("store %d of %d bookings: %w", len(mails)-len(results), len(mails), failed)
	}
	result := results[0]
	result.Also = results[1:]
	s.attachPostIngestAnalysis(ctx, userID, tripUUID, result)
	return result, nil
}

// timed makes the times of a booking of a mail those it is stored with. tripRow is
// the trip as it was before the mail, dated whether it has dates.
func (p *ParsedBooking) timed(tripRow dbgen.Trip, dated bool, today time.Time, rawText string) {
	if issued, _, ok := p.issued(); ok && (issued.After(today.Add(24*time.Hour)) || noTimeToday(p.IssuedAt, today)) {
		// Misread, or the date the parser was told, and every other mail would
		// be older.
		p.IssuedAt = ""
	}
	p.text = rawText
	p.zoned(tripRow)
	end := p.EndTime
	timesFromLegs(p)
	var trips []TransferTrip
	if p.Type == "transfer" {
		// Read before any year is moved: top level and list are matched by date.
		trips = p.mailedTrips()
		p.StartTime = cmp.Or(p.StartTime, trips[0].PickupTime)
	}
	frame, past := tripRow, today
	if !tripRow.StartDate.Valid && !tripRow.EndDate.Valid {
		frame, past, dated = yearAhead(p, rawText, today)
	} else if dated && tripRow.DatesFromBookings && !p.printsYear(rawText) {
		// The dates cover only what is booked so far: the way back may come
		// in a mail of its own.
		frame.StartDate.Time = frame.StartDate.Time.AddDate(0, 0, -trip.MaxFollowedDays)
		frame.EndDate.Time = frame.EndDate.Time.AddDate(0, 0, trip.MaxFollowedDays)
		if issued, _, ok := p.issued(); ok {
			past = issued.AddDate(0, 0, -60)
		}
	}
	if dated {
		start, derived := p.StartTime, p.EndTime != end
		correctLastYear(p, past, frame)
		if derived && p.StartTime != start {
			// The clocks may change on another date in that year.
			p.EndTime = nextYear(end)
			timesFromLegs(p)
		}
	}
	if p.Type == "transfer" {
		if dated {
			tripsNextYear(trips, p.Timezone, past, frame)
		}
		trips, _ = inOrder(trips)
		p.setTrips(trips)
	}
}

// ingestOne stores one booking of a mail, and puts it on its trip. With an error
// it may still return what it stored.
func (s *Service) ingestOne(ctx context.Context, userID uuid.UUID, tripUUID pgtype.UUID, parsed *ParsedBooking, rawText, source string) (*IngestResult, error) {
	result, err := s.store(ctx, userID, tripUUID, parsed, rawText, source)
	if err != nil {
		return nil, err
	}
	// The booking is written by now, so it goes on its plan whatever comes of this.
	cancelErr := s.cancel(ctx, userID, parsed, result)
	if b := result.Booking; b.TripID.Valid {
		// Best-effort, as the booking is already written. A failure leaves
		// a new booking off the plan and the trip's dates as they were.
		written := bookingChange{booking: b.ID, was: result.previous, imported: result.previous == nil, moved: result.merge.became, replaced: result.merge.replaced}
		err := s.onTrip(ctx, b.TripID.Bytes, written, func(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip) error {
			var had planBefore
			if result.previous != nil {
				was := planItems(tr, *result.previous)
				had = planBefore{parts: planParts(tr, *result.previous), moved: result.merge.became, replaced: result.merge.replaced, of: result.previous}
				for _, it := range was {
					had.marks = append(had.marks, it.mark)
				}
				if b.Type == "flight" || rides[b.Type] || TransferTrips(*b) != nil {
					for _, it := range was {
						had.titles = append(had.titles, it.title)
					}
				}
			}
			return syncPlanItems(ctx, q, tr, userID, b.ID, had)
		})
		if err != nil {
			slog.WarnContext(ctx, "put booking on its trip failed", "user_id", userID, "booking_id", b.ID, "trip_id", uuid.UUID(b.TripID.Bytes), "error", err)
		}
	}
	return result, cancelErr
}

// storeTries is how often a mail is compared again with what is booked, each
// time because another request changed that meanwhile. Each such request is
// done by then, so more than a few in a row takes a crowd.
const storeTries = 5

// store merges a parsed booking into the one it is about, or creates it.
func (s *Service) store(ctx context.Context, userID uuid.UUID, tripUUID pgtype.UUID, parsed *ParsedBooking, rawText, source string) (*IngestResult, error) {
	for try := 1; ; try++ {
		result, err := s.storeOnce(ctx, userID, tripUUID, parsed, rawText, source, try > 1)
		var pgErr *pgconn.PgError
		taken := errors.As(err, &pgErr) && pgErr.Code == "23505" && parsed.ConfirmationCode != "" && tripUUID.Valid
		if err == nil && !result.stale {
			return result, nil
		}
		if (err != nil && !taken) || try == storeTries {
			return result, err
		}
		slog.InfoContext(ctx, "booking ingest race, looking again", "user_id", userID, "type", parsed.Type)
	}
}

func (s *Service) storeOnce(ctx context.Context, userID uuid.UUID, tripUUID pgtype.UUID, parsed *ParsedBooking, rawText, source string, again bool) (*IngestResult, error) {
	if !tripUUID.Valid {
		return s.create(ctx, userID, tripUUID, parsed, rawText, source, "")
	}
	via := func(path string) string {
		if again {
			return "race_recovery"
		}
		return path
	}
	// A flight is compared, journey by journey, with those booked, and takes
	// none of the steps below.
	if parsed.Type == "flight" {
		about, err := s.findFlight(ctx, userID, tripUUID, parsed)
		switch {
		case err != nil:
			return nil, err
		case about.adds:
			return s.fill(ctx, userID, tripUUID, about.booking, parsed)
		case about.kept:
			return &IngestResult{Booking: &about.booking, PreviousID: about.booking.ID.String(), previous: &about.booking}, nil
		case about.found:
			return s.tryMergeOrPreserve(ctx, userID, tripUUID, about.booking, about.merge, rawText, via(about.via), source)
		default:
			return s.create(ctx, userID, tripUUID, parsed, rawText, source, about.key)
		}
	}

	// Step 1 — exact confirmation code match: same user + trip + code + type → merge,
	// unless the two name different things.
	key := ""
	if parsed.ConfirmationCode != "" {
		coded, err := s.queries.FindBookingByConfirmationCode(ctx, dbgen.FindBookingByConfirmationCodeParams{
			UserID:           userID,
			TripID:           tripUUID,
			ConfirmationCode: pgtype.Text{String: parsed.ConfirmationCode, Valid: true},
			Type:             parsed.Type,
		})
		if err != nil {
			return nil, fmt.Errorf("check duplicate booking: %w", err)
		}
		coded = parsed.withoutBesides(coded)
		if len(coded) > 0 && parsed.Type != "other" {
			existing, rel, ok := coded[0], sameThingNamed, true
			if parsed.Type != "transfer" {
				existing, rel, ok = parsed.about(coded, true)
			}
			if rel == oneOfSeveral {
				return &IngestResult{Booking: &existing, PreviousID: existing.ID.String(), previous: &existing}, nil
			}
			if ok {
				return s.tryMergeOrPreserve(ctx, userID, tripUUID, existing, parsed.mergeInto(existing, rel, ""), rawText, via("confirmation_code"), source)
			}
		}
		// Whatever else has the code, this one is kept beside it.
		others, err := s.underCode(ctx, userID, tripUUID, parsed.ConfirmationCode)
		if err != nil {
			return nil, err
		}
		if len(others) > 0 {
			if i := slices.IndexFunc(others, func(b dbgen.Booking) bool {
				return parsed.Type == "other" && b.Type == "other" && !slices.Contains(parsed.besides, b.ID) && !slices.Contains(parsed.siblings, b.ID) && sameOther(*parsed, b)
			}); i >= 0 {
				return s.tryMergeOrPreserve(ctx, userID, tripUUID, others[i], parsed.mergeInto(others[i], sameThingNamed, ""), rawText, via("confirmation_code"), source)
			}
			key = firstKey(parsed.Type)
			if parsed.Type == "other" || len(coded) > 0 {
				key = apartKey(*parsed)
			}
			if !parsed.saysWhat() {
				return s.fill(ctx, userID, tripUUID, others[0], parsed)
			}
			for _, b := range parsed.withoutBesides(others) {
				if (b.Type == "other" && b.ApartKey == key) || (b.Type != parsed.Type && (sameByAnotherType(*parsed, b) || parsed.retyped(b))) {
					return &IngestResult{Booking: &b, PreviousID: b.ID.String(), previous: &b}, nil
				}
			}
			key = freeKey(key, others)
		}
	}

	// Step 2 — fuzzy match fallback: same type + trip + date within 7 days + provider similarity.
	candidate, rel, found, err := s.findFuzzyMatch(ctx, userID, tripUUID, parsed)
	if err != nil {
		// Non-ErrNoRows error — propagate so the caller sees a real failure
		// instead of silently dropping into create-and-duplicate.
		return nil, fmt.Errorf("fuzzy match lookup: %w", err)
	}
	if found {
		return s.tryMergeOrPreserve(ctx, userID, tripUUID, candidate, parsed.mergeInto(candidate, rel, key), rawText, via("fuzzy_match"), source)
	}

	// The very mail of a booking with no date, or one that was moved further than
	// step 2 looks.
	all, err := s.queries.ListBookingsByTrip(ctx, dbgen.ListBookingsByTripParams{TripID: tripUUID, UserID: userID})
	if err != nil {
		slog.Warn("could not look for a mail imported before", "trip_id", tripUUID, "error", err)
	}
	for _, b := range parsed.withoutBesides(all) {
		r := parsed.relationTo(b)
		same := r >= someAlike && ((r != partOf && r != wholeOf) || parsed.meets(b))
		if same && b.Type == parsed.Type && parsed.isOf(b) && !otherCode(parsed, b) {
			return &IngestResult{Booking: &b, PreviousID: b.ID.String(), previous: &b}, nil
		}
	}

	// Step 3 — no match found, create a new booking.
	return s.create(ctx, userID, tripUUID, parsed, rawText, source, key)
}

// underCode lists the caller's bookings on the trip that have a confirmation
// code, the one that had it first ahead of those kept apart from it.
func (s *Service) underCode(ctx context.Context, userID uuid.UUID, tripUUID pgtype.UUID, code string) ([]dbgen.Booking, error) {
	bookings, err := s.queries.ListBookingsByTrip(ctx, dbgen.ListBookingsByTripParams{TripID: tripUUID, UserID: userID})
	if err != nil {
		return nil, fmt.Errorf("list bookings: %w", err)
	}
	bookings = slices.DeleteFunc(bookings, func(b dbgen.Booking) bool { return b.ConfirmationCode.String != code })
	firstBooked(bookings)
	return bookings, nil
}

func firstBooked(bookings []dbgen.Booking) {
	slices.SortStableFunc(bookings, func(a, b dbgen.Booking) int {
		return cmp.Or(strings.Compare(a.ApartKey, b.ApartKey), a.CreatedAt.Compare(b.CreatedAt))
	})
}

// noTimeToday reports whether s is today's date with no time of day, or with the
// midnight that a parser may make of that.
func noTimeToday(s string, today time.Time) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(s), today.Format(time.DateOnly))
	return ok && (rest == "" || midnight.MatchString(rest))
}

var midnight = regexp.MustCompile(`^[T ]00:00(:00(\.0+)?)?(Z|[+-]\d\d:?\d\d)?$`)

// withoutBesides leaves out what the same mail has already made or been matched
// with: one text is behind them all. A journey booked before stays, as several of
// its trains may be in the mail.
func (p ParsedBooking) withoutBesides(bookings []dbgen.Booking) []dbgen.Booking {
	return slices.DeleteFunc(slices.Clone(bookings), func(b dbgen.Booking) bool {
		return slices.Contains(p.siblings, b.ID) || (slices.Contains(p.besides, b.ID) && p.relationTo(b) != partOf)
	})
}

// saysWhat reports whether a mail names what is booked, or when or where it is.
func (p ParsedBooking) saysWhat() bool {
	return strings.TrimSpace(p.Title+p.StartTime+p.EndTime+p.Address+p.DepartureLocation+p.ArrivalLocation+nameOf(p.Type, p.Details)) != ""
}

// sameOther reports whether two bookings that are of no type of their own, a
// lounge pass and an insurance as well as one lounge pass twice, are one: by
// the name or by the start, to the minute.
func sameOther(p ParsedBooking, b dbgen.Booking) bool {
	p = p.inHoursOf(b)
	start := bookingTimestamptz(p.StartTime, p.Timezone)
	return sameName(p, b) || (start.Valid && !onlyDate(p.StartTime) && b.StartTime.Valid && start.Time.Equal(b.StartTime.Time))
}

// likeTypes are the types a parser gives one booking, now one and then the
// other.
var likeTypes = map[string]string{"vacation_rental": "hotel", "tour": "activity"}

// typedAs gives news of a booking the type it is booked as: a parser calls one
// thing a tour now and an activity then.
func (p *ParsedBooking) typedAs(booked []dbgen.Booking) {
	if p.MailKind == mailItinerary || slices.ContainsFunc(booked, func(b dbgen.Booking) bool {
		return b.Type == p.Type && !otherCode(p, b) && p.relationTo(b) == sameThingNamed
	}) {
		return
	}
	for _, b := range booked {
		if b.Type != p.Type && likeType(b.Type) == likeType(p.Type) && !otherCode(p, b) && p.relationTo(b) == sameThingNamed {
			p.Type = b.Type
			return
		}
	}
}

// sameByAnotherType reports whether a mail is a booking's own again, read as
// another type this time: it starts at the same time and has the same name, if
// one of the types is the one for anything, or is as good as the other type.
func sameByAnotherType(p ParsedBooking, b dbgen.Booking) bool {
	p = p.inHoursOf(b)
	start := bookingTimestamptz(p.StartTime, p.Timezone)
	if start.Valid != b.StartTime.Valid || !start.Time.Equal(b.StartTime.Time) {
		return false
	}
	like := cmp.Or(likeTypes[p.Type], p.Type) == cmp.Or(likeTypes[b.Type], b.Type)
	if like && start.Valid && p.Type != "other" {
		return true
	}
	return (like || p.Type == "other" || b.Type == "other") && sameName(p, b)
}

// retyped reports whether a booking is what this very mail made, whose type a
// person has changed since.
func (p ParsedBooking) retyped(b dbgen.Booking) bool {
	return likeType(p.Type) == likeType(b.Type) && p.isOf(b) && p.relationTo(b) >= unclear
}

// sameName compares a mail's title, which has no confirmation code in it, with
// a booking's, which had one if it was stored before that was so.
func sameName(p ParsedBooking, b dbgen.Booking) bool {
	return strings.EqualFold(strings.TrimSpace(p.Title), strings.TrimSpace(withoutCode(b.Title, b.ConfirmationCode.String)))
}

// unnamed is what a booking is called whose mail gives it no title.
func (p ParsedBooking) unnamed() string {
	var d struct {
		HotelName string `json:"hotel_name"`
	}
	_ = json.Unmarshal(p.Details, &d)
	kind := strings.ReplaceAll(p.Type, "_", " ")
	return cmp.Or(strings.TrimSpace(d.HotelName), strings.TrimSpace(p.Provider), strings.ToUpper(kind[:1])+kind[1:])
}

// withoutCode takes a confirmation code out of a title, which everyone who can
// see the plan reads, and the word that says it is one. A word of the title that
// only reads the same, "Hotel Noma" booked under NOMA, stays.
func withoutCode(title, code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return title
	}
	marks := `(?:(?:booking|reservation|confirmation|reference|record locator|ref|pnr|code|number|no)\b[.:]?\s*|[#(\[])`
	if alone := strings.EqualFold(strings.TrimSpace(title), code); alone || (strings.ContainsAny(code, "0123456789") && strings.ContainsFunc(code, unicode.IsLetter)) {
		marks += `*`
	} else {
		marks += `+` // Nothing else says that it is a code.
	}
	word := regexp.MustCompile(`(?i)(^|[^\pL\pN])` + marks + regexp.QuoteMeta(code) + `[)\]]*($|[^\pL\pN])`)
	out := title
	for word.MatchString(out) {
		out = word.ReplaceAllString(out, "$1$2")
	}
	if out == title {
		return title
	}
	out = spacedMark.ReplaceAllString(out, "$1")
	if strings.Count(out, ")") > strings.Count(out, "(") {
		out = strings.Replace(out, ")", "", 1)
	}
	return strings.Trim(strings.Join(strings.Fields(out), " "), " -–—:,;/|")
}

var spacedMark = regexp.MustCompile(`\s+([:,;.])`)

// fill adds to a booking what a mail that does not say what it is about has
// and the booking does not (FillBooking).
func (s *Service) fill(ctx context.Context, userID uuid.UUID, tripUUID pgtype.UUID, existing dbgen.Booking, parsed *ParsedBooking) (*IngestResult, error) {
	var without []string
	if existing.Type == "flight" {
		without = append(without, "legs")
		if parsed.namesFlight() {
			// It may be another flight than the one booked.
			without = append(without, "flight_number", "airline", "departure_airport", "arrival_airport")
			without = append(without, firstFlightOnly...)
		}
	}
	if len(flightLegs(existing.Type, existing.DetailsJson)) > 1 {
		without = append(without, firstFlightOnly...)
	}
	if !parsed.pricesAll(existing) {
		parsed.PriceCents, parsed.Currency = 0, ""
	}
	details := json.RawMessage("{}")
	if parsed.Type == existing.Type {
		details = overlay(parsed.Details, nil, without...)
	}
	filled, err := s.queries.FillBooking(ctx, dbgen.FillBookingParams{
		ID:          existing.ID,
		UserID:      userID,
		TripID:      tripUUID,
		Provider:    parsed.Provider,
		NumGuests:   pgtype.Int4{Int32: parsed.NumGuests, Valid: parsed.NumGuests > 0},
		PriceCents:  max(parsed.PriceCents, 0),
		Currency:    parsed.Currency,
		DetailsJson: details,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Deleted since, or taken off the trip.
		return &IngestResult{stale: true, Booking: &existing, PreviousID: existing.ID.String(), previous: &existing}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fill booking: %w", err)
	}
	slog.InfoContext(ctx, "booking filled", "user_id", userID, "booking_id", filled.ID, "type", filled.Type)
	return &IngestResult{Booking: &filled, WasUpdated: changed(existing, filled), PreviousID: existing.ID.String(), previous: &existing}, nil
}

// changed reports whether a booking says anything else than it did, whatever
// mail it was last read from.
func changed(was, now dbgen.Booking) bool {
	if !reflect.DeepEqual(saidIn(was.DetailsJson), saidIn(now.DetailsJson)) {
		return true
	}
	now.UpdatedAt, now.RawSource, now.MailIssuedAt, now.DetailsJson = was.UpdatedAt, was.RawSource, was.MailIssuedAt, was.DetailsJson
	return !reflect.DeepEqual(was, now)
}

// saidIn is the details without what a merge writes that says nothing: an empty
// field, and on a leg the airline that the flight has.
func saidIn(details []byte) map[string]any {
	var d map[string]any
	_ = json.Unmarshal(details, &d)
	empty := func(_ string, v any) bool { return v == nil || v == "" }
	legs, _ := d["legs"].([]any)
	for _, l := range legs {
		if leg, ok := l.(map[string]any); ok {
			maps.DeleteFunc(leg, func(k string, v any) bool { return empty(k, v) || (k == "airline" && v == d[k]) })
		}
	}
	maps.DeleteFunc(d, empty)
	return d
}

func (s *Service) create(ctx context.Context, userID uuid.UUID, tripUUID pgtype.UUID, parsed *ParsedBooking, rawText, source, apart string) (*IngestResult, error) {
	// Authz-gated insert: when a trip_id is supplied, the WHERE clause
	// re-checks the caller can edit that trip. A predicate miss (i.e.
	// the caller doesn't own the trip and isn't an accepted editor)
	// returns zero rows → pgx.ErrNoRows → trip.ErrNotOwnerOrEditor.
	// This closes the #361 P1 exploit where a client could plant a
	// booking onto any victim trip UUID by passing it in IngestBooking.
	// For unattached bookings (tripUUID.Valid == false) the gate is
	// a no-op — unattached bookings are self-scoped.
	mail := parsed.asBooked()
	mail.Title = cmp.Or(strings.TrimSpace(mail.Title), mail.unnamed())
	parsed = &mail
	startTime := bookingTimestamptz(parsed.StartTime, parsed.Timezone)
	endTime := bookingTimestamptz(parsed.EndTime, endTimezone(parsed))

	booking, err := s.queries.CreateBookingForOwnerOrEditor(ctx, dbgen.CreateBookingForOwnerOrEditorParams{
		UserID:            userID,
		TripID:            tripUUID,
		Type:              parsed.Type,
		ConfirmationCode:  pgtype.Text{String: parsed.ConfirmationCode, Valid: parsed.ConfirmationCode != ""},
		Provider:          pgtype.Text{String: parsed.Provider, Valid: parsed.Provider != ""},
		Title:             parsed.Title,
		StartTime:         startTime,
		EndTime:           endTime,
		DetailsJson:       parsed.Details,
		Address:           pgtype.Text{String: parsed.Address, Valid: parsed.Address != ""},
		RawSource:         pgtype.Text{String: rawText, Valid: true},
		Source:            source,
		DepartureLocation: pgtype.Text{String: parsed.DepartureLocation, Valid: parsed.DepartureLocation != ""},
		ArrivalLocation:   pgtype.Text{String: parsed.ArrivalLocation, Valid: parsed.ArrivalLocation != ""},
		NumGuests:         pgtype.Int4{Int32: parsed.NumGuests, Valid: parsed.NumGuests > 0},
		PriceCents:        pgtype.Int8{Int64: parsed.PriceCents, Valid: parsed.PriceCents > 0},
		Currency:          pgtype.Text{String: parsed.Currency, Valid: parsed.Currency != ""},
		Timezone:          pgtype.Text{String: parsed.Timezone, Valid: parsed.Timezone != ""},
		ApartKey:          apart,
		MailIssuedAt:      parsed.issuedAt(),
		ZoneGuessed:       parsed.guessed,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, trip.ErrNotOwnerOrEditor
		}
		// A unique violation on (user_id, trip_id, confirmation_code,
		// apart_key) is another request's booking made since ours looked:
		// store looks again.
		return nil, fmt.Errorf("create booking: %w", err)
	}

	return &IngestResult{Booking: &booking}, nil
}

// onTrip runs write, which puts a booking's plan items in line with it and
// may write the booking itself, settles which bookings are copies of one
// reservation (settleCopies), and lets the trip's dates follow
// (trip.Service.FollowBookings), all or nothing.
func (s *Service) onTrip(ctx context.Context, tripID uuid.UUID, written bookingChange, write func(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip) error) error {
	today := s.today()
	settled := func(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip) error {
		bookings, err := q.ListBookingsOfMembers(ctx, pgtype.UUID{Bytes: tripID, Valid: true})
		if err != nil {
			return fmt.Errorf("list the trip's bookings: %w", err)
		}
		before := make(map[uuid.UUID]dbgen.Booking, len(bookings))
		for _, b := range bookings {
			before[b.ID] = b
		}
		if written.was != nil {
			before[written.booking] = *written.was
		}
		if err := write(ctx, q, tr); err != nil {
			return err
		}
		return settleCopies(ctx, q, tr, before, written)
	}
	return s.trips.FollowBookings(ctx, tripID, settled,
		func(tr dbgen.Trip, rows []dbgen.ListBookingTimesOfTripRow) (time.Time, time.Time, bool) {
			bookings := make([]dbgen.Booking, len(rows))
			for i, r := range rows {
				bookings[i] = dbgen.Booking{Type: r.Type, StartTime: r.StartTime, EndTime: r.EndTime, Timezone: r.Timezone, DetailsJson: r.DetailsJson}
			}
			return followedDates(tr, bookings, today)
		})
}

// ChangeMembers makes a change to who is on a trip, and the trip's dates
// follow it, together or not at all: whose bookings count changes with who
// can edit. change returns the users it took off the trip. Each takes their
// bookings with them, still theirs and on no trip, and the plan items that
// stood for those go, so the removal leaves them nothing on a plan they
// cannot open. Coming back attaches none of them again.
func (s *Service) ChangeMembers(ctx context.Context, tripID uuid.UUID, change func(ctx context.Context, q *dbgen.Queries) (left []pgtype.UUID, err error)) error {
	return s.onTrip(ctx, tripID, bookingChange{}, func(ctx context.Context, q *dbgen.Queries, _ dbgen.Trip) error {
		left, err := change(ctx, q)
		if err != nil {
			return err
		}
		for _, userID := range left {
			// An invitation nobody accepted names no user.
			if !userID.Valid {
				continue
			}
			who := dbgen.DeleteLeaverBookingItemsParams{TripID: tripID, UserID: userID.Bytes}
			if err := q.DeleteLeaverBookingItems(ctx, who); err != nil {
				return fmt.Errorf("remove the plan items of a collaborator's bookings: %w", err)
			}
			if err := q.UnlinkLeaverBookings(ctx, dbgen.UnlinkLeaverBookingsParams(who)); err != nil {
				return fmt.Errorf("take a collaborator's bookings off the trip: %w", err)
			}
		}
		return nil
	})
}

// attachPostIngestAnalysis populates result.Conflicts and result.CoverageGap
// using DetectConflicts and AnalyzeCoverage. Best-effort: any DB error here
// is logged at warn but does not propagate — the booking has already been
// written and should be returned regardless. When the booking is unattached
// (no trip_id) we skip analysis entirely since both detectors are
// trip-scoped.
func (s *Service) attachPostIngestAnalysis(ctx context.Context, userID uuid.UUID, tripUUID pgtype.UUID, result *IngestResult) {
	if !tripUUID.Valid {
		return
	}
	tripID := uuid.UUID(tripUUID.Bytes)

	bookings, err := s.queries.ListBookingsByTrip(ctx, dbgen.ListBookingsByTripParams{
		TripID: tripUUID,
		UserID: userID,
	})
	if err != nil {
		slog.WarnContext(ctx, "post-ingest analysis: list bookings failed",
			"user_id", userID,
			"error", err,
		)
		return
	}

	bookings = slices.DeleteFunc(bookings, func(b dbgen.Booking) bool { return unnamedFlight(b) || Cancelled(b) })

	conflicts := DetectConflicts(bookings)
	if len(conflicts) > 0 {
		result.Conflicts = conflicts
		// Privacy: log type counts, never the messages or IDs of bookings.
		// The conflict messages are user-facing and don't carry travel
		// content, but we still keep operational logs minimal.
		typeCounts := map[string]int{}
		for _, c := range conflicts {
			typeCounts[c.Type]++
		}
		slog.InfoContext(ctx, "post-ingest conflicts detected",
			"user_id", userID,
			"trip_id", tripID,
			"type_counts", typeCounts,
		)
	}

	trip, err := s.queries.GetTripByID(ctx, dbgen.GetTripByIDParams{
		ID:     tripID,
		UserID: userID,
	})
	if err != nil {
		// Trip lookup failure is not fatal — we just skip coverage analysis.
		// This typically means the booking is on a trip the user no longer
		// owns (e.g. collaborator), in which case coverage suggestions are
		// not the user's call to act on anyway.
		slog.WarnContext(ctx, "post-ingest analysis: get trip failed",
			"user_id", userID,
			"trip_id", tripID,
			"error", err,
		)
		return
	}

	itineraryItems, err := s.queries.ListItineraryItemsByTrip(ctx, tripID)
	if err != nil {
		slog.WarnContext(ctx, "post-ingest analysis: list itinerary failed",
			"user_id", userID,
			"trip_id", tripID,
			"error", err,
		)
		// Don't return — AnalyzeCoverage tolerates 0 itinerary items, just
		// won't fire the sparse_itinerary check. Better to surface
		// no_accommodation than to bail entirely on a transient itinerary
		// query failure.
	}

	if gap := AnalyzeCoverage(trip, bookings, len(itineraryItems)); gap != nil {
		result.CoverageGap = gap
		slog.InfoContext(ctx, "post-ingest coverage gap detected",
			"user_id", userID,
			"trip_id", tripID,
			"gap_type", gap.Type,
			"priority", gap.Priority,
		)
	}
}

// tryMergeOrPreserve runs MergeBooking against an existing record. The
// SQL WHERE clause refuses to overwrite a booking the user has edited
// (edited_by_person), so a pgx.ErrNoRows return for one means "leave it
// alone" — we surface the existing record with WasUpdated=false. Real DB
// errors are wrapped and returned.
//
// `viaPath` is one of "confirmation_code", "fuzzy_match", or
// "race_recovery"; `source` is "paste" or "email". Both feed the
// booking.merge audit event so a security investigator can attribute
// every merge to a specific ingest channel and dedup branch.
func (s *Service) tryMergeOrPreserve(
	ctx context.Context,
	userID uuid.UUID,
	tripUUID pgtype.UUID,
	existing dbgen.Booking,
	merge flightMerge,
	rawText string,
	viaPath string,
	source string,
) (*IngestResult, error) {
	merged, err := s.mergeIntoExisting(ctx, userID, tripUUID, existing, merge, rawText)
	if err == nil {
		updated := changed(existing, *merged)
		slog.InfoContext(ctx, "booking merged",
			"user_id", userID,
			"booking_id", merged.ID,
			"type", merged.Type,
			"via", viaPath,
		)
		// Audit trail for the mutation — inbound webhooks are public
		// and merge updates an existing record, so a compliance
		// investigator must be able to attribute the change.
		audit.Log(audit.EventBookingMerge,
			"user_id", userID,
			"booking_id", merged.ID,
			"source", source,
			"via", viaPath,
			"was_updated", updated,
		)
		return &IngestResult{Booking: merged, WasUpdated: updated, PreviousID: existing.ID.String(), previous: &existing, merge: merge}, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		// User has edited this booking since creation (or trip_id
		// guard rejected it). Preserve their work — return the
		// existing record without modification.
		preserved := existing
		slog.InfoContext(ctx, "booking re-import preserved user edits",
			"user_id", userID,
			"booking_id", existing.ID,
			"type", existing.Type,
			"via", viaPath,
		)
		return &IngestResult{
			Booking: &preserved, WasUpdated: false, PreviousID: existing.ID.String(), previous: &existing,
			stale: !existing.EditedByPerson,
		}, nil
	}
	return nil, err
}

// mergeIntoExisting updates an existing booking with the parsed fields from
// a re-import. Non-empty values from the new import win; existing values are
// preserved when the new import has nothing (COALESCE pattern in SQL).
//
// The MergeBooking SQL WHERE clause includes trip_id (defense-in-depth)
// and an edited_by_person guard that prevents clobbering user edits — see
// db/queries/bookings.sql for the rationale. A predicate miss returns
// pgx.ErrNoRows; the caller (tryMergeOrPreserve) is responsible for
// distinguishing that from a true error.
func (s *Service) mergeIntoExisting(ctx context.Context, userID uuid.UUID, tripUUID pgtype.UUID, existing dbgen.Booking, merge flightMerge, rawText string) (*dbgen.Booking, error) {
	parsed := &merge.mail
	if !parsed.pricesAll(existing) {
		parsed.PriceCents, parsed.Currency = 0, ""
	}
	if !merge.newTimes {
		keepKnownTimes(existing, parsed)
	}
	startTime := bookingTimestamptz(parsed.StartTime, parsed.Timezone)
	endTime := bookingTimestamptz(parsed.EndTime, endTimezone(parsed))
	if !endTime.Valid && hasTime(parsed.StartTime) {
		endTime = endsLater(existing, startTime)
	}

	// Type intentionally NOT passed — the SQL no longer mutates type on
	// merge (see db/queries/bookings.sql MergeBooking comment).
	merged, err := s.queries.MergeBooking(ctx, dbgen.MergeBookingParams{
		ID:                existing.ID,
		Seen:              existing.UpdatedAt,
		UserID:            userID,
		TripID:            tripUUID,
		ConfirmationCode:  parsed.ConfirmationCode,
		Provider:          parsed.Provider,
		Title:             parsed.Title,
		StartTime:         startTime,
		EndTime:           endTime,
		NewTimes:          merge.newTimes || endsNoMore(existing, startTime, endTime),
		MailIssuedAt:      parsed.issuedAt(),
		ApartKey:          merge.key,
		Address:           parsed.Address,
		DepartureLocation: parsed.DepartureLocation,
		ArrivalLocation:   parsed.ArrivalLocation,
		NumGuests:         pgtype.Int4{Int32: parsed.NumGuests, Valid: parsed.NumGuests > 0},
		PriceCents:        pgtype.Int8{Int64: parsed.PriceCents, Valid: parsed.PriceCents > 0},
		Currency:          parsed.Currency,
		Timezone:          parsed.Timezone,
		ZoneGuessed:       parsed.guessed,
		DetailsJson:       parsed.Details,
		RawSource:         withMail(existing.RawSource.String, rawText, merge.older),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Caller distinguishes user-edited from real error via
			// errors.Is — propagate the sentinel unwrapped.
			return nil, err
		}
		return nil, fmt.Errorf("merge booking: %w", err)
	}
	return &merged, nil
}

// flightMatch is what the flights booked on a trip make of a mail about one:
// found, the booking it is about; adds, one it may only fill in, as it does not
// say what it is about; kept, one it is the mail of; none of these, that it is
// a booking of its own, with key for its apart_key.
type flightMatch struct {
	booking           dbgen.Booking
	merge             flightMerge
	via, key          string
	found, adds, kept bool
}

// findFlight compares a mail about a flight with the caller's flights on the
// trip that have its confirmation code or, if none does, that leave within a
// week of it (the rule of FindBookingFuzzy and sameBrand). Of several it can
// be about it is the closest (closeTo), and the first of those it repeats. One
// that names no flight is about the first that has its code.
func (s *Service) findFlight(ctx context.Context, userID uuid.UUID, tripUUID pgtype.UUID, parsed *ParsedBooking) (flightMatch, error) {
	bookings, err := s.queries.ListBookingsByTrip(ctx, dbgen.ListBookingsByTripParams{TripID: tripUUID, UserID: userID})
	if err != nil {
		return flightMatch{}, fmt.Errorf("list flights: %w", err)
	}
	firstBooked(bookings)
	names := parsed.namesFlight()
	start, hasStart := parseBookingTime(parsed.StartTime, parsed.Timezone)
	var coded, near, others []dbgen.Booking
	named := 0
	for _, b := range bookings {
		sameCode := parsed.ConfirmationCode != "" && b.ConfirmationCode.String == parsed.ConfirmationCode
		if b.Type != "flight" {
			if sameCode {
				others = append(others, b)
			}
			continue
		}
		if sameCode {
			coded = append(coded, b)
			if bookingNamesFlight(b) {
				named++
			}
			continue
		}
		const week = 7 * 24 * time.Hour
		leaves, dated := flightLeaves(b)
		if d := leaves.Sub(start); names && hasStart && dated && d <= week && d >= -week && (sameBrand(parsed, b) || sameAirline(parsed, b)) {
			near = append(near, b)
		}
	}
	m := flightMatch{via: "fuzzy_match"}
	if len(coded) > 0 {
		m.key = apartKey(*parsed)
	} else if len(others) > 0 {
		m.key = firstKey(parsed.Type)
	}
	if !names && len(coded) > 0 {
		return flightMatch{booking: coded[0], adds: true}, nil
	}
	about, fills := parsed.fillsOnly(coded)
	if fills && parsed.numbersFlight() {
		return flightMatch{booking: about, adds: true}, nil
	}
	with := near
	if len(coded) > 0 {
		with, m.via = coded, "confirmation_code"
		if i := slices.IndexFunc(coded, func(b dbgen.Booking) bool { return b.ApartKey == m.key }); i >= 0 {
			with = coded[i : i+1]
		}
	}
	tied := false
	for _, b := range with {
		merge, ok := mergeFlight(b, *parsed, len(coded) > 0 && named == 1)
		if !ok || (merge.fills && b.EditedByPerson) {
			continue
		}
		merge.key = m.key
		switch d := merge.closeTo(m.merge); {
		case !m.found || d < 0:
			m.booking, m.merge, m.found, tied = b, merge, true, false
		case d == 0:
			tied = !merge.repeats
		}
	}
	if m.found && !tied {
		m.kept = m.merge.superseded
		if parsed.MailKind == mailCancellation && !m.merge.fills {
			return flightMatch{booking: m.booking, adds: true}, nil
		}
		return m, nil
	}
	for _, b := range bookings {
		if sameCode := b.ConfirmationCode.String == parsed.ConfirmationCode; b.Type == "flight" && sameCode && ((m.key != "" && b.ApartKey == m.key) || sameMail(*parsed, b)) {
			return flightMatch{booking: b, kept: true}, nil
		}
	}
	for _, b := range others {
		if sameByAnotherType(*parsed, b) {
			return flightMatch{booking: b, kept: true}, nil
		}
	}
	return flightMatch{booking: about, adds: fills, key: m.key}, nil
}

// flightLeaves is when a booked flight leaves, or midnight of the date where
// that is all there is.
func flightLeaves(b dbgen.Booking) (time.Time, bool) {
	if legs := FlightLegs(b); !b.StartTime.Valid && len(legs) > 0 {
		return legTime(legs[0].DepartureTime)
	}
	return b.StartTime.Time, b.StartTime.Valid
}

// asBooked is a mail as a booking made from it has it: its times, and for a
// flight a title that says which it is.
func (p ParsedBooking) asBooked() ParsedBooking {
	if p.Type != "flight" {
		p.keepEndZone()
		return p
	}
	if !p.namesFlight() {
		// When it was bought, most likely, and never when it leaves: that is
		// for a mail that says which flight it is.
		p.StartTime, p.EndTime, p.IssuedAt = "", "", ""
		return p
	}
	dateWithoutTime(&p)
	legs, _, _ := flightAsLegs(p.Details, p.DepartureLocation, p.ArrivalLocation)
	p.Title = cmp.Or(flightTitle(legs), p.Title)
	if p.MailKind == mailCancellation || (p.StartTime == "" && !hasTime(legs[0].DepartureTime)) {
		p.IssuedAt = "" // An older mail may still say when, or give the flight that took its place.
	}
	return p
}

// sameMail reports whether a mail says what a booking was made from: one that
// cannot be read well enough to be merged is still not to be kept twice.
func sameMail(p ParsedBooking, b dbgen.Booking) bool {
	p = p.asBooked()
	// Both stay nil for no details at all.
	var mailed, booked any
	_, _ = json.Unmarshal(p.Details, &mailed), json.Unmarshal(b.DetailsJson, &booked)
	return reflect.DeepEqual(mailed, booked) &&
		(p.namesFlight() || p.Title == b.Title) && bookingTimestamptz(p.StartTime, p.Timezone).Time.Equal(b.StartTime.Time)
}

// findFuzzyMatch finds the booking that a mail is about where no confirmation
// code says so: of its type, within a week, not booked with another company or
// under another code (sameBrand), and not of another thing (about). A failed
// lookup is an error, not a booking of its own.
func (s *Service) findFuzzyMatch(ctx context.Context, userID uuid.UUID, tripUUID pgtype.UUID, parsed *ParsedBooking) (dbgen.Booking, relation, bool, error) {
	if parsed.Type == "transfer" {
		bookings, err := s.queries.ListBookingsByTrip(ctx, dbgen.ListBookingsByTripParams{TripID: tripUUID, UserID: userID})
		if err != nil {
			return dbgen.Booking{}, unclear, false, err
		}
		closest, found := closestTransfer(parsed, parsed.withoutBesides(bookings))
		return closest, sameThingNamed, found, nil
	}
	startTime, ok := parseBookingTime(parsed.StartTime, parsed.Timezone)
	if !ok {
		// Many bookings have no start time (a manual paste, a part of a mail).
		return dbgen.Booking{}, unclear, false, nil
	}
	near, err := s.queries.FindBookingFuzzy(ctx, dbgen.FindBookingFuzzyParams{
		UserID:    userID,
		TripID:    tripUUID,
		Type:      parsed.Type,
		StartTime: pgtype.Timestamptz{Time: startTime, Valid: true},
	})
	if err != nil {
		return dbgen.Booking{}, unclear, false, err
	}
	near = slices.DeleteFunc(parsed.withoutBesides(near), func(b dbgen.Booking) bool {
		return !sameBrand(parsed, b) || (parsed.Type == "other" && !sameOther(*parsed, b))
	})
	b, rel, found := parsed.about(near, false)
	return b, rel, found, nil
}

// sameBrand reports whether nothing the two say of who they are booked with
// makes them two bookings.
func sameBrand(parsed *ParsedBooking, b dbgen.Booking) bool {
	return !otherCode(parsed, b) && (parsed.Provider == "" || b.Provider.String == "" || providerSimilar(parsed.Provider, b.Provider.String))
}

// otherCode reports whether two confirmation codes differ: those are two
// bookings, however alike their brand and dates (two hotels of one chain, two
// legs on one airline).
func otherCode(parsed *ParsedBooking, b dbgen.Booking) bool {
	newCode, oldCode := strings.TrimSpace(parsed.ConfirmationCode), strings.TrimSpace(b.ConfirmationCode.String)
	return newCode != "" && oldCode != "" && !strings.EqualFold(newCode, oldCode)
}

// sameAirline is sameBrand for a notice about a flight of that date whose
// provider is only the airline's code, taken from the flight number: one that
// does not name the airline is given that.
func sameAirline(parsed *ParsedBooking, b dbgen.Booking) bool {
	if parsed.MailKind != mailNotice || otherCode(parsed, b) {
		return false
	}
	mailed, _, _ := flightAsLegs(parsed.Details, parsed.DepartureLocation, parsed.ArrivalLocation)
	mailed[0].DepartureTime = cmp.Or(mailed[0].DepartureTime, parsed.StartTime)
	booked, _, _ := bookedLegs(b, time.UTC)
	return slices.ContainsFunc(mailed, func(l FlightLeg) bool {
		airline, _ := splitNumber(flightNumber(l))
		return airline != "" && strings.EqualFold(strings.TrimSpace(parsed.Provider), airline) && slices.ContainsFunc(booked, func(b FlightLeg) bool {
			own, _ := splitNumber(flightNumber(b))
			return own == airline && daysApart(l, b) == 0
		})
	})
}

// providerSimilar reports whether two provider strings refer to the
// same brand for the purpose of fuzzy dedup. The rule: tokenise each
// (lowercase, strip non-alphanumerics, split on whitespace) and accept
// when the shorter token list is a prefix of the longer one. This
// keeps natural extensions like "BC Ferries" / "BC Ferries Ltd" or
// "Delta" / "Delta Air Lines" together, while rejecting embedded-
// substring false positives like "Air" matching "AirBnB" and
// branch-divergent names like "Hilton Tokyo" vs "Hilton Osaka".
//
// Returns true when either input has no tokens after normalisation;
// the caller is responsible for not invoking us with empty providers.
// Token comparison is byte-equal on ASCII-normalised runes; non-ASCII
// alphabetic characters become whitespace, which is acceptable for
// the predominantly-English provider names in practice. If multilingual
// brand handling matters later, swap the normaliser for a Unicode-aware
// folding pass.
func providerSimilar(a, b string) bool {
	ta := providerTokens(a)
	tb := providerTokens(b)
	if len(ta) == 0 || len(tb) == 0 {
		return true
	}
	if len(ta) > len(tb) {
		ta, tb = tb, ta
	}
	for i, t := range ta {
		if tb[i] != t {
			return false
		}
	}
	return true
}

func providerTokens(s string) []string {
	s = strings.ToLower(strings.TrimSpace(s))
	var buf strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			buf.WriteRune(r)
		default:
			buf.WriteByte(' ')
		}
	}
	return strings.Fields(buf.String())
}

func (s *Service) parseWithAI(ctx context.Context, rawText string, typeHint string, dateContext string) (*ParsedBooking, error) {
	prompt := rawText
	if typeHint != "" {
		prompt = fmt.Sprintf("Type hint: %s\n\n%s", typeHint, rawText)
	}
	prompt = dateContext + "\n\n" + prompt

	req := &ai.ChatRequest{
		SystemPrompt: `You are a booking confirmation parser. Extract structured booking information from the text provided.
Return a JSON object with these fields:
- type: one of "flight", "hotel", "vacation_rental", "car_rental", "train", "tour", "activity", "restaurant", "ferry", "bus", "cruise", "transfer", "other", or "none" for text that books nothing and is about nothing booked, such as an advert or a newsletter. Any mail about something already booked, a receipt, a reminder or a cancellation included, has the type of what is booked. Use "hotel" for traditional hotels, hostels, B&Bs, inns, and resorts (commercial properties with a front desk). Use "vacation_rental" for whole-property rentals such as houses, cabins, villas, apartments, condos, cottages — typically from VRBO, Airbnb, or similar platforms where a guest rents an entire dwelling.
- confirmation_code: the booking/confirmation number
- provider: the company name (airline, hotel chain, ferry operator, bus company, etc.)
- title: a brief description of what is booked, not of the mail and without its confirmation code, but starting with "Cancelled: " if the text says that the booking is cancelled
- start_time: when it starts, ISO 8601 local time. Always give it when the text has a date for it, in any language, also when details has the same date: with the time of day where the text gives one ("2027-05-31T20:15"), else the date alone ("2027-05-31"). For flights, the OUTBOUND departure; for hotels and rentals, the check-in; for car rentals, the pickup; for restaurants, the reservation; for tours, activities, trains, ferries and buses, the start or departure.
- end_time: when it ends, in the same way. For flights, use the OUTBOUND arrival time. For hotels, use check-out date+time. For tours, use the end time. For ferries/buses, use arrival time.
- address: the location/address if available
- departure_location: departure city/airport/station/port (for flights, trains, ferries, buses, tours). For round-trip flights, use the OUTBOUND leg's departure.
- arrival_location: arrival city/airport/station/port (for flights, trains, ferries, buses, tours). For round-trip flights, use the OUTBOUND leg's arrival (the destination), NOT the return leg's arrival.
- num_guests: number of guests/passengers if available
- price: total price as the text has it, as a number with a dot for decimals and nothing between thousands: 45.50 for "EUR 45.50", 1234.50 for "1.234,50 €", 12000 for "¥12,000". Do not convert it to cents. If no price is found, omit it.
- price_is: "total" if price is what the whole booking costs, or now costs after a change; "part" if it is for something of it or beside it, such as a seat, a bag, an upgrade, a fee, a refund, a deposit, a difference to pay or the rest after a deposit. Where a text has both, price is the total, save as also_booked says for several bookings.
- currency: ISO 4217 currency code (e.g. "USD", "EUR", "CAD", "GBP"). Infer from currency symbols: $=USD, €=EUR, £=GBP, C$=CAD, A$=AUD, ¥=JPY. If ambiguous, use "USD".
- For flights, start_time and end_time are only ever those of the flight itself: never the day a ticket, seat or bag was bought, or a receipt or cancellation was issued.
- mail_kind: "itinerary" if the text is a booking confirmation, an e-ticket or an itinerary of all that is booked; "notice" for anything else, such as a check-in or trip reminder, a seat, gate or schedule change, a boarding pass or a receipt; "cancellation" if it says that the booking or a flight of it is cancelled and gives nothing in its place; "offer" if nothing is booked yet: a basket, a price alert, a quote, an unconfirmed request. A mail that cancels a flight and gives another in its place is a "notice", and start_time, end_time and details are those of the new flight.
- cancelled_flights: only if the text says that a flight is cancelled, or that another takes its place: the numbers of the flights that no longer go, such as ["AC1373"], without those the text only lists or says still go, and without the new ones; or ["all"] if the whole booking is cancelled.
- issued_at: ISO 8601 date and time, with its UTC offset if stated, at which the mail was first sent, from a Date or Sent line in the text: that of the forwarded message if it was forwarded, never when it was forwarded. Omit it if the text has no such line or that has no year. Never take today's date for it.
- also_booked: only for a text that itself confirms several bookings of different types, such as a package with a flight, a hotel and a transfer, or with confirmation codes of their own, or several journeys by train, bus or ferry, such as there and back or on two days (a change of trains on the way is one journey): an array with one object for each booking but the first, which is the one given at the top level. Each has all the fields above and below that apply to it, with its own type, title, times, timezone, places and details, and the top level has those of the first alone, its timezone too. Give each the price the text has for it, the top level the one of the first alone; only a price for all of them together goes to the top level. Never add prices up. Never list there a further flight of a flight booking (that is a leg), a further property or transfer trip (their details have arrays), a seat, bag, meal or insurance of a booking, or anything offered, suggested or not yet booked.
- timezone: always given when the text names the place the booking is at or starts from: its IANA timezone, such as "America/New_York", "Europe/Rome" or "America/Cancun". Work it out from the city, address, airport or station, or else from the country, as the text hardly ever states it. Omit it if the text names no place, as a short note of a change may: the language, the currency and the hour a mail was sent do not tell where a booking is. Give only names that exist: most cities have none of their own, so it is "Europe/Paris" for Strasbourg.
- timezone_place: the words of the text, exactly as they stand there, that name the city, address, airport, station or country that timezone was worked out from, such as "Porto", and not the name of a hotel, a restaurant or a tour. Omit it if there are none, and timezone with it.
- end_timezone: for trains, ferries, buses, cruises and car rentals, always given with an end_time: the IANA timezone of the place it ends at: the same name as timezone where both are in one country with one time, else that of the country it ends in, such as "Europe/Zurich" for Basel. end_time is the local time there. Omit it too if the text names no place.
- details: a type-specific JSON object with the following schema based on type:

flight: {"airline":"","flight_number":"","departure_airport":"","arrival_airport":"","arrival_timezone":"","departure_terminal":"","arrival_terminal":"","seat":"","cabin_class":"","passengers":[],"legs":[{"flight_number":"","airline":"","departure_airport":"","arrival_airport":"","departure_time":"","arrival_time":"","departure_timezone":"","arrival_timezone":"","cabin":""}]}
  For multi-segment, connecting, or round-trip flights, populate the "legs" array with one entry per flight segment (outbound leg first, then connecting segments, then return leg). Always keep the top-level flight fields (airline, flight_number, departure_airport, arrival_airport, etc.) populated with the FIRST outbound leg's values for backward compatibility. For single non-stop one-way flights, omit the "legs" array. Give each leg's times in the local time of its own airport, and its departure_timezone and arrival_timezone as the IANA timezones of its two airports. The top-level arrival_timezone is that of arrival_airport.
hotel: {"hotel_name":"","check_in_date":"","check_out_date":"","room_type":"","num_guests":0,"address":"","phone":""}
  For multi-property bookings (hostels, chains): use a "properties" array instead: {"properties":[{"hotel_name":"","address":"","check_in_date":"","check_out_date":"","room_type":"","nights":0,"rate_per_night":0}]}
vacation_rental: reuse the hotel schema ({"hotel_name":"","check_in_date":"","check_out_date":"","room_type":"","num_guests":0,"address":"","phone":""}). Put the property name/listing title in "hotel_name" and the unit/room description in "room_type" (e.g. "Entire cabin", "2BR villa").
car_rental: {"company":"","pickup_location":"","dropoff_location":"","pickup_time":"","dropoff_time":"","car_type":"","driver_name":""}
train: {"operator":"","train_number":"","departure_station":"","arrival_station":"","seat":"","car_number":"","class":""}
tour: {"tour_operator":"","tour_name":"","num_participants":0,"meeting_point":"","date":"YYYY-MM-DD","start_time":"HH:MM","duration":"","guide_name":"","price":"","stops":[{"name":"","location":"","duration":"","notes":""}]}
activity: {"operator":"","activity_name":"","location":"","num_guests":0,"date":"YYYY-MM-DD","start_time":"HH:MM","duration":"","guide_name":"","price":"","notes":""}
restaurant: {"restaurant_name":"","cuisine":"","party_size":0,"notes":""}
ferry: {"operator":"","vessel_name":"","departure_port":"","arrival_port":"","departure_time":"","arrival_time":"","cabin_type":"","deck":"","num_passengers":0,"vehicle_included":false}
bus: {"operator":"","route_number":"","departure_station":"","arrival_station":"","departure_time":"","arrival_time":"","seat":"","class":"","platform":""}
cruise: {"cruise_line":"","ship_name":"","departure_port":"","arrival_port":"","cabin_number":"","cabin_type":"","deck":"","num_passengers":0,"ports_of_call":[]}
transfer: {"operator":"","vehicle_type":"","pickup_location":"","dropoff_location":"","pickup_time":"","num_passengers":0,"driver_name":"","flight_number":"","trips":[{"pickup_location":"","dropoff_location":"","pickup_time":"","flight_number":"","driver_name":""}]}
  pickup_time is the date and time of the pickup (ISO 8601, local time), and start_time is the same. Where the text gives no pickup time but the landing time of the flight the driver meets, that is the pickup time. For a pickup of a departing flight, never take the flight's departure for it.
  If the text has more than one trip, such as an arrival pickup and a return pickup, populate the "trips" array with one entry per trip, each with its own places, pickup_time and flight_number, in order of date. The way back leaves from where the first trip ends and ends where it began, unless the text says otherwise. Keep the top-level pickup_location, dropoff_location, pickup_time, driver_name and flight_number, and start_time, those of the FIRST trip, and omit end_time. For a single trip, omit the "trips" array.

Dates without a year: confirmations often omit it. Take the year that puts the date inside the trip's dates when they are given, otherwise the date's next occurrence on or after today. Both are stated before the text.

A date with no time of day: give the date alone (YYYY-MM-DD). Never fill in a time, 00:00 included.

Only include fields that are present in the source text. Return ONLY valid JSON, no other text.`,
		Messages: []ai.Message{
			{Role: "user", Content: prompt},
		},
		// 4096 handled most single-property artifacts, but multi-stop hostel
		// bookings (3+ properties) produce larger JSON and were hitting MAX_TOKENS
		// (see toqui-backend#169). 16384 gives headroom for the largest multi-
		// property artifacts without breaking single-property cost economics.
		MaxTokens:   16384,
		Temperature: 0,
	}

	eventCh, err := s.aiProvider.ChatStream(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("AI parse: %w", err)
	}

	var response strings.Builder
	for event := range eventCh {
		switch event.Type {
		case ai.EventTextDelta:
			response.WriteString(event.Text)
		case ai.EventError:
			return nil, fmt.Errorf("AI parse stream error: %w", event.Error)
		}
	}

	raw := stripCodeFences(response.String())

	parsed, err := parsedMail([]byte(raw))
	if err != nil {
		return nil, fmt.Errorf("unmarshal AI response: %w", err)
	}

	if parsed.booksNothing() || parsed.onlyOffers(rawText) {
		return nil, ErrNotABooking
	}
	parsed.tidy()
	return &parsed, nil
}

// tidy puts right what the parser is known to get wrong.
func (p *ParsedBooking) tidy() {
	// Validate booking type against known values. The AI may hallucinate
	// unknown types; normalize them to "other" for safe storage.
	p.Type = normalizeBookingType(p.Type)
	if p.MailKind == mailOffer {
		p.MailKind = mailNotice
	}
	p.priced()
	for _, said := range []*string{&p.Title, &p.Provider, &p.Address, &p.DepartureLocation, &p.ArrivalLocation} {
		// Two cells of a table (email.Parse).
		*said = strings.ReplaceAll(*said, " | ", ", ")
	}
	p.Details = bytes.ReplaceAll(p.Details, []byte(" | "), []byte(", "))
	p.Title = withoutCode(p.Title, p.ConfirmationCode)
	if p.Type == "flight" {
		p.Details = dropEmptyLegs(p.Details)
	}
	dropOffSeasonOffsets(p)
}

// ErrNotABooking is for text that no booking can be read from.
var ErrNotABooking = errors.New("no booking found in the text")

// booksNothing reports whether the parser says that a text books nothing, and
// nothing else in its answer says otherwise: a real booking would be lost.
func (p ParsedBooking) booksNothing() bool {
	details := strings.TrimSpace(string(p.Details))
	return strings.EqualFold(strings.TrimSpace(p.Type), "none") &&
		p.ConfirmationCode+p.StartTime+p.EndTime == "" && p.MailKind != mailCancellation &&
		(details == "" || details == "null" || details[0] == '{' && len(saidIn(p.Details)) == 0)
}

// onlyOffers reports whether a mail is about something that is not booked yet: a
// basket left behind, a price alert, a quote or a request. The parser says the
// same of an upgrade offered for a booked flight, of a booking still to be paid
// and of a room kept on option. So the mail is refused only if its own words say
// so too, and kept if it has a booking's code or says that something is held or
// confirmed: a booking lost is worse than an offer saved.
func (p ParsedBooking) onlyOffers(text string) bool {
	return p.MailKind == mailOffer && len(p.AlsoBooked)+len(p.CancelledFlights) == 0 &&
		unbooked.MatchString(text) && !held.MatchString(text) &&
		!settled.MatchString(denials.ReplaceAllString(text, " ")) && !codesABooking(text, p.ConfirmationCode)
}

var (
	unbooked = regexp.MustCompile(`(?i)` + strings.Join([]string{
		`\b(?:your|the|shopping|abandoned) (?:basket|cart)\b|\b(?:basket|cart) (?:is|will)\b`,
		`\b(?:quot(?:e|ation)|estimate|proposal|enquiry|inquiry|wait(?:ing )?list|(?:price|fare) (?:alert|drop|watch))`,
		`\b(?:your|the|this|a|booking|reservation|availability) request\b|\brequest (?:sent|received|pending|to book)`,
		denied,
		`\b(?:complete|finish|continue|resume) (?:your |the )?(?:book|reserv|purchase|order)`,
		`\bwould you like (?:me|us) to (?:book|reserve)`,
		`warenkorb|angebot|anfrage|preisalarm|warteliste`,
		`\b(?:panier|devis|demande|alerte|proposition)|liste d.attente`,
		`\b(?:carrito|cesta|presupuesto|solicitud|alerta|propuesta)|lista de espera`,
		`\b(?:carrello|preventiv|richiesta|proposta)|lista d.attesa`,
		`\b(?:carrinho|orçamento|solicitação|pedido de (?:reserva|orçamento))`,
		`\b(?:offerte|aanvraag|winkelwagen)`,
		`リクエスト|カート|見積|キャンセル待ち|购物车|报价`,
	}, "|"))
	held = regexp.MustCompile(`(?i)\b(?:(?:provisional|tentative|provisoire|provvisori|vorläufig)\pL*\s+(?:book|reserv|réserv|buchung|prenota)|(?:book|reserv|réserv|prenota)\pL*\s+(?:provisional|tentative|provisoire|provvisori)|(?:holding|held|keeping|kept|reserved|booked)\b.{0,60}\bfor you\b)`)

	// settled is of a text that says of anything that it is booked, once what it
	// says is not, or not yet, is taken out.
	settled = regexp.MustCompile(`(?i)` + strings.Join([]string{
		`\b(?:confirmed|accepted|approved|booked|reserved)\b`,
		`bestätigt|angenommen|akzeptiert|genehmigt|reserviert|gebucht`,
		`bevestigd|geaccepteerd|goedgekeurd|gereserveerd|geboekt`,
		`\b(?:confirm|accept|approuv|valid|réserv)ée?s?(?:\PL|$)|\best [àa] vous`,
		`\b(?:confirmad|aceptad|aprobad|reservad|aceit|aprovad)[oa]s?\b|\bse ha (?:confirm|acept|aprob|reserv)ado`,
		`\b(?:confermat|accettat|approvat|prenotat|riservat)[oaie]\b`,
		`予約(?:が|は)?確定|予約完了|承認され|承りました|预订成功|已确认`,
		// "Please confirm" is of an offer.
		`\b(?:we|i) (?:\pL+ )?confirm\b|\b(?:pleased|happy|delighted|glad|pleasure) to confirm\b|\b(?:booking|reservation) confirmation\b`,
		`bestätigen wir|(?:wir|ich) bestätige|(?:buchungs|reservierungs)bestätigung`,
		`\bconfirmons\b|plaisir de (?:vous )?confirmer|confirmation de (?:votre )?réservation`,
		`\bconfirmamos\b|\bconfirmación de (?:su |tu |la )?(?:reserva|solicitud)|\bconfirmação d[ae]`,
		`\bconfermiamo\b|\bconferma (?:della|di) prenotazione|bevestigen wij|wij bevestigen|(?:boekings|reserverings)bevestiging`,
	}, "|"))
	denials = regexp.MustCompile(`(?i)` + denied + `|` + strings.Join([]string{
		`\brights reserved|\b(?:is|are|was|were) fully booked`,
		`\b(?:once|until|when|if|after|before|unless|awaiting)\s+(?:(?:it|this|that|they|we|(?:your|the|our) \pL+)\s+)?(?:(?:is|are|has|have|been|gets?)\s+){0,2}(?:confirmed|accepted|approved|booked|reserved)\b`,
		`\b(?:be|being|get)(?: \pL+)? (?:confirmed|accepted|approved|booked|reserved)\b`,
		`\b(?:sobald|wenn|falls|bis|erst)\s+(?:(?:sie|es|diese|(?:ihre|die|der) \pL+)\s+)?(?:bestätigt|angenommen|akzeptiert|reserviert|gebucht)`,
		`\b(?:une fois|dès que|lorsque|quand|si)\s+(?:(?:elle|il|votre \pL+|la \pL+)\s+)?(?:(?:est|sera|a été)\s+)?(?:confirm|accept|valid|réserv)ée?s?`,
		`\b(?:una vez|cuando|quando|hasta que|até que|si|será|sarà|assim que|appena)\s+(?:(?:su|la|il|a|sua) \pL+\s+)?(?:(?:esté|está|sea|sia|è|for|estiver)\s+)?(?:confirmad|aceptad|reservad|aceit|confermat|accettat|prenotat)[oaie]s?`,
	}, "|"))
)

// denied is what says in so many words that something is not booked.
const denied = `(?:\bnot|n't|\bnothing)\b[^.;:,|\n]{0,20}\b(?:booked|reserved|confirmed|accepted|completed?|finished|finali[sz]ed)\b` +
	`|\bnot (?:yet )?an? (?:confirmed )?(?:book|reserv|confirm)|\bcould not (?:book|reserve)` +
	`|noch nicht[^.;:,!?|\n]{0,40}|nicht (?:abgeschlossen|bestätigt|gebucht|reserviert)` +
	`|pas encore[^.;:,!?|\n]{0,40}|pas (?:finalis|termin|confirm)\pL*` +
	`|(?:aún|todavía) no[^.;:,!?|\n]{0,40}|no (?:has|está) (?:termin|complet|finaliz|confirm)\pL*` +
	`|non (?:è |hai )?(?:ancora|complet|termin|confermat)[^.;:,!?|\n]{0,40}` +
	`|ainda não[^.;:,!?|\n]{0,40}|nog niet[^.;:,!?|\n]{0,40}` +
	`|確定していません|未確定|尚未确认`

var numberOfAnOffer = regexp.MustCompile(`(?i)\b(?:quot|request|enquir|inquir|propos|offer|devis|demande|angebot|anfrage|presupuesto|solicitud|preventiv|richiesta)`)

// codesABooking is false of no code, and of one that a text only ever calls that
// of a quote or a request.
func codesABooking(text, code string) bool {
	if code = strings.TrimSpace(code); code == "" {
		return false
	}
	named := false
	for line := range strings.Lines(text) {
		if strings.Contains(line, code) {
			if !numberOfAnOffer.MatchString(line) || aBooking.MatchString(line) {
				return true
			}
			named = true
		}
	}
	return !named
}

var aBooking = regexp.MustCompile(`(?i)book|reserv|réserv|buchung|prenota|boeking|confirmation|confirmaci|conferma|bestätig|bevestig|予約`)

// validBookingTypes is the set of booking types supported by the system.
var validBookingTypes = map[string]bool{
	"flight":          true,
	"hotel":           true,
	"vacation_rental": true,
	"car_rental":      true,
	"train":           true,
	"tour":            true,
	"activity":        true,
	"restaurant":      true,
	"ferry":           true,
	"bus":             true,
	"cruise":          true,
	"transfer":        true,
	"other":           true,
}

// normalizeBookingType validates the AI-generated booking type against known
// values. Unknown types are mapped to "other" to prevent arbitrary string
// values from being stored in the database.
func normalizeBookingType(t string) string {
	t = strings.ToLower(strings.TrimSpace(t))
	if validBookingTypes[t] {
		return t
	}
	return "other"
}

// stripCodeFences removes markdown code fences (```json ... ```) that AI
// models often wrap around JSON output.
func stripCodeFences(s string) string {
	trimmed := strings.TrimSpace(s)
	// Handle ```json ... ``` or ``` ... ```
	if strings.HasPrefix(trimmed, "```") {
		// Remove opening fence (```json or ```)
		idx := strings.Index(trimmed, "\n")
		if idx != -1 {
			trimmed = trimmed[idx+1:]
		}
		// Remove closing fence
		trimmed = strings.TrimSuffix(trimmed, "```")
		trimmed = strings.TrimSpace(trimmed)
	}
	return trimmed
}

// Update edits a booking of userID's. On a trip, its plan items take its new
// times and the trip's dates follow, with the edit or not at all.
func (s *Service) Update(ctx context.Context, userID, bookingID uuid.UUID, edit Edit) (*dbgen.Booking, error) {
	edit.ID = bookingID
	edit.UserID = userID
	existing, err := s.queries.GetBookingByID(ctx, dbgen.GetBookingByIDParams{ID: bookingID, UserID: userID})
	if err != nil {
		return nil, fmt.Errorf("update booking: %w", err)
	}
	if !existing.TripID.Valid {
		if err := edit.of(dbgen.Trip{}, existing); err != nil {
			return nil, fmt.Errorf("update booking: %w", err)
		}
		booking, err := s.queries.UpdateBooking(ctx, edit.UpdateBookingParams)
		if err != nil {
			return nil, fmt.Errorf("update booking: %w", err)
		}
		return &booking, nil
	}
	var booking dbgen.Booking
	err = s.onTrip(ctx, existing.TripID.Bytes, bookingChange{booking: bookingID, byPerson: true}, func(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip) error {
		// A mail may have changed it since.
		var err error
		if existing, err = q.LockBooking(ctx, dbgen.LockBookingParams{ID: bookingID, UserID: userID}); err != nil {
			return err
		}
		if err := edit.of(tr, existing); err != nil {
			return err
		}
		if edit.ApartKey, err = keyUnderCode(ctx, q, existing, edit); err != nil {
			return err
		}
		if booking, err = q.UpdateBooking(ctx, edit.UpdateBookingParams); err != nil {
			return err
		}
		had := planBefore{parts: planParts(tr, existing), of: &existing}
		// A name for flights there and back says less of the first than its own.
		renames := len(LaterJourneys(existing)) == 0
		for _, it := range planItems(tr, existing) {
			if renames {
				had.titles = append(had.titles, it.title)
			}
			had.marks = append(had.marks, it.mark)
		}
		return syncPlanItems(ctx, q, tr, userID, bookingID, had)
	})
	if err != nil {
		return nil, fmt.Errorf("update booking: %w", err)
	}
	return &booking, nil
}

// keyUnderCode is the apart_key b is to have where a person gives it a code that
// another of their bookings on the trip has.
func keyUnderCode(ctx context.Context, q *dbgen.Queries, b dbgen.Booking, edit Edit) (pgtype.Text, error) {
	code, _ := edit.ConfirmationCode.(string)
	if code == "" || code == b.ConfirmationCode.String {
		return pgtype.Text{}, nil
	}
	others, err := q.ListBookingsByTrip(ctx, dbgen.ListBookingsByTripParams{TripID: b.TripID, UserID: b.UserID})
	if err != nil {
		return pgtype.Text{}, fmt.Errorf("list bookings: %w", err)
	}
	others = slices.DeleteFunc(others, func(o dbgen.Booking) bool { return o.ID == b.ID || o.ConfirmationCode.String != code })
	return pgtype.Text{String: freeKey(b.ApartKey, others), Valid: true}, nil
}

type CostSummary struct {
	Currency     string
	TotalCents   int64
	BookingCount int64
}

// GetTripCostSummary is CostsOf for the bookings ForMember gives the reader.
func (s *Service) GetTripCostSummary(ctx context.Context, userID, tripID uuid.UUID) ([]CostSummary, error) {
	bookings, err := ForMember(ctx, s.queries, userID, tripID)
	if err != nil {
		return nil, fmt.Errorf("get trip cost summary: %w", err)
	}
	return CostsOf(bookings), nil
}

// CostsOf adds up, by currency, what bookings cost that are not cancelled. A
// price with no currency counts as dollars.
func CostsOf(bookings []dbgen.Booking) []CostSummary {
	summaries := []CostSummary{}
	for _, b := range bookings {
		if b.PriceCents.Int64 <= 0 || Cancelled(b) {
			continue
		}
		currency := cmp.Or(b.Currency.String, "USD")
		i := slices.IndexFunc(summaries, func(c CostSummary) bool { return c.Currency == currency })
		if i < 0 {
			i = len(summaries)
			summaries = append(summaries, CostSummary{Currency: currency})
		}
		summaries[i].TotalCents += b.PriceCents.Int64
		summaries[i].BookingCount++
	}
	slices.SortStableFunc(summaries, func(a, b CostSummary) int { return cmp.Compare(b.TotalCents, a.TotalCents) })
	return summaries
}

// ListByTrip is ForMember.
func (s *Service) ListByTrip(ctx context.Context, userID uuid.UUID, tripID uuid.UUID) ([]dbgen.Booking, error) {
	return ForMember(ctx, s.queries, userID, tripID)
}

// ConfirmationCodesByTrip returns the confirmation code of every booking on
// the trip, whoever added it.
func (s *Service) ConfirmationCodesByTrip(ctx context.Context, tripID uuid.UUID) ([]string, error) {
	return s.queries.ListConfirmationCodesByTrip(ctx, pgtype.UUID{Bytes: tripID, Valid: true})
}

func (s *Service) GetByID(ctx context.Context, userID, bookingID uuid.UUID) (*dbgen.Booking, error) {
	booking, err := s.queries.GetBookingByID(ctx, dbgen.GetBookingByIDParams{
		ID:     bookingID,
		UserID: userID,
	})
	if err != nil {
		return nil, fmt.Errorf("get booking: %w", err)
	}
	return &booking, nil
}

// Delete removes a booking owned by userID. Returns (deleted, error) where
// deleted is true when the row actually existed and belonged to userID.
// When deleted is false and error is nil, the booking either did not exist
// or belonged to a different user — callers should treat this as a no-op
// (HTTP idempotent DELETE semantics) but may audit the miss.
//
// On a trip, the plan items that stand for the booking go with it and the
// trip's dates follow, with the delete or not at all: deleting a booking
// that moved the dates is how they are put back.
func (s *Service) Delete(ctx context.Context, userID, bookingID uuid.UUID) (bool, error) {
	args := dbgen.DeleteBookingParams{ID: bookingID, UserID: userID}
	existing, err := s.queries.GetBookingByID(ctx, dbgen.GetBookingByIDParams{ID: bookingID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !existing.TripID.Valid {
		rows, err := s.queries.DeleteBooking(ctx, args)
		return rows > 0, err
	}
	var rows int64
	err = s.onTrip(ctx, existing.TripID.Bytes, bookingChange{booking: bookingID}, func(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip) error {
		// Before the booking goes: the foreign key would only unlink them.
		if err := q.DeleteBookingItems(ctx, dbgen.DeleteBookingItemsParams{
			BookingID: pgtype.UUID{Bytes: bookingID, Valid: true},
			TripID:    tr.ID,
		}); err != nil {
			return err
		}
		var err error
		rows, err = q.DeleteBooking(ctx, args)
		return err
	})
	return rows > 0, err
}

// LinkToTrip moves a booking of userID's onto a trip they can edit. As with
// an import, the booking is written first and what follows is best-effort:
// its items go on that trip's plan and off the plan of the trip it left, and
// each trip's dates follow.
func (s *Service) LinkToTrip(ctx context.Context, userID, bookingID, tripID uuid.UUID) (*dbgen.Booking, error) {
	// Read before the move for the trip it leaves. A miss is the gated
	// update's to report.
	before, err := s.queries.GetBookingByID(ctx, dbgen.GetBookingByIDParams{ID: bookingID, UserID: userID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("link booking: %w", err)
	}
	// Authz-gated re-link (#361 P1 fix). The old LinkBookingToTrip
	// query verified booking ownership but not the target trip, so
	// any user could re-associate their own booking with a victim's
	// trip. The gated variant requires both booking ownership AND
	// edit rights on the target trip. Predicate miss → ErrNoRows →
	// trip.ErrNotOwnerOrEditor.
	booking, err := s.queries.LinkBookingToTripForOwnerOrEditor(ctx, dbgen.LinkBookingToTripForOwnerOrEditorParams{
		ID:     bookingID,
		TripID: pgtype.UUID{Bytes: tripID, Valid: true},
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, trip.ErrNotOwnerOrEditor
		}
		return nil, fmt.Errorf("link booking: %w", err)
	}
	if before.TripID == booking.TripID {
		return &booking, nil
	}
	if before.TripID.Valid {
		err := s.onTrip(ctx, before.TripID.Bytes, bookingChange{}, func(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip) error {
			return q.DeleteBookingItems(ctx, dbgen.DeleteBookingItemsParams{BookingID: pgtype.UUID{Bytes: bookingID, Valid: true}, TripID: tr.ID})
		})
		if err != nil {
			slog.WarnContext(ctx, "take booking off the trip it left failed", "user_id", userID, "booking_id", bookingID, "trip_id", uuid.UUID(before.TripID.Bytes), "error", err)
		}
	}
	err = s.onTrip(ctx, tripID, bookingChange{booking: bookingID}, func(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip) error {
		return syncPlanItems(ctx, q, tr, userID, bookingID, planBefore{})
	})
	if err != nil {
		slog.WarnContext(ctx, "put booking on its trip failed", "user_id", userID, "booking_id", bookingID, "trip_id", tripID, "error", err)
	}
	return &booking, nil
}

type ExtractFieldResult struct {
	Answer          string         `json:"answer"`
	ExtractedFields map[string]any `json:"extracted_fields,omitempty"`
}

func (s *Service) ExtractField(ctx context.Context, userID, bookingID uuid.UUID, question string) (*ExtractFieldResult, error) {
	b, err := s.queries.GetBookingByID(ctx, dbgen.GetBookingByIDParams{
		ID:     bookingID,
		UserID: userID,
	})
	if err != nil {
		return nil, fmt.Errorf("get booking: %w", err)
	}

	rawSource := ""
	if b.RawSource.Valid {
		rawSource = b.RawSource.String
	}
	if rawSource == "" {
		return nil, fmt.Errorf("no raw source available for re-extraction")
	}

	req := &ai.ChatRequest{
		SystemPrompt: `You are a booking information extractor. Given raw booking source text and a question, answer the question based on the source.
Return a JSON object with:
- answer: your direct answer to the question
- extracted_fields: a map of field names to values for any structured data you extracted while answering

Return ONLY valid JSON, no other text.`,
		Messages: []ai.Message{
			{Role: "user", Content: fmt.Sprintf("Source:\n%s\n\nQuestion: %s", rawSource, question)},
		},
		// Bumped from 1024 alongside the parser bump (#150) to give multi-field
		// extractions room to breathe, since Gemini can produce chattier JSON
		// than Claude for the same prompt.
		MaxTokens:   2048,
		Temperature: 0,
	}

	eventCh, err := s.aiProvider.ChatStream(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("AI extract: %w", err)
	}

	var response strings.Builder
	for event := range eventCh {
		switch event.Type {
		case ai.EventTextDelta:
			response.WriteString(event.Text)
		case ai.EventError:
			return nil, fmt.Errorf("AI extract stream error: %w", event.Error)
		}
	}

	raw := stripCodeFences(response.String())

	var result ExtractFieldResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		// If JSON parsing fails, treat the entire response as the answer
		slog.Warn("failed to parse AI extract response as JSON, using raw text",
			"booking_id", bookingID, "error", err)
		return &ExtractFieldResult{Answer: raw}, nil
	}

	return &result, nil
}

// WithClock makes s read the time from now. What an import does depends on
// today's date, so a test that imports dated bookings pins it.
func (s *Service) WithClock(now func() time.Time) *Service {
	s.now = now
	return s
}

func (s *Service) today() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// tripFor returns the booking's trip. The lookup is best-effort: a booking
// still parses without it.
func (s *Service) tripFor(ctx context.Context, userID uuid.UUID, tripUUID pgtype.UUID) (dbgen.Trip, bool) {
	if !tripUUID.Valid {
		return dbgen.Trip{}, false
	}
	trip, err := s.queries.GetTripByIDOrCollaborator(ctx, dbgen.GetTripByIDOrCollaboratorParams{ID: tripUUID.Bytes, UserID: userID})
	return trip, err == nil
}

// dateContext tells the parser today's date and the trip's dates when it has
// both, so it can supply a year the text leaves out.
func dateContext(today time.Time, trip dbgen.Trip, dated bool) string {
	out := "Today's date: " + today.Format("2006-01-02") + "."
	if dated {
		out += " The trip runs from " + trip.StartDate.Time.Format("2006-01-02") +
			" to " + trip.EndDate.Time.Format("2006-01-02") + "."
	}
	return out
}

// correctLastYear moves a booking forward one year when the parser gave it a
// date already past that, one year on, falls inside its trip: the usual
// result of a confirmation that omits the year. Anything else is left alone,
// including every booking of a trip a year or longer, where both years can be
// right. A flight's legs then follow its start (legsNextYear).
func correctLastYear(parsed *ParsedBooking, today time.Time, trip dbgen.Trip) {
	startNextYear(parsed, today, trip)
	if start, ok := parseBookingTime(parsed.StartTime, parsed.Timezone); ok {
		parsed.Details = legsNextYear(parsed.Type, parsed.Details, start)
	}
}

// yearAhead stands in for the dates of a trip that has none: the year from
// when the mail was sent, or from today, with past the time before which a
// booking is taken for last year's. A receipt can come weeks after what it is
// for. Where no mail says when it was sent, a trip just over may be what is
// being entered, so the nearer of the two years is taken. A mail that prints
// the year is left alone.
func yearAhead(parsed *ParsedBooking, rawText string, today time.Time) (frame dbgen.Trip, past time.Time, ok bool) {
	from, past := today, today.AddDate(0, -6, 0)
	if issued, _, ok := parsed.issued(); ok {
		from, past = issued, issued.AddDate(0, 0, -60)
	}
	if parsed.printsYear(rawText) {
		return dbgen.Trip{}, today, false
	}
	return dbgen.Trip{
		StartDate: pgtype.Date{Time: from, Valid: true},
		EndDate:   pgtype.Date{Time: from.AddDate(1, 0, -1), Valid: true},
	}, past, true
}

var (
	dateLine  = regexp.MustCompile(`(?im)^[>*\s]*(?:date|sent|fecha|enviado|envoyé)\b.{0,3}:.*$`)
	wroteLine = regexp.MustCompile(`(?im)^[>*\s]*(?:on|el|le) .*\b(?:wrote|escribió|a écrit)\s*:.*$`)
)

// printsYear reports whether a mail has the year of the booking's start or end
// in it: in four digits, in two, or run together with the day and month. The
// lines that say when the mail was sent are not about the booking; a receipt
// has a Date line too, so one counts as such only on the day the mail was
// issued. A two-digit number that is something else counts as the year, which
// is then left as the parser read it.
func (p ParsedBooking) printsYear(rawText string) bool {
	text := wroteLine.ReplaceAllString(rawText, "")
	if issued, err := time.Parse(time.DateOnly, p.IssuedAt[:min(10, len(p.IssuedAt))]); err == nil {
		day := regexp.MustCompile(fmt.Sprintf(`(?:^|\D)0?%d(?:\D|$)`, issued.Day()))
		text = dateLine.ReplaceAllStringFunc(text, func(line string) string {
			if day.MatchString(line) {
				return ""
			}
			return line
		})
	}
	for _, s := range []string{p.StartTime, p.EndTime} {
		at, err := time.Parse(time.DateOnly, s[:min(10, len(s))])
		if err != nil {
			continue
		}
		if regexp.MustCompile(at.Format(`(?:^|\D)2006|(?:^|[^\d:])06(?:\D|$)`)).MatchString(text) {
			return true
		}
		for _, layout := range []string{"020106", "010206", "060102", "02012006", "01022006"} {
			if strings.Contains(text, at.Format(layout)) {
				return true
			}
		}
	}
	return false
}

func startNextYear(parsed *ParsedBooking, today time.Time, trip dbgen.Trip) {
	shifted, newStart, ok := onTripNextYear(parsed.StartTime, parsed.Timezone, today, trip)
	if !ok {
		return
	}
	parsed.StartTime = shifted
	if end, ok := parseBookingTime(parsed.EndTime, parsed.Timezone); ok && end.Before(newStart) {
		parsed.EndTime = nextYear(parsed.EndTime)
	}
}

// onTripNextYear is a time already past one year on, if that is within the trip.
func onTripNextYear(s, tz string, today time.Time, trip dbgen.Trip) (shifted string, at time.Time, ok bool) {
	if !trip.EndDate.Time.Before(trip.StartDate.Time.AddDate(1, 0, 0)) {
		return s, at, false
	}
	start, ok := parseBookingTime(s, tz)
	if !ok || !start.Before(today) {
		return s, at, false
	}
	// A day of slack each side: trip dates are local, start is an instant.
	from := trip.StartDate.Time.AddDate(0, 0, -1)
	to := trip.EndDate.Time.AddDate(0, 0, 2)
	next := start.AddDate(1, 0, 0)
	if next.Before(from) || !next.Before(to) {
		return s, at, false
	}
	shifted = nextYear(s)
	at, ok = parseBookingTime(shifted, tz) // Feb 29 has no next-year twin
	return shifted, at, ok
}

// tripsNextYear is correctLastYear for the trips of a transfer. One moved a year
// on takes along any more than half a year before it, also one past the trip.
func tripsNextYear(trips []TransferTrip, tz string, today time.Time, tr dbgen.Trip) {
	for _, moved := range trips {
		_, at, ok := onTripNextYear(moved.PickupTime, tz, today, tr)
		for i, t := range trips {
			leaves, dated := parseBookingTime(t.PickupTime, tz)
			if _, valid := legTime(nextYear(t.PickupTime)); ok && dated && valid && leaves.Before(at.AddDate(0, -6, 0)) {
				trips[i].PickupTime = nextYear(t.PickupTime)
			}
		}
	}
}

// legsNextYear moves forward one year each time of a flight's legs that is
// more than half a year before start, the booking's own: no ticket runs that
// long, so the leg was read into the year before. The legs are what dates
// the booking on its trip. The other fields of details are kept as they came.
func legsNextYear(bookingType string, details json.RawMessage, start time.Time) json.RawMessage {
	var d map[string]json.RawMessage
	var legs []map[string]json.RawMessage
	if bookingType != "flight" || json.Unmarshal(details, &d) != nil || json.Unmarshal(d["legs"], &legs) != nil {
		return details
	}
	moved := false
	for _, leg := range legs {
		for _, key := range []string{"departure_time", "arrival_time"} {
			var s string
			if json.Unmarshal(leg[key], &s) != nil {
				continue
			}
			t, ok := legTime(s)
			if !ok || !t.Before(start.AddDate(0, -6, 0)) {
				continue
			}
			if _, ok := legTime(nextYear(s)); !ok {
				continue
			}
			leg[key], _ = json.Marshal(nextYear(s))
			moved = true
		}
	}
	if !moved {
		return details
	}
	var err error
	if d["legs"], err = json.Marshal(legs); err != nil {
		return details
	}
	out, err := json.Marshal(d)
	if err != nil {
		return details
	}
	return out
}

// nextYear adds one to the leading YYYY of an ISO 8601 date or datetime.
func nextYear(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 5 || s[4] != '-' {
		return s
	}
	y, err := strconv.Atoi(s[:4])
	if err != nil {
		return s
	}
	return fmt.Sprintf("%04d", y+1) + s[4:]
}
