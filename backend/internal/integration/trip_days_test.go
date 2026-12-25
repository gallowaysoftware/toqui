//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/gen/toqui/v1/toquiv1connect"
	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/location"
	"github.com/gallowaysoftware/toqui/backend/internal/persona"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

type dayView struct{ id, date string }

func itineraryDays(t *testing.T, handler *handlers.TripHandler, userID, tripID uuid.UUID) map[int32]dayView {
	t.Helper()
	resp, err := handler.GetItinerary(auth.ContextWithUserID(context.Background(), userID),
		connect.NewRequest(&toquiv1.GetItineraryRequest{TripId: tripID.String()}))
	if err != nil {
		t.Fatalf("GetItinerary: %v", err)
	}
	days := map[int32]dayView{}
	for _, d := range resp.Msg.Itinerary.Days {
		days[d.DayNumber] = dayView{id: d.Id, date: d.Date}
	}
	return days
}

func TestGetItinerary_DaysKeepTheirIDsAndFollowTheTripDates(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "trip-days-111", Valid: true},
		Email:    "trip-days@example.com",
		Name:     pgtype.Text{String: "Days", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	start := time.Date(2027, 3, 30, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 4, 2, 0, 0, 0, 0, time.UTC)
	tr, err := tripSvc.Create(ctx, user.ID, "Month Boundary", "", &start, &end)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	for _, item := range []struct {
		day   int
		title string
	}{{1, "Arrive"}, {3, "Museum"}, {3, "Dinner"}, {4, "Fly home"}} {
		if _, err := tripSvc.CreateItineraryItemForOwnerOrEditor(ctx, user.ID, tr.ID, item.day, 1, "activity", item.title, "", nil, "", trip.Times{}); err != nil {
			t.Fatalf("create item %q: %v", item.title, err)
		}
	}

	handler := handlers.NewTripHandler(tripSvc, nil, nil, queries)
	first := itineraryDays(t, handler, user.ID, tr.ID)
	second := itineraryDays(t, handler, user.ID, tr.ID)

	wantDates := map[int32]string{1: "2027-03-30", 3: "2027-04-01", 4: "2027-04-02"}
	if len(first) != len(wantDates) {
		t.Fatalf("got days %v, want days 1, 3 and 4", first)
	}
	for dayNumber, want := range wantDates {
		if first[dayNumber].date != want {
			t.Errorf("day %d: date %q, want %q", dayNumber, first[dayNumber].date, want)
		}
		if first[dayNumber].id == "" || first[dayNumber].id != second[dayNumber].id {
			t.Errorf("day %d: id %q on one read and %q on the next", dayNumber, first[dayNumber].id, second[dayNumber].id)
		}
	}
	if first[1].id == first[3].id || first[3].id == first[4].id {
		t.Errorf("days share an id: %v", first)
	}

	// Moving the trip moves every day's date and leaves the ids alone.
	moved := time.Date(2028, 2, 28, 0, 0, 0, 0, time.UTC)
	movedEnd := time.Date(2028, 3, 2, 0, 0, 0, 0, time.UTC)
	if _, err := tripSvc.Update(ctx, user.ID, tr.ID, "", "", "", &moved, &movedEnd, nil, "", "", "", ""); err != nil {
		t.Fatalf("move trip: %v", err)
	}
	after := itineraryDays(t, handler, user.ID, tr.ID)
	for dayNumber, want := range map[int32]string{1: "2028-02-28", 3: "2028-03-01", 4: "2028-03-02"} {
		if after[dayNumber].date != want {
			t.Errorf("after the move, day %d: date %q, want %q", dayNumber, after[dayNumber].date, want)
		}
		if after[dayNumber].id != first[dayNumber].id {
			t.Errorf("after the move, day %d changed id from %q to %q", dayNumber, first[dayNumber].id, after[dayNumber].id)
		}
	}

	undated, err := tripSvc.Create(ctx, user.ID, "No Dates", "", nil, nil)
	if err != nil {
		t.Fatalf("create undated trip: %v", err)
	}
	if _, err := tripSvc.CreateItineraryItemForOwnerOrEditor(ctx, user.ID, undated.ID, 1, 1, "activity", "Arrive", "", nil, "", trip.Times{}); err != nil {
		t.Fatalf("create item: %v", err)
	}
	loose := itineraryDays(t, handler, user.ID, undated.ID)
	if loose[1].date != "" {
		t.Errorf("a trip without dates gave day 1 the date %q", loose[1].date)
	}
	if loose[1].id == "" || loose[1].id != itineraryDays(t, handler, user.ID, undated.ID)[1].id || loose[1].id == first[1].id {
		t.Errorf("an undated trip's day 1 needs a stable id of its own, got %q (the other trip's is %q)", loose[1].id, first[1].id)
	}
}

