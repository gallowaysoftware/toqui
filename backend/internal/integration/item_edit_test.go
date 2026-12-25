//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/clock"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// timesOn lists a trip's items that have a planned time, as "Tea 3 15:00-16:30".
func (e *planEnv) timesOn(tripID uuid.UUID) string {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(),
		`SELECT title, day_number, to_char(local_start_time, 'HH24:MI'), COALESCE(to_char(local_end_time, 'HH24:MI'), '')
		 FROM itinerary_items WHERE trip_id = $1 AND (local_start_time IS NOT NULL OR local_end_time IS NOT NULL)
		 ORDER BY day_number, order_in_day, title`, tripID)
	if err != nil {
		e.t.Fatalf("read the times: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var title, start, end string
		var day int
		if err := rows.Scan(&title, &day, &start, &end); err != nil {
			e.t.Fatalf("scan: %v", err)
		}
		out = append(out, fmt.Sprintf("%s %d %s-%s", title, day, start, end))
	}
	if err := rows.Err(); err != nil {
		e.t.Fatalf("read the times: %v", err)
	}
	return strings.Join(out, ", ")
}

func (e *planEnv) wantTimes(what, want string) {
	e.t.Helper()
	if got := e.timesOn(e.trip.ID); got != want {
		e.t.Errorf("%s: the stored times are %q, want %q", what, got, want)
	}
}

func (e *planEnv) call(name, args string) storedPlanResult {
	e.t.Helper()
	id := "call_" + uuid.NewString()[:8]
	e.say(&recordingAIProvider{turns: [][]ai.Event{planToolTurn(id, name, args), textTurn("That is done.")}}, e.owner.ID, planning, "Change the plan.")
	return e.planResult(id)
}

func (e *planEnv) getItinerary() *toquiv1.Itinerary {
	e.t.Helper()
	h := handlers.NewTripHandler(e.tripSvc, nil, nil, e.queries)
	resp, err := h.GetItinerary(auth.ContextWithUserID(context.Background(), e.owner.ID),
		connect.NewRequest(&toquiv1.GetItineraryRequest{TripId: e.trip.ID.String()}))
	if err != nil {
		e.t.Fatalf("GetItinerary: %v", err)
	}
	return resp.Msg.Itinerary
}

func itemNamed(t *testing.T, plan *toquiv1.Itinerary, title string) *toquiv1.ItineraryItem {
	t.Helper()
	for _, day := range plan.Days {
		for _, item := range day.Items {
			if item.Title == title {
				return item
			}
		}
	}
	t.Fatalf("no item %q in the plan", title)
	return nil
}

func TestChat_CreatedItemsKeepTheTimeAndLandByIt(t *testing.T) {
	for name, days := range map[string]int{"a dated trip": 8, "a trip with no dates": 0} {
		t.Run(name, func(t *testing.T) {
			e := newPlanEnv(t, days, "3: Walk Shop")
			got := e.call("create_itinerary_items", `{"items":[
				{"day_number":3,"title":"Kabuki","start_time":"22:00","end_time":"00:30"},
				{"day_number":3,"title":"Tea","start_time":"3pm"},
				{"day_number":3,"title":"Stroll"}]}`)
			if got.Error != "" || got.Created != 3 {
				t.Fatalf("result = %s", got.raw)
			}
			e.wantStored("after the create", "3: Walk Shop Tea Kabuki Stroll")
			e.wantTimes("after the create", "Tea 3 15:00-, Kabuki 3 22:00-00:30")
			listed := strings.Join(got.PlanNow[0].Items, "; ")
			if !strings.Contains(listed, "Kabuki (22:00 to 00:30 the next day)") || !strings.Contains(listed, "Tea (15:00)") {
				t.Errorf("plan_now lists %s, want the times", listed)
			}
		})
	}
}