func TestCreateTripTool_SavesTheDatesTheTravelerGave(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "create-trip-dates-111", Valid: true},
		Email:    "create-trip-dates@example.com",
		Name:     pgtype.Text{String: "Dates", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	run := func(tool interface {
		Execute(context.Context, json.RawMessage) (json.RawMessage, error)
	}, args string) map[string]string {
		t.Helper()
		raw, err := tool.Execute(ctx, json.RawMessage(args))
		if err != nil {
			t.Fatalf("Execute(%s): %v", args, err)
		}
		var result map[string]string
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		return result
	}
	stored := func(id string) *dbgen.Trip {
		t.Helper()
		got, err := tripSvc.GetByID(ctx, user.ID, uuid.MustParse(id))
		if err != nil {
			t.Fatalf("load trip: %v", err)
		}
		return got
	}

	createTool := handlers.NewCreateTripTool(tripSvc, user.ID, nil)

	dated := run(createTool, `{"title":"Lisbon in 2 Days","destination_country":"PT","start_date":"2026-12-23","end_date":"2026-12-25"}`)
	got := stored(dated["trip_id"])
	if !got.StartDate.Valid || !got.EndDate.Valid ||
		got.StartDate.Time.Format("2006-01-02") != "2026-12-23" || got.EndDate.Time.Format("2006-01-02") != "2026-12-25" {
		t.Errorf("stored dates = %v to %v, want 2026-12-23 to 2026-12-25", got.StartDate, got.EndDate)
	}
	if !strings.Contains(dated["trip_days"], "Day 2: Thu Dec 24 2026") {
		t.Errorf("create_trip result should list the trip's days: %q", dated["trip_days"])
	}

	vague := run(createTool, `{"title":"Lisbon in May"}`)
	if got := stored(vague["trip_id"]); got.StartDate.Valid || got.EndDate.Valid {
		t.Errorf("a trip created without dates stored %v to %v", got.StartDate, got.EndDate)
	}

	refused := run(createTool, `{"title":"Backwards","start_date":"2026-12-24","end_date":"2026-12-23"}`)
	if refused["error"] != "end_before_start" || refused["trip_id"] != "" {
		t.Errorf("result = %v, want an end_before_start refusal", refused)
	}
	trips, _, err := tripSvc.ListByUser(ctx, user.ID, "", 20, 0)
	if err != nil {
		t.Fatalf("list trips: %v", err)
	}
	if len(trips) != 2 {
		t.Errorf("the account has %d trips, want the two that were accepted", len(trips))
	}

	// A trip picked in selection mode is written to in the same turn, so its
	// result has to carry the days too.
	selected := run(handlers.NewSelectTripTool(tripSvc, user.ID, nil), `{"trip_id":"`+dated["trip_id"]+`"}`)
	if selected["start_date"] != "2026-12-23" || !strings.Contains(selected["trip_days"], "Day 1: Wed Dec 23 2026") {
		t.Errorf("select_trip result should carry the dates and the days: %v", selected)
	}

	// update_trip moves the dates after the prompt's day table was built.
	updateTool := handlers.NewUpdateTripTool(tripSvc, uuid.MustParse(vague["trip_id"]), user.ID, nil)
	raw, err := updateTool.Execute(ctx, json.RawMessage(`{"start_date":"2027-05-06","end_date":"2027-05-09"}`))
	if err != nil {
		t.Fatalf("update_trip: %v", err)
	}
	var updated map[string]any
	if err := json.Unmarshal(raw, &updated); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	days, _ := updated["trip_days"].(string)
	if !strings.Contains(days, "Day 1: Thu May 6 2027") || !strings.Contains(days, "Day 4: Sun May 9 2027") {
		t.Errorf("update_trip result should list the new days: %v", updated)
	}
}