func TestChat_ATimeThatCannotBeReadRefusesTheWholeCreate(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Walk")
	got := e.call("create_itinerary_items", `{"items":[{"day_number":1,"title":"Onsen"},{"day_number":1,"title":"Tea","start_time":"mid-afternoon"}]}`)
	if got.Error != "invalid_arguments" || !strings.Contains(got.Message, `start_time of "Tea"`) {
		t.Errorf("result = %s", got.raw)
	}
	e.wantStored("after the refusal", "1: Walk")
}

func TestChat_ATimeSentForAnItemAlreadyThereIsNotLostInSilence(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Kinkakuji")
	got := e.call("create_itinerary_items", `{"items":[{"day_number":1,"title":"Kinkakuji","start_time":"15:00"}]}`)
	if got.Created != 0 || !strings.Contains(got.Message, "15:00 for ["+e.ref("Kinkakuji")+"] Kinkakuji") || !strings.Contains(got.Message, "edit_itinerary_items") {
		t.Errorf("result = %s, want it to say the time was not saved and how to", got.raw)
	}
	e.wantTimes("after the duplicate", "")
}

func TestChat_SetsChangesAndClearsATime(t *testing.T) {
	e := newPlanEnv(t, 0, "2: Tea Lunch Walk Dinner")
	set := func(args string) storedPlanResult {
		t.Helper()
		return e.call("edit_itinerary_items", strings.NewReplacer("TEA", e.ref("Tea"), "LUNCH", e.ref("Lunch"), "DINNER", e.ref("Dinner")).Replace(args))
	}

	set(`{"items":[{"ref":"LUNCH","start_time":"12:00"},{"ref":"DINNER","start_time":"19:00"}]}`)
	got := set(`{"items":[{"ref":"TEA","start_time":"15:00","end_time":"16:30"}]}`)
	if got.Error != "" || !strings.Contains(got.raw, `"changed_count":1`) {
		t.Fatalf("result = %s", got.raw)
	}
	e.wantStored("the tea goes between lunch and dinner", "2: Lunch Tea Walk Dinner")
	e.wantTimes("set", "Lunch 2 12:00-, Tea 2 15:00-16:30, Dinner 2 19:00-")

	set(`{"items":[{"ref":"TEA","start_time":"20:00"}]}`)
	e.wantStored("changed to after dinner", "2: Lunch Walk Dinner Tea")
	e.wantTimes("changed", "Lunch 2 12:00-, Dinner 2 19:00-, Tea 2 20:00-21:30")

	if got := set(`{"items":[{"ref":"TEA","start_time":"20:00"}]}`); !strings.Contains(got.raw, `"changed_count":0`) || !strings.Contains(got.raw, `"unchanged"`) {
		t.Errorf("the same time again: %s, want it unchanged", got.raw)
	}

	set(`{"items":[{"ref":"TEA","start_time":"none"}]}`)
	e.wantTimes("cleared", "Lunch 2 12:00-, Dinner 2 19:00-")
	e.wantStored("a cleared item stays put", "2: Lunch Walk Dinner Tea")

	if got := set(`{"items":[{"ref":"TEA","end_time":"17:00"}]}`); got.Error != "invalid_edit" {
		t.Errorf("an end with no start: %s", got.raw)
	}
}

// The traveler's "make the tea ceremony 4pm" on an item that says 3pm in its
// title: it stays the same item, on its day, with everything not named.
func TestChat_EditsAnItemInPlace(t *testing.T) {
	e := newPlanEnv(t, 8, "4: Garden Tea Dinner")
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE itinerary_items SET title = 'Tea ceremony at 3pm', description = 'Bring socks', type = 'activity', location_name = 'Kyoto', estimated_cost_cents = 500000, cost_currency = 'JPY' WHERE id = $1`, e.id("Tea")); err != nil {
		t.Fatalf("fill the item in: %v", err)
	}
	row := func() string {
		t.Helper()
		var got string
		if err := e.pool.QueryRow(ctx, `SELECT concat_ws('|', day_number, order_in_day, title, description, type, location_name, estimated_cost_cents, cost_currency, to_char(local_start_time, 'HH24:MI')) FROM itinerary_items WHERE id = $1`, e.id("Tea")).Scan(&got); err != nil {
			t.Fatalf("the item is gone: %v", err)
		}
		return got
	}

	got := e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"start_time":"16:00","title":"Tea ceremony"}]}`, e.ref("Tea")))
	if got.Error != "" || !strings.Contains(got.raw, `"title":{"from":"Tea ceremony at 3pm","to":"Tea ceremony"}`) {
		t.Fatalf("result = %s", got.raw)
	}
	if want := "4|2|Tea ceremony|Bring socks|activity|Kyoto|500000|JPY|16:00"; row() != want {
		t.Errorf("stored %q, want %q", row(), want)
	}

	e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"add_to_description":"At Camellia Flower","location_name":"Camellia Flower, Kyoto","type":"meal","estimated_cost_cents":300000}]}`, e.ref("Tea")))
	if want := "4|2|Tea ceremony|Bring socks\nAt Camellia Flower|meal|Camellia Flower, Kyoto|300000|JPY|16:00"; row() != want {
		t.Errorf("stored %q, want %q", row(), want)
	}
	e.wantStored("the day", "4: Garden Tea ceremony Dinner")

	provider := &recordingAIProvider{turns: [][]ai.Event{textTurn("Tea is at four.")}}
	e.say(provider, e.owner.ID, planning, "When is tea?")
	for _, want := range []string{"NEVER delete and re-create an item to move or change it", "call edit_itinerary_items with its ref"} {
		if !strings.Contains(provider.prompts[0], want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
}

func TestChat_ABookedItemKeepsWhatItsBookingSays(t *testing.T) {
	e := newPlanEnv(t, 8, "3: Kaiseki")
	e.bookItem("Kaiseki")
	got := e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"title":"Dinner","estimated_cost_cents":900}]}`, e.ref("Kaiseki")))
	if got.Error != "booked_items" || !strings.Contains(got.Message, "come from its booking") {
		t.Errorf("result = %s, want it refused with the reason", got.raw)
	}
	e.wantStored("after the refusal", "3: Kaiseki")
	got = e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"estimated_cost_cents":900,"cost_currency":"JPY"}]}`, e.ref("Kaiseki")))
	if got.Error != "" || e.count(`SELECT count(*) FROM itinerary_items WHERE id = $1 AND estimated_cost_cents = 900 AND booking_id IS NOT NULL`, e.id("Kaiseki")) != 1 {
		t.Errorf("a booked item's cost: %s, want it saved", got.raw)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE itinerary_items SET description = 'Booking: Inn (confirmation: QX7PLM)' WHERE id = $1`, e.id("Kaiseki")); err != nil {
		t.Fatalf("describe the item: %v", err)
	}
	for range 2 {
		got = e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"add_to_description":"Ask for the garden"}]}`, e.ref("Kaiseki")))
		if got.Error != "" || strings.Contains(got.raw, "QX7PLM") {
			t.Errorf("a note on a booked item: %s, want it saved and no confirmation code", got.raw)
		}
	}
	if e.count(`SELECT count(*) FROM itinerary_items WHERE id = $1 AND description = E'Booking: Inn (confirmation: QX7PLM)\nAsk for the garden'`, e.id("Kaiseki")) != 1 {
		t.Error("the note is not after what the booking says, once")
	}

	// As for an item that was a planned one when it was read.
	n, err := dbgen.New(e.pool).EditItineraryItem(context.Background(), dbgen.EditItineraryItemParams{ID: e.id("Kaiseki"), TripID: e.trip.ID, Title: pgtype.Text{String: "Dinner", Valid: true}})
	if err != nil || n != 0 {
		t.Errorf("an item booked since it was read: %d rows written, err %v, want none", n, err)
	}
}

func TestChat_ABookedItemsTimesAreItsBookings(t *testing.T) {
	e := newPlanEnv(t, 8, "3: Tea Kaiseki")
	e.bookItem("Kaiseki")
	if _, err := e.pool.Exec(context.Background(), `UPDATE itinerary_items SET start_time = '2027-10-18T10:00:00Z', timezone = 'Asia/Tokyo' WHERE id = $1`, e.id("Kaiseki")); err != nil {
		t.Fatalf("time the booking: %v", err)
	}

	got := e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"start_time":"20:00"}]}`, e.ref("Kaiseki")))
	if got.Error != "booked_items" || !strings.Contains(got.Message, "come from its booking") {
		t.Errorf("a booked item alone: %s, want it refused with the reason", got.raw)
	}
	got = e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"start_time":"20:00"},{"ref":%q,"start_time":"21:00"}]}`, e.ref("Kaiseki"), e.ref("Tea")))
	if got.Error != "" || len(got.LeftInPlace) != 1 {
		t.Errorf("a booked item and a planned one: %s, want one left", got.raw)
	}
	e.wantTimes("only the planned item is timed", "Tea 3 21:00-")
	// 10:00 UTC is 19:00 in Tokyo, before the 21:00 tea.
	e.wantStored("ordered against the booking on the clock there", "3: Kaiseki Tea")
	if n := e.count(`SELECT count(*) FROM itinerary_items WHERE id = $1 AND start_time = '2027-10-18T10:00:00Z' AND timezone = 'Asia/Tokyo'`, e.id("Kaiseki")); n != 1 {
		t.Error("the booking's own time was changed")
	}
}

func TestEditItineraryItems_AWriteThatMissesARowUndoesTheWholeChange(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Tea Lunch")
	e.onWrite("UPDATE", e.id("Lunch"), `RETURN NULL;`)
	got := e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"start_time":"15:00"},{"ref":%q,"start_time":"16:00"}]}`, e.ref("Tea"), e.ref("Lunch")))
	if got.Error == "" || !strings.Contains(got.Message, "NOTHING WAS CHANGED") {
		t.Errorf("result = %s, want the change refused", got.raw)
	}
	e.wantTimes("after the lost write", "")
}