// GetItinerary is one of four answers that carry a trip's days. The other
// three each load the trip themselves, so each is checked against a trip whose
// stored day date differs from the one its start date gives.
func TestEveryItineraryAnswerDatesDaysFromTheTripStart(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)

	person := func(name string) dbgen.User {
		t.Helper()
		u, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
			GoogleID: pgtype.Text{String: "day-dates-" + name, Valid: true},
			Email:    name + "-day-dates@example.com",
			Name:     pgtype.Text{String: name, Valid: true},
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return u
	}
	owner, stranger := person("owner"), person("stranger")

	start := time.Date(2027, 3, 30, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 4, 2, 0, 0, 0, 0, time.UTC)
	tr, err := tripSvc.Create(ctx, owner.ID, "Month Boundary", "", &start, &end)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	ownerCtx := auth.ContextWithUserID(ctx, owner.ID)
	want := map[int32]string{1: "2027-03-30", 3: "2027-04-01"}
	check := func(answer string, got map[int32]string) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("%s: days %v, want %v", answer, got, want)
		}
		for dayNumber, date := range want {
			if got[dayNumber] != date {
				t.Errorf("%s: day %d has date %q, want %q", answer, dayNumber, got[dayNumber], date)
			}
		}
	}
	dates := func(days []*toquiv1.ItineraryDay) map[int32]string {
		out := map[int32]string{}
		for _, d := range days {
			out[d.DayNumber] = d.Date
		}
		return out
	}

	tripHandler := handlers.NewTripHandler(tripSvc, nil, nil, queries)
	updated, err := tripHandler.UpdateItinerary(ownerCtx, connect.NewRequest(&toquiv1.UpdateItineraryRequest{
		TripId: tr.ID.String(),
		Itinerary: &toquiv1.Itinerary{Days: []*toquiv1.ItineraryDay{
			{DayNumber: 1, Date: "2019-01-01", Items: []*toquiv1.ItineraryItem{{OrderInDay: 1, Type: "activity", Title: "Arrive"}}},
			{DayNumber: 3, Items: []*toquiv1.ItineraryItem{{OrderInDay: 1, Type: "activity", Title: "Museum"}}},
		}},
	}))
	if err != nil {
		t.Fatalf("UpdateItinerary: %v", err)
	}
	check("UpdateItinerary", dates(updated.Msg.Itinerary.Days))

	chatHandler := handlers.NewChatHandler(nil, tripSvc, nil, nil, nil, env.Pool)
	streamed, err := chatHandler.ItineraryUpdate(ctx, owner.ID, tr.ID)
	if err != nil {
		t.Fatalf("ItineraryUpdate: %v", err)
	}
	check("the chat stream's itinerary update", dates(streamed.Itinerary.Days))
	if streamed.TripId != tr.ID.String() || streamed.Itinerary.TripId != tr.ID.String() {
		t.Errorf("the update names trip %q and its itinerary %q, want %s", streamed.TripId, streamed.Itinerary.TripId, tr.ID)
	}
	if _, err := chatHandler.ItineraryUpdate(ctx, stranger.ID, tr.ID); err == nil {
		t.Error("the chat stream built an itinerary update for someone who cannot open the trip")
	}

	authSvc := auth.NewService("test-client-id", "test-secret", "http://localhost/callback", "test-jwt-secret-day-dates-32-ch!!")
	token, err := authSvc.GenerateAccessToken(owner.ID)
	if err != nil {
		t.Fatalf("access token: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/trips/"+tr.ID.String()+"/bundle", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handlers.NewBundleHandler(tripSvc, booking.NewService(env.Pool, nil), authSvc, nil, nil, env.Pool, nil).HandleBundle(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bundle status = %d, body %q", rec.Code, rec.Body.String())
	}
	var bundle struct {
		Itinerary []struct {
			DayNumber int32  `json:"day_number"`
			Date      string `json:"date"`
		} `json:"itinerary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bundle); err != nil {
		t.Fatalf("decode bundle: %v", err)
	}
	bundled := map[int32]string{}
	for _, d := range bundle.Itinerary {
		bundled[d.DayNumber] = d.Date
	}
	check("the offline bundle", bundled)

	// update_trip in the same turn: the stream's next update follows the new start.
	moved := time.Date(2028, 2, 28, 0, 0, 0, 0, time.UTC)
	movedEnd := time.Date(2028, 3, 2, 0, 0, 0, 0, time.UTC)
	if _, err := tripSvc.Update(ctx, owner.ID, tr.ID, "", "", "", &moved, &movedEnd, nil, "", "", "", ""); err != nil {
		t.Fatalf("move trip: %v", err)
	}
	streamed, err = chatHandler.ItineraryUpdate(ctx, owner.ID, tr.ID)
	if err != nil {
		t.Fatalf("ItineraryUpdate after the move: %v", err)
	}
	want = map[int32]string{1: "2028-02-28", 3: "2028-03-01"}
	check("the chat stream's itinerary update after the trip moved", dates(streamed.Itinerary.Days))
}

// promptRecorder answers every turn with one line and keeps the system prompt
// it was given.
type promptRecorder struct {
	mu     sync.Mutex
	prompt string
}

func (p *promptRecorder) ChatStream(_ context.Context, req *ai.ChatRequest) (<-chan ai.Event, error) {
	p.mu.Lock()
	p.prompt = req.SystemPrompt
	p.mu.Unlock()
	ch := make(chan ai.Event, 2)
	ch <- ai.Event{Type: ai.EventTextDelta, Text: "Noted."}
	ch <- ai.Event{Type: ai.EventDone, StopReason: "end_turn"}
	close(ch)
	return ch, nil
}

func (p *promptRecorder) Name() string { return "recorder" }

// What SendMessage puts in the prompt about today and about the trip's days,
// through the handler a client reaches.
func TestSendMessage_PromptStatesTheTravelersTodayAndTheTripsDays(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "prompt-today", Valid: true},
		Email:    "prompt-today@example.com",
		Name:     pgtype.Text{String: "Traveler", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	start := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 3, 21, 0, 0, 0, 0, time.UTC)
	dated, err := tripSvc.Create(ctx, user.ID, "Mexico", "", &start, &end)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	zoned, err := tripSvc.Create(ctx, user.ID, "Kiribati", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	if _, err := tripSvc.Update(ctx, user.ID, zoned.ID, "", "", "", nil, nil, nil, "", "", "", "Pacific/Kiritimati"); err != nil {
		t.Fatalf("set trip zone: %v", err)
	}

	recorder := &promptRecorder{}
	chatSvc := chat.NewService(recorder, chatstore.New(env.Pool), tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
	chatHandler := handlers.NewChatHandler(chatSvc, tripSvc, nil, location.NewCache(time.Minute), nil, env.Pool)
	path, handler := toquiv1connect.NewChatServiceHandler(chatHandler)
	mux := http.NewServeMux()
	mux.Handle(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(auth.ContextWithUserID(r.Context(), user.ID)))
	}))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := toquiv1connect.NewChatServiceClient(srv.Client(), srv.URL)

	send := func(msg *toquiv1.SendMessageRequest) (string, error) {
		t.Helper()
		msg.Content = "hello"
		stream, err := client.SendMessage(ctx, connect.NewRequest(msg))
		if err != nil {
			return "", err
		}
		for stream.Receive() {
		}
		recorder.mu.Lock()
		defer recorder.mu.Unlock()
		return recorder.prompt, stream.Err()
	}
	// The two zones are 26 hours apart, so they never share a date and at most
	// one of them shares UTC's: a prompt that ignored the zone fails one of them.
	todayIn := func(zone string) (string, string) {
		t.Helper()
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatalf("load %s: %v", zone, err)
		}
		const layout = "Monday, January 2, 2006"
		now := time.Now().In(loc)
		return now.Format(layout), now.Add(time.Minute).Format(layout)
	}
	wantLine := func(prompt, format, zone string) {
		t.Helper()
		today, ifMidnightPassed := todayIn(zone)
		if !strings.Contains(prompt, fmt.Sprintf(format, today)) && !strings.Contains(prompt, fmt.Sprintf(format, ifMidnightPassed)) {
			t.Errorf("prompt does not say %q:\n%.300s", fmt.Sprintf(format, today), prompt)
		}
	}

	planning := toquiv1.ChatMode_CHAT_MODE_PLANNING
	for _, zone := range []string{"Pacific/Kiritimati", "Etc/GMT+12"} {
		prompt, err := send(&toquiv1.SendMessageRequest{TripId: dated.ID.String(), Mode: planning, TimeZone: zone})
		if err != nil {
			t.Fatalf("send in %s: %v", zone, err)
		}
		wantLine(prompt, "Today's date is %s.\n", zone)
		for _, want := range []string{"- Travel dates: March 13, 2027 to March 21, 2027\n", "  Day 4: Tue Mar 16 2027\n", "  Day 9: Sun Mar 21 2027\n"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("planning prompt is missing %q", want)
			}
		}

		prompt, err = send(&toquiv1.SendMessageRequest{Mode: toquiv1.ChatMode_CHAT_MODE_SELECTION, TimeZone: zone})
		if err != nil {
			t.Fatalf("send selection in %s: %v", zone, err)
		}
		wantLine(prompt, "Today's date is %s.\n", zone)
		if !strings.Contains(prompt, "dates: Sat Mar 13 2027 to Sun Mar 21 2027") {
			t.Errorf("selection prompt does not list the dated trip with its dates:\n%.600s", prompt)
		}
	}

	prompt, err := send(&toquiv1.SendMessageRequest{TripId: zoned.ID.String(), Mode: planning})
	if err != nil {
		t.Fatalf("send without a zone: %v", err)
	}
	wantLine(prompt, "Today's date in the trip's time zone (Pacific/Kiritimati) is %s; the traveler's local date may differ by a day.\n", "Pacific/Kiritimati")

	for _, msg := range []*toquiv1.SendMessageRequest{
		{TripId: dated.ID.String(), Mode: planning},
		{TripId: dated.ID.String(), Mode: planning, TimeZone: "Mars/Olympus"},
		{Mode: toquiv1.ChatMode_CHAT_MODE_SELECTION, TimeZone: "Mars/Olympus"},
		// Selection has no trip to borrow a zone from, whichever trips exist.
		{Mode: toquiv1.ChatMode_CHAT_MODE_SELECTION},
	} {
		prompt, err := send(msg)
		if err != nil {
			t.Fatalf("send %v: %v", msg, err)
		}
		wantLine(prompt, "Today's date in UTC is %s; the traveler's local date may differ by a day.\n", "UTC")
		if strings.Contains(prompt, "Mars") {
			t.Errorf("a zone that does not load was written into the prompt:\n%.300s", prompt)
		}
	}

	_, err = send(&toquiv1.SendMessageRequest{Mode: toquiv1.ChatMode_CHAT_MODE_SELECTION, TimeZone: strings.Repeat("A", 65)})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a 65-character zone: err = %v, want invalid argument", err)
	}
}