func TestItemTimes_StayTheSameClockTimeWhenTheDayOrTheTripMoves(t *testing.T) {
	e := newPlanEnv(t, 8, "2: Breakfast Lunch | 3: Tea")
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE trips SET timezone = 'America/St_Johns' WHERE id = $1`, e.trip.ID); err != nil {
		t.Fatalf("zone: %v", err)
	}
	e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"start_time":"08:00"},{"ref":%q,"start_time":"13:00"},{"ref":%q,"start_time":"11:15","end_time":"12:00"}]}`,
		e.ref("Breakfast"), e.ref("Lunch"), e.ref("Tea")))

	got := e.call("move_itinerary_items", fmt.Sprintf(`{"items":[%q],"to_day":2}`, e.ref("Tea")))
	if got.Error != "" {
		t.Fatalf("move: %s", got.raw)
	}
	e.wantStored("moved with no position", "2: Breakfast Tea Lunch")
	const want = "Breakfast 2 08:00-, Tea 2 11:15-12:00, Lunch 2 13:00-"
	e.wantTimes("moved", want)

	start, end := time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2028, 3, 8, 0, 0, 0, 0, time.UTC)
	if _, err := e.tripSvc.Update(ctx, e.owner.ID, e.trip.ID, "", "", "", &start, &end, nil, "", "", "", ""); err != nil {
		t.Fatalf("move the trip: %v", err)
	}
	e.wantTimes("the trip's start changed", want)
	if item := itemNamed(t, e.getItinerary(), "Tea"); item.GetLocalStartTime() != "11:15" || item.GetLocalEndTime() != "12:00" || item.StartTime != nil {
		t.Errorf("GetItinerary has %v, want the clock times and no instant", item)
	}
}

func TestItemTimes_EveryReaderShowsThem(t *testing.T) {
	e := newPlanEnv(t, 8, "3: Tea Kaiseki Walk")
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE trips SET timezone = 'Asia/Tokyo', share_token = 'times-share-token' WHERE id = $1`, e.trip.ID); err != nil {
		t.Fatalf("zone: %v", err)
	}
	e.bookItem("Kaiseki")
	e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"start_time":"15:00","end_time":"16:30"}]}`, e.ref("Tea")))

	base := "/api/trips/" + e.trip.ID.String()
	answers := map[string]string{
		"calendar": e.rest(handlers.NewICalExportHandler(e.tripSvc, e.authSvc, e.pool).HandleExportICal, e.owner.ID, http.MethodGet, base+"/export/ical", "").Body.String(),
		"bundle":   e.rest(handlers.NewBundleHandler(e.tripSvc, nil, e.authSvc, nil, nil, e.pool, nil).HandleBundle, e.owner.ID, http.MethodGet, base+"/bundle", "").Body.String(),
		"shared":   e.rest(handlers.NewSharedHandler(e.tripSvc, e.authSvc, "https://example.com").HandlePublicView, e.owner.ID, http.MethodGet, "/shared/times-share-token", "").Body.String(),
		"search":   e.rest(handlers.NewSearchHandler(e.authSvc, e.pool).HandleSearchItinerary, e.owner.ID, http.MethodGet, "/api/search/itinerary?q=Tea", "").Body.String(),
		"pdf":      pdfText(t, e.rest(handlers.NewPDFExportHandler(e.tripSvc, e.authSvc, e.pool).HandleExportPDF, e.owner.ID, http.MethodGet, base+"/export/pdf", "").Body.Bytes()),
	}
	for reader, wants := range map[string][]string{
		"calendar": {"DTSTART:20271018T060000Z", "DTEND:20271018T073000Z"},
		"bundle":   {`"local_start_time":"15:00"`, `"local_end_time":"16:30"`},
		"shared":   {`"local_start_time":"15:00"`, `"local_end_time":"16:30"`},
		"search":   {`"local_start_time":"15:00"`, `"local_end_time":"16:30"`},
		"pdf":      {"3:00 PM - 4:30 PM"},
	} {
		for _, want := range wants {
			if !strings.Contains(answers[reader], want) {
				t.Errorf("%s lacks %s:\n%s", reader, want, answers[reader])
			}
		}
	}

	provider := &recordingAIProvider{turns: [][]ai.Event{textTurn("Tea is at three.")}}
	e.say(provider, e.owner.ID, planning, "When is tea?")
	if want := "[" + e.ref("Tea") + "] Tea (15:00 to 16:30)"; !strings.Contains(provider.prompts[0], want) {
		t.Errorf("the chat's listing lacks %q", want)
	}
}

func TestCloneTrip_KeepsTheTimes(t *testing.T) {
	e := newPlanEnv(t, 0, "2: Tea Walk")
	e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"start_time":"22:00","end_time":"01:00"}]}`, e.ref("Tea")))
	copied, err := e.tripSvc.CloneTrip(context.Background(), e.owner.ID, e.trip.ID, "")
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	if got := e.timesOn(copied.ID); got != "Tea 2 22:00-01:00" {
		t.Errorf("the copy has %q", got)
	}
}

func TestUpdateItinerary_KeepsTimesThroughNewAndOldClients(t *testing.T) {
	e := newPlanEnv(t, 0, "2: Tea Walk")
	h := handlers.NewTripHandler(e.tripSvc, nil, nil, e.queries)
	ctx := auth.ContextWithUserID(context.Background(), e.owner.ID)
	put := func(plan *toquiv1.Itinerary) error {
		_, err := h.UpdateItinerary(ctx, connect.NewRequest(&toquiv1.UpdateItineraryRequest{TripId: e.trip.ID.String(), Itinerary: plan}))
		return err
	}
	e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"start_time":"15:00","end_time":"16:30"}]}`, e.ref("Tea")))
	const want = "Tea 2 15:00-16:30"

	if err := put(e.getItinerary()); err != nil {
		t.Fatalf("a client that sends what it got: %v", err)
	}
	e.wantTimes("a client that knows the times", want)

	old := e.getItinerary()
	for _, day := range old.Days {
		for _, item := range day.Items {
			item.LocalStartTime, item.LocalEndTime = nil, nil
		}
	}
	if err := put(old); err != nil {
		t.Fatalf("an old client: %v", err)
	}
	e.wantTimes("a client that does not know the times", want)

	odd, empty := "3pm", ""
	plan := e.getItinerary()
	itemNamed(t, plan, "Tea").LocalStartTime = &odd
	if err := put(plan); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a time that is not HH:MM: %v, want invalid_argument", err)
	}
	e.wantTimes("after the refusal", want)

	plan = e.getItinerary()
	itemNamed(t, plan, "Tea").LocalStartTime, itemNamed(t, plan, "Tea").LocalEndTime = &empty, nil
	if err := put(plan); err != nil {
		t.Fatalf("clearing: %v", err)
	}
	e.wantTimes("cleared", "")
}

func TestReorderItineraryItem_AnswersWithTheTimes(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Tea | 2: Walk")
	e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"start_time":"15:00"}]}`, e.ref("Tea")))
	item, err := e.reorderRPC(e.owner.ID, e.trip.ID, e.id("Tea"), 2, 1)
	if err != nil {
		t.Fatalf("reorder: %v", err)
	}
	if item.GetLocalStartTime() != "15:00" || item.LocalEndTime != nil {
		t.Errorf("the answer has %v", item)
	}
}

// The start of an arriving booking is compared with planned times on the
// clock of the place, not in UTC.
func TestIngestBooking_LandsAmongPlannedTimes(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	e := &planEnv{accessEnv: newAccessEnv(t)}
	start, end := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC), time.Date(2027, 3, 21, 0, 0, 0, 0, time.UTC)
	tr, err := e.tripSvc.Create(ctx, e.owner.ID, "March break", "", &start, &end)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	for i, item := range []struct {
		title string
		start string
	}{{"Beach", "10:00"}, {"Nightcap", "23:00"}} {
		if _, err := e.tripSvc.CreateItineraryItemForOwnerOrEditor(ctx, e.owner.ID, tr.ID, 3, i+1, "activity", item.title, "", nil, "", trip.Times{Start: mustClock(t, item.start)}); err != nil {
			t.Fatalf("create %s: %v", item.title, err)
		}
	}
	pasteBooking(t, env, e.owner.ID, tr.ID, eveningCruise)
	if got := e.storedOn(tr.ID); got != "3: Beach Dinner cruise Nightcap" {
		t.Errorf("the plan is %q, want the cruise between the two", got)
	}
}

func TestAccountExport_WritesTimesAsClockTimes(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Tea")
	e.call("edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"start_time":"15:00"}]}`, e.ref("Tea")))
	items, err := e.tripSvc.GetItinerary(context.Background(), e.trip.ID)
	if err != nil {
		t.Fatalf("GetItinerary: %v", err)
	}
	if raw, _ := json.Marshal(items); !strings.Contains(string(raw), `"local_start_time":"15:00","local_end_time":null`) {
		t.Errorf("the row is exported as %s", raw)
	}
}

func TestMigration_LocalTimes_DownDropsWhatUpAdds(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Tea")
	columns := func() int {
		return e.count(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'itinerary_items' AND column_name LIKE 'local\_%\_time'`)
	}
	down, up := migratorTo(t, 20261225000001)
	down()
	if n := columns(); n != 0 {
		t.Errorf("the down migration left %d columns", n)
	}
	up()
	if n := columns(); n != 2 {
		t.Errorf("the up migration added %d columns, want 2", n)
	}
	e.wantStored("the plan across both", "1: Tea")
}

func mustClock(t *testing.T, text string) clock.Time {
	t.Helper()
	at, ok := clock.Parse(text)
	if !ok {
		t.Fatalf("bad time %q", text)
	}
	return at
}
