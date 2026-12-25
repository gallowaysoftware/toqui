//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/ledongthuc/pdf"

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
	"github.com/gallowaysoftware/toqui/backend/internal/persona"
	"github.com/gallowaysoftware/toqui/backend/internal/theme"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
	"github.com/gallowaysoftware/toqui/backend/internal/validate"
)

// accessEnv is one trip with its owner, an editor, a viewer, someone invited
// who has not accepted, and a stranger.
type accessEnv struct {
	t       *testing.T
	pool    *pgxpool.Pool
	queries *dbgen.Queries
	tripSvc *trip.Service
	authSvc *auth.Service

	owner, editor, viewer, invited, stranger dbgen.User
	trip                                     *dbgen.Trip
	colosseum                                dbgen.ItineraryItem

	// Set by aFoodTripToItaly, with which chat resolves an expert persona.
	themes *theme.Service
}

func newAccessEnv(t *testing.T) *accessEnv {
	t.Helper()
	env := NewTestEnv(t)
	env.CleanDB(t)
	e := &accessEnv{
		t:       t,
		pool:    env.Pool,
		queries: dbgen.New(env.Pool),
		tripSvc: trip.NewService(env.Pool),
		authSvc: auth.NewService("test-client-id", "test-secret", "http://localhost/callback", "test-jwt-secret-access-32-chars!!"),
	}
	e.owner, e.editor, e.viewer = e.person("owner"), e.person("editor"), e.person("viewer")
	e.invited, e.stranger = e.person("invited"), e.person("stranger")

	tr, err := e.tripSvc.Create(context.Background(), e.owner.ID, "Rome", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	e.trip = tr
	e.colosseum, err = e.tripSvc.CreateItineraryItem(context.Background(), tr.ID, 1, 1, "sightseeing", "Colosseum", "Timed entry")
	if err != nil {
		t.Fatalf("create item: %v", err)
	}
	e.invite(e.editor, "editor", true)
	e.invite(e.viewer, "viewer", true)
	e.invite(e.invited, "editor", false)
	return e
}

func (e *accessEnv) aFoodTripToItaly() {
	e.t.Helper()
	ctx := context.Background()
	if err := e.tripSvc.SetDestination(ctx, e.owner.ID, e.trip.ID, "IT"); err != nil {
		e.t.Fatalf("set destination: %v", err)
	}
	for _, slug := range []string{"food", "history"} {
		if err := e.queries.SetTripTheme(ctx, dbgen.SetTripThemeParams{
			TripID: e.trip.ID, ThemeSlug: slug, Confidence: 0.9, Source: "ai",
		}); err != nil {
			e.t.Fatalf("tag trip %s: %v", slug, err)
		}
	}
	e.themes = theme.NewService(e.pool, nil)
}

func (e *accessEnv) person(name string) dbgen.User {
	e.t.Helper()
	u, err := e.queries.UpsertUserByGoogleID(context.Background(), dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "access-" + name, Valid: true},
		Email:    name + "@example.com",
		Name:     pgtype.Text{String: name, Valid: true},
	})
	if err != nil {
		e.t.Fatalf("create %s: %v", name, err)
	}
	return u
}

func (e *accessEnv) invite(u dbgen.User, role string, accept bool) {
	e.t.Helper()
	ctx := context.Background()
	token := pgtype.Text{String: "access-token-" + u.Email, Valid: true}
	if _, err := e.queries.AddCollaborator(ctx, dbgen.AddCollaboratorParams{
		TripID: e.trip.ID, Email: u.Email, Role: role, InviteToken: token, InvitedBy: e.owner.ID,
	}); err != nil {
		e.t.Fatalf("invite %s: %v", u.Email, err)
	}
	if !accept {
		return
	}
	if _, err := e.queries.AcceptInvite(ctx, dbgen.AcceptInviteParams{
		InviteToken: token, UserID: pgtype.UUID{Bytes: u.ID, Valid: true},
	}); err != nil {
		e.t.Fatalf("accept as %s: %v", u.Email, err)
	}
}

func (e *accessEnv) token(userID uuid.UUID) string {
	e.t.Helper()
	token, err := e.authSvc.GenerateAccessToken(userID)
	if err != nil {
		e.t.Fatalf("access token: %v", err)
	}
	return token
}

func (e *accessEnv) rest(h http.HandlerFunc, as uuid.UUID, method, target, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+e.token(as))
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

// remove takes the person off the trip the way the owner's removal does.
func (e *accessEnv) remove(u dbgen.User) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(),
		`DELETE FROM trip_collaborators WHERE trip_id = $1 AND user_id = $2`, e.trip.ID, u.ID); err != nil {
		e.t.Fatalf("remove %s: %v", u.Email, err)
	}
}

func (e *accessEnv) canOpen(userID uuid.UUID) bool {
	e.t.Helper()
	_, err := e.tripSvc.GetByIDOrCollaborator(context.Background(), userID, e.trip.ID)
	return err == nil
}

func (e *accessEnv) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		e.t.Fatalf("count: %v", err)
	}
	return n
}

func (e *accessEnv) collaboratorsPath(suffix string) string {
	return "/api/trips/" + e.trip.ID.String() + "/collaborators" + suffix
}

// wantDenied checks a refusal's code and that it carries nothing from the
// database, and returns its message.
func wantDenied(t *testing.T, what string, err error, want connect.Code) string {
	t.Helper()
	if err == nil {
		t.Errorf("%s: allowed, want %v", what, want)
		return ""
	}
	if got := connect.CodeOf(err); got != want {
		t.Errorf("%s: code = %v (%v), want %v", what, got, err, want)
	}
	var ce *connect.Error
	if !errors.As(err, &ce) {
		t.Errorf("%s: %v is not a connect error", what, err)
		return ""
	}
	if msg := ce.Message(); strings.Contains(msg, "no rows") || strings.Contains(msg, "result set") {
		t.Errorf("%s: message carries database text: %q", what, msg)
	}
	return ce.Message()
}

func TestRemoveCollaborator_MatchesTheEmailInAnyCase(t *testing.T) {
	e := newAccessEnv(t)
	h := handlers.NewCollaborateHandler(e.authSvc, e.pool, nil, "https://app.example.test")

	rec := e.rest(h.HandleRemoveCollaborator, e.owner.ID, http.MethodDelete, e.collaboratorsPath("/Editor@Example.COM"), "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body %q, want 204", rec.Code, rec.Body.String())
	}
	if e.canOpen(e.editor.ID) {
		t.Error("the removed editor can still open the trip")
	}
	if !e.canOpen(e.viewer.ID) {
		t.Error("removing the editor took the viewer's access too")
	}
}

// The invite folds the address to lower case before storing it; removal has
// to fold the same way, beyond ASCII too.
func TestRemoveCollaborator_FoldsCaseTheWayTheInviteDid(t *testing.T) {
	e := newAccessEnv(t)
	h := handlers.NewCollaborateHandler(e.authSvc, e.pool, nil, "https://app.example.test")

	invited := e.rest(h.HandleInvite, e.owner.ID, http.MethodPost, "/api/trips/"+e.trip.ID.String()+"/invite",
		`{"email":"ÉLODIE@Example.com","role":"viewer"}`)
	if invited.Code != http.StatusCreated {
		t.Fatalf("invite: status %d %q", invited.Code, invited.Body.String())
	}
	if n := e.count(`SELECT count(*) FROM trip_collaborators WHERE trip_id = $1 AND email = 'élodie@example.com'`, e.trip.ID); n != 1 {
		t.Fatalf("the invite is not stored in lower case (%d rows)", n)
	}

	removed := e.rest(h.HandleRemoveCollaborator, e.owner.ID, http.MethodDelete,
		e.collaboratorsPath("/"+url.PathEscape("Élodie@EXAMPLE.COM")), "")
	if removed.Code != http.StatusNoContent {
		t.Errorf("remove: status %d %q, want 204", removed.Code, removed.Body.String())
	}
	if n := e.count(`SELECT count(*) FROM trip_collaborators WHERE trip_id = $1 AND email = 'élodie@example.com'`, e.trip.ID); n != 0 {
		t.Error("the invite is still there")
	}
}

func TestRemoveCollaborator_NoMatchIsNotFoundAndRemovesNobody(t *testing.T) {
	e := newAccessEnv(t)
	h := handlers.NewCollaborateHandler(e.authSvc, e.pool, nil, "https://app.example.test")

	var rowID uuid.UUID
	if err := e.pool.QueryRow(context.Background(),
		`SELECT id FROM trip_collaborators WHERE trip_id = $1 AND user_id = $2`, e.trip.ID, e.editor.ID).Scan(&rowID); err != nil {
		t.Fatalf("load collaborator row: %v", err)
	}

	for what, segment := range map[string]string{
		"an address nobody was invited with": "nobody@example.com",
		"the collaborator's user id":         e.editor.ID.String(),
		"the collaborator row's id":          rowID.String(),
	} {
		rec := e.rest(h.HandleRemoveCollaborator, e.owner.ID, http.MethodDelete, e.collaboratorsPath("/"+segment), "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, body %q, want 404", what, rec.Code, rec.Body.String())
		}
	}
	if !e.canOpen(e.editor.ID) || !e.canOpen(e.viewer.ID) {
		t.Error("a removal that matched nobody took someone's access")
	}
	if n := e.count(`SELECT count(*) FROM trip_collaborators WHERE trip_id = $1`, e.trip.ID); n != 3 {
		t.Errorf("%d collaborator rows left, want all 3", n)
	}
}

// A stranger gets one answer for a trip that exists and for an id that was
// never issued; someone on the trip without the right gets 403.
func TestCollaboratorRoutes_RefuseByWhatTheCallerCanSee(t *testing.T) {
	e := newAccessEnv(t)
	h := handlers.NewCollaborateHandler(e.authSvc, e.pool, nil, "https://app.example.test")
	const inviteBody = `{"email":"guest@example.com","role":"viewer"}`

	routes := []struct {
		name           string
		handler        http.HandlerFunc
		method, suffix string
		body           string
	}{
		{"invite", h.HandleInvite, http.MethodPost, "/invite", inviteBody},
		{"remove", h.HandleRemoveCollaborator, http.MethodDelete, "/collaborators/editor@example.com", ""},
		{"list", h.HandleListCollaborators, http.MethodGet, "/collaborators", ""},
	}
	for _, rt := range routes {
		real := e.rest(rt.handler, e.stranger.ID, rt.method, "/api/trips/"+e.trip.ID.String()+rt.suffix, rt.body)
		unknown := e.rest(rt.handler, e.stranger.ID, rt.method, "/api/trips/"+uuid.NewString()+rt.suffix, rt.body)
		if real.Code != http.StatusNotFound || unknown.Code != http.StatusNotFound || real.Body.String() != unknown.Body.String() {
			t.Errorf("%s by a stranger: real trip %d %q, unknown id %d %q; want the same 404",
				rt.name, real.Code, real.Body.String(), unknown.Code, unknown.Body.String())
		}
		pending := e.rest(rt.handler, e.invited.ID, rt.method, "/api/trips/"+e.trip.ID.String()+rt.suffix, rt.body)
		if pending.Code != http.StatusNotFound {
			t.Errorf("%s by someone who has not accepted: status %d, want 404", rt.name, pending.Code)
		}
		viewer := e.rest(rt.handler, e.viewer.ID, rt.method, "/api/trips/"+e.trip.ID.String()+rt.suffix, rt.body)
		if viewer.Code != http.StatusForbidden {
			t.Errorf("%s by a viewer: status %d %q, want 403", rt.name, viewer.Code, viewer.Body.String())
		}
	}

	for _, rt := range routes[:2] {
		editor := e.rest(rt.handler, e.editor.ID, rt.method, "/api/trips/"+e.trip.ID.String()+rt.suffix, rt.body)
		if editor.Code != http.StatusForbidden {
			t.Errorf("%s by an editor: status %d %q, want 403", rt.name, editor.Code, editor.Body.String())
		}
	}
	if list := e.rest(h.HandleListCollaborators, e.editor.ID, http.MethodGet, e.collaboratorsPath(""), ""); list.Code != http.StatusOK {
		t.Errorf("list by an editor: status %d, want 200", list.Code)
	}
	if n := e.count(`SELECT count(*) FROM trip_collaborators WHERE trip_id = $1`, e.trip.ID); n != 3 {
		t.Errorf("%d collaborator rows after the refused calls, want the 3 there were", n)
	}
}

// recordingAIProvider plays one canned turn per call, repeating the last, and
// keeps what each call was sent.
type recordingAIProvider struct {
	mu      sync.Mutex
	turns   [][]ai.Event
	prompts []string
	// said is the last message of each request.
	said    []string
	offered [][]string
}

func (p *recordingAIProvider) ChatStream(_ context.Context, req *ai.ChatRequest) (<-chan ai.Event, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	names := make([]string, len(req.Tools))
	for i, def := range req.Tools {
		names[i] = def.Name
	}
	turn := p.turns[min(len(p.prompts), len(p.turns)-1)]
	p.prompts = append(p.prompts, req.SystemPrompt)
	p.offered = append(p.offered, names)
	p.said = append(p.said, req.Messages[len(req.Messages)-1].Content)
	ch := make(chan ai.Event, len(turn))
	for _, ev := range turn {
		ch <- ev
	}
	close(ch)
	return ch, nil
}

func (p *recordingAIProvider) Name() string { return "recording" }

func (p *recordingAIProvider) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.prompts)
}

func textTurn(text string) []ai.Event {
	return []ai.Event{{Type: ai.EventTextDelta, Text: text}, {Type: ai.EventDone, StopReason: "end_turn"}}
}

// chatClient serves the real ChatService, behind the server's validation and
// auth interceptors, with the model replaced by provider.
func (e *accessEnv) chatClient(provider ai.Provider) toquiv1connect.ChatServiceClient {
	e.t.Helper()
	chatSvc := chat.NewService(provider, chatstore.New(e.pool), tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
	h := handlers.NewChatHandler(chatSvc, e.tripSvc, e.themes, nil, nil, e.pool)
	mux := http.NewServeMux()
	mux.Handle(toquiv1connect.NewChatServiceHandler(h,
		connect.WithInterceptors(validate.NewInterceptor(), auth.NewAuthInterceptor(e.authSvc))))
	srv := httptest.NewServer(mux)
	e.t.Cleanup(srv.Close)
	return toquiv1connect.NewChatServiceClient(srv.Client(), srv.URL)
}

func as[T any](e *accessEnv, userID uuid.UUID, msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set("Authorization", "Bearer "+e.token(userID))
	return req
}

// send returns the reply's text, or the error the RPC ended with.
func (e *accessEnv) send(client toquiv1connect.ChatServiceClient, userID uuid.UUID, msg *toquiv1.SendMessageRequest) (string, error) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stream, err := client.SendMessage(ctx, as(e, userID, msg))
	if err != nil {
		return "", err
	}
	defer stream.Close()
	var text strings.Builder
	for stream.Receive() {
		switch ev := stream.Msg().Event.(type) {
		case *toquiv1.SendMessageResponse_TextDelta:
			text.WriteString(ev.TextDelta.Text)
		case *toquiv1.SendMessageResponse_Error:
			e.t.Fatalf("stream error event: %s", ev.Error.Message)
		}
	}
	return text.String(), stream.Err()
}

// A removed collaborator, a stranger and an invitee who never accepted are
// refused before the model runs or a session row is written, on every RPC
// that takes the trip's id.
func TestChat_RefusesATripTheCallerCannotOpen(t *testing.T) {
	e := newAccessEnv(t)
	ctx := context.Background()
	provider := &recordingAIProvider{turns: [][]ai.Event{textTurn("Day 1 is the Colosseum.")}}
	client := e.chatClient(provider)
	tripID := e.trip.ID.String()

	store := chatstore.New(e.pool)
	earlier, err := store.CreateSession(ctx, e.editor.ID.String(), tripID, "planning")
	if err != nil {
		t.Fatalf("create the editor's session: %v", err)
	}
	if err := store.AddMessage(ctx, e.editor.ID.String(), tripID, earlier.ID, &chatstore.ChatMessage{Role: "user", Content: "What is on day 1?"}); err != nil {
		t.Fatalf("add message: %v", err)
	}
	e.remove(e.editor)
	sessionsBefore := e.count(`SELECT count(*) FROM chat_sessions`)
	messagesBefore := e.count(`SELECT count(*) FROM chat_messages`)

	_, openErr := e.send(client, e.stranger.ID, &toquiv1.SendMessageRequest{TripId: uuid.NewString(), Content: "hello", Mode: toquiv1.ChatMode_CHAT_MODE_PLANNING})
	unknownTrip := wantDenied(t, "a trip id that was never issued", openErr, connect.CodeNotFound)

	for who, userID := range map[string]uuid.UUID{
		"a stranger":                    e.stranger.ID,
		"a removed collaborator":        e.editor.ID,
		"an invitee who never accepted": e.invited.ID,
	} {
		for mode, m := range map[string]toquiv1.ChatMode{
			"planning":  toquiv1.ChatMode_CHAT_MODE_PLANNING,
			"companion": toquiv1.ChatMode_CHAT_MODE_COMPANION,
			"selection": toquiv1.ChatMode_CHAT_MODE_SELECTION,
		} {
			_, err := e.send(client, userID, &toquiv1.SendMessageRequest{TripId: tripID, Content: "What is on the plan for day 1?", Mode: m})
			if msg := wantDenied(t, "SendMessage by "+who+" in "+mode, err, connect.CodeNotFound); msg != unknownTrip {
				t.Errorf("SendMessage by %s in %s: %q, want the unknown-trip answer %q", who, mode, msg, unknownTrip)
			}
		}
		_, err := client.ListChatSessions(ctx, as(e, userID, &toquiv1.ListChatSessionsRequest{TripId: tripID}))
		wantDenied(t, "ListChatSessions by "+who, err, connect.CodeNotFound)
		_, err = client.GetChatHistory(ctx, as(e, userID, &toquiv1.GetChatHistoryRequest{TripId: tripID}))
		wantDenied(t, "GetChatHistory by "+who, err, connect.CodeNotFound)
	}

	_, err = e.send(client, e.editor.ID, &toquiv1.SendMessageRequest{TripId: tripID, SessionId: earlier.ID, Content: "Add a gelato stop", Mode: toquiv1.ChatMode_CHAT_MODE_PLANNING})
	wantDenied(t, "SendMessage on the removed collaborator's old session", err, connect.CodeNotFound)
	_, err = client.GetChatHistory(ctx, as(e, e.editor.ID, &toquiv1.GetChatHistoryRequest{TripId: tripID, SessionId: earlier.ID}))
	wantDenied(t, "GetChatHistory of the removed collaborator's old session", err, connect.CodeNotFound)

	if n := provider.calls(); n != 0 {
		t.Errorf("the model ran %d times for callers who cannot open the trip", n)
	}
	if n := e.count(`SELECT count(*) FROM chat_sessions`); n != sessionsBefore {
		t.Errorf("chat sessions went from %d to %d", sessionsBefore, n)
	}
	if n := e.count(`SELECT count(*) FROM chat_messages`); n != messagesBefore {
		t.Errorf("chat messages went from %d to %d", messagesBefore, n)
	}

	if _, err := e.send(client, e.viewer.ID, &toquiv1.SendMessageRequest{TripId: tripID, Content: "What is on the plan for day 1?", Mode: toquiv1.ChatMode_CHAT_MODE_PLANNING}); err != nil {
		t.Errorf("a viewer, who can open the trip, was refused: %v", err)
	}
}

// Chat is each person's own: another member's session is not found, where it
// used to be a server error.
func TestChat_AnotherMembersSessionIsNotFound(t *testing.T) {
	e := newAccessEnv(t)
	ctx := context.Background()
	provider := &recordingAIProvider{turns: [][]ai.Event{textTurn("unused")}}
	client := e.chatClient(provider)
	tripID := e.trip.ID.String()

	theirs, err := chatstore.New(e.pool).CreateSession(ctx, e.editor.ID.String(), tripID, "planning")
	if err != nil {
		t.Fatalf("create the editor's session: %v", err)
	}

	_, err = client.GetChatHistory(ctx, as(e, e.owner.ID, &toquiv1.GetChatHistoryRequest{TripId: tripID, SessionId: theirs.ID}))
	wantDenied(t, "GetChatHistory of another member's session", err, connect.CodeNotFound)
	_, err = e.send(client, e.owner.ID, &toquiv1.SendMessageRequest{TripId: tripID, SessionId: theirs.ID, Content: "hello", Mode: toquiv1.ChatMode_CHAT_MODE_PLANNING})
	wantDenied(t, "SendMessage into another member's session", err, connect.CodeNotFound)

	if n := provider.calls(); n != 0 {
		t.Errorf("the model ran %d times", n)
	}
	if n := e.count(`SELECT count(*) FROM chat_messages WHERE session_id = $1`, theirs.ID); n != 0 {
		t.Errorf("%d messages were written into another member's session", n)
	}
}

var tripWriteTools = []string{"create_itinerary_items", "delete_itinerary_items", "move_itinerary_items", "edit_itinerary_items", "update_trip"}

// A viewer who asks for a change gets one plain reply. Nothing in their
// prompt names a tool that changes the trip, under the default persona or an
// expert, and the turn is not re-prompted for one.
func TestChat_ViewerIsToldTheyCannotEditAndIsNotRePrompted(t *testing.T) {
	const reply = "You have view-only access to this trip, so the owner or an editor would need to make that change."
	for _, tc := range []struct {
		name   string
		expert bool
		mode   toquiv1.ChatMode
		voice  string
	}{
		{"default persona, planning", false, toquiv1.ChatMode_CHAT_MODE_PLANNING, "You are Toqui"},
		{"default persona, companion", false, toquiv1.ChatMode_CHAT_MODE_COMPANION, "You are Toqui"},
		{"expert persona, planning", true, toquiv1.ChatMode_CHAT_MODE_PLANNING, "You are an expert local guide"},
		{"expert persona, companion", true, toquiv1.ChatMode_CHAT_MODE_COMPANION, "You are an expert local guide"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newAccessEnv(t)
			if tc.expert {
				e.aFoodTripToItaly()
			}
			provider := &recordingAIProvider{turns: [][]ai.Event{textTurn(reply)}}
			client := e.chatClient(provider)

			got, err := e.send(client, e.viewer.ID, &toquiv1.SendMessageRequest{
				TripId:  e.trip.ID.String(),
				Content: "Please add a gelato stop at Giolitti to my itinerary on day 2, and delete the Colosseum.",
				Mode:    tc.mode,
			})
			if err != nil {
				t.Fatalf("send: %v", err)
			}
			if got != reply {
				t.Errorf("reply = %q, want %q", got, reply)
			}
			if n := provider.calls(); n != 1 {
				t.Fatalf("the model was called %d times, want 1: the reply was re-prompted for a tool call", n)
			}
			prompt := provider.prompts[0]
			for _, want := range []string{tc.voice, "VIEW-ONLY ACCESS", "can read the plan but cannot change it", "owner or an editor"} {
				if !strings.Contains(prompt, want) {
					t.Errorf("the viewer's system prompt lacks %q", want)
				}
			}
			for _, tool := range tripWriteTools {
				if strings.Contains(prompt, tool) {
					t.Errorf("the viewer's system prompt names %s, a tool they are not given", tool)
				}
				if slices.Contains(provider.offered[0], tool) {
					t.Errorf("a viewer was offered %s", tool)
				}
			}
			if n := e.count(`SELECT count(*) FROM itinerary_items WHERE trip_id = $1`, e.trip.ID); n != 1 {
				t.Errorf("the plan has %d items after a viewer's request, want the 1 it had", n)
			}
		})
	}
}

// An editor is not a viewer: their prompt keeps the rules for the tools they
// are given, and only update_trip, the owner's, is withheld.
func TestChat_EditorKeepsTheWriteToolsAndTheirRules(t *testing.T) {
	e := newAccessEnv(t)
	provider := &recordingAIProvider{turns: [][]ai.Event{textTurn("Day 1 is the Colosseum.")}}
	client := e.chatClient(provider)

	if _, err := e.send(client, e.editor.ID, &toquiv1.SendMessageRequest{
		TripId:  e.trip.ID.String(),
		Content: "What is on the plan for day 1?",
		Mode:    toquiv1.ChatMode_CHAT_MODE_PLANNING,
	}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if provider.calls() == 0 {
		t.Fatal("the model was not called")
	}
	prompt, offered := provider.prompts[0], provider.offered[0]
	if strings.Contains(prompt, "VIEW-ONLY ACCESS") {
		t.Error("an editor was told they have view-only access")
	}
	for _, want := range []string{
		"your FIRST action in that turn MUST be to call create_itinerary_items",
		"ITINERARY TOOL USAGE: ALWAYS use the create_itinerary_items tool",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the editor's system prompt lacks %q", want)
		}
	}
	for _, tool := range []string{"create_itinerary_items", "delete_itinerary_items", "move_itinerary_items", "edit_itinerary_items"} {
		if !slices.Contains(offered, tool) {
			t.Errorf("an editor was not offered %s", tool)
		}
	}
	if slices.Contains(offered, "update_trip") {
		t.Error("an editor was offered update_trip")
	}
	if strings.Contains(prompt, "update_trip") {
		t.Error("an editor's prompt names update_trip, which they are not offered")
	}
}

// The session is filed under the trip's own id however the request spelled
// it, which is where trip deletion and retention look for it.
func TestChat_StoresTheSessionUnderTheTripsOwnID(t *testing.T) {
	e := newAccessEnv(t)
	ctx := context.Background()
	provider := &recordingAIProvider{turns: [][]ai.Event{textTurn("Day 1 is the Colosseum.")}}
	client := e.chatClient(provider)
	shouted := strings.ToUpper(e.trip.ID.String())

	if _, err := e.send(client, e.owner.ID, &toquiv1.SendMessageRequest{
		TripId: shouted, Content: "What is on the plan for day 1?", Mode: toquiv1.ChatMode_CHAT_MODE_PLANNING,
	}); err != nil {
		t.Fatalf("send: %v", err)
	}

	var storedUnder string
	if err := e.pool.QueryRow(ctx, `SELECT trip_id FROM chat_sessions WHERE user_id = $1`, e.owner.ID.String()).Scan(&storedUnder); err != nil {
		t.Fatalf("load session: %v", err)
	}
	if storedUnder != e.trip.ID.String() {
		t.Errorf("the session is stored under %q, want the trip's id %q", storedUnder, e.trip.ID)
	}

	sessions, err := client.ListChatSessions(ctx, as(e, e.owner.ID, &toquiv1.ListChatSessionsRequest{TripId: shouted}))
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(sessions.Msg.Sessions) != 1 {
		t.Errorf("listing by the upper-case id found %d sessions, want 1", len(sessions.Msg.Sessions))
	}
	history, err := client.GetChatHistory(ctx, as(e, e.owner.ID, &toquiv1.GetChatHistoryRequest{TripId: shouted}))
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history.Msg.Messages) == 0 {
		t.Error("history by the upper-case id is empty")
	}
}

func moveTurn(id, args string) []ai.Event {
	return []ai.Event{
		{Type: ai.EventToolCall, Tool: &ai.ToolCall{ID: id, Name: "move_itinerary_items", Arguments: args}},
		{Type: ai.EventDone, StopReason: "tool_use"},
	}
}

func (e *accessEnv) dayOf(itemID uuid.UUID) int {
	e.t.Helper()
	return e.count(`SELECT day_number FROM itinerary_items WHERE id = $1`, itemID)
}

// An editor's chat moves an item, as the ReorderItineraryItem RPC does for
// them; a ref the trip does not have is named as no such item.
func TestChat_EditorMovesAnItemThroughTheTool(t *testing.T) {
	e := newAccessEnv(t)
	ref := e.colosseum.ID.String()[:8]
	provider := &recordingAIProvider{turns: [][]ai.Event{
		moveTurn("call_move", fmt.Sprintf(`{"items":[%q],"to_day":2}`, ref)),
		moveTurn("call_unknown", `{"items":["0badc0de"],"to_day":3}`),
		textTurn("The Colosseum is on day 2 now."),
	}}
	client := e.chatClient(provider)

	if _, err := e.send(client, e.editor.ID, &toquiv1.SendMessageRequest{
		TripId:  e.trip.ID.String(),
		Content: "Move the Colosseum to day 2.",
		Mode:    toquiv1.ChatMode_CHAT_MODE_PLANNING,
	}); err != nil {
		t.Fatalf("send: %v", err)
	}

	if day := e.dayOf(e.colosseum.ID); day != 2 {
		t.Errorf("the Colosseum is on day %d, want 2", day)
	}
	env := &TestEnv{Pool: e.pool}
	moved := toolResultOf(t, env, "call_move")
	for _, want := range []string{`\"moved_count\":1`, `\"from\":\"Day 1\"`, `\"to\":\"Day 2\"`, "[" + ref + "] Colosseum"} {
		if !strings.Contains(moved, want) {
			t.Errorf("the editor's move answered %s, want %s in it", moved, want)
		}
	}
	unknown := toolResultOf(t, env, "call_unknown")
	if !strings.Contains(unknown, "no such item") || !strings.Contains(unknown, "0badc0de") || !strings.Contains(unknown, "NOTHING WAS MOVED") {
		t.Errorf("an unknown ref answered %s, want \"no such item\" naming 0badc0de", unknown)
	}
	for _, leak := range []string{"no rows", "result set", "failed to move item"} {
		if strings.Contains(moved+unknown, leak) {
			t.Errorf("a move's answer carries %q: %s %s", leak, moved, unknown)
		}
	}
}

func (e *accessEnv) book(userID uuid.UUID, code string) dbgen.Booking {
	e.t.Helper()
	b, err := e.queries.CreateBooking(context.Background(), dbgen.CreateBookingParams{
		UserID:           userID,
		TripID:           pgtype.UUID{Bytes: e.trip.ID, Valid: true},
		Type:             "hotel",
		ConfirmationCode: pgtype.Text{String: code, Valid: true},
		Title:            "Stay " + code,
		Source:           "manual",
		StartTime:        pgtype.Timestamptz{Time: time.Date(2027, 5, 10, 15, 0, 0, 0, time.UTC), Valid: true},
	})
	if err != nil {
		e.t.Fatalf("create booking %s: %v", code, err)
	}
	return b
}

func pdfText(t *testing.T, doc []byte) string {
	t.Helper()
	r, err := pdf.NewReader(bytes.NewReader(doc), int64(len(doc)))
	if err != nil {
		t.Fatalf("open PDF: %v", err)
	}
	plain, err := r.GetPlainText()
	if err != nil {
		t.Fatalf("read PDF text: %v", err)
	}
	text, err := io.ReadAll(plain)
	if err != nil {
		t.Fatalf("read PDF text: %v", err)
	}
	return string(text)
}

// Whoever can read the plan can take it away as a calendar or a PDF. Both
// carry the plan and the asker's own bookings, nobody else's.
func TestExports_OpenToCollaboratorsWithOnlyTheirOwnBookings(t *testing.T) {
	e := newAccessEnv(t)
	e.book(e.owner.ID, "OWNERCODE1")
	e.book(e.viewer.ID, "VIEWERCODE1")
	// The calendar holds only what has a date; the item gets one from its day.
	if _, err := e.pool.Exec(context.Background(), `UPDATE trips SET start_date = '2027-05-10' WHERE id = $1`, e.trip.ID); err != nil {
		t.Fatalf("date the trip: %v", err)
	}
	ical := handlers.NewICalExportHandler(e.tripSvc, e.authSvc, e.pool).HandleExportICal
	pdf := handlers.NewPDFExportHandler(e.tripSvc, e.authSvc, e.pool).HandleExportPDF
	base := "/api/trips/" + e.trip.ID.String() + "/export/"

	for who, userID := range map[string]uuid.UUID{"an editor": e.editor.ID, "a viewer": e.viewer.ID} {
		cal := e.rest(ical, userID, http.MethodGet, base+"ical", "")
		if cal.Code != http.StatusOK {
			t.Errorf("calendar for %s: status %d %q, want 200", who, cal.Code, cal.Body.String())
			continue
		}
		body := cal.Body.String()
		if !strings.Contains(body, "SUMMARY:Colosseum") {
			t.Errorf("calendar for %s lacks the plan's item", who)
		}
		if strings.Contains(body, "OWNERCODE1") {
			t.Errorf("calendar for %s carries the owner's booking", who)
		}
		if userID == e.viewer.ID && !strings.Contains(body, "VIEWERCODE1") {
			t.Error("the viewer's calendar lacks their own booking")
		}
		if userID == e.editor.ID && strings.Contains(body, "VIEWERCODE1") {
			t.Error("the editor's calendar carries the viewer's booking")
		}

		doc := e.rest(pdf, userID, http.MethodGet, base+"pdf", "")
		if doc.Code != http.StatusOK {
			t.Errorf("PDF for %s: status %d %q, want 200", who, doc.Code, doc.Body.String())
			continue
		}
		text := pdfText(t, doc.Body.Bytes())
		if !strings.Contains(text, "Colosseum") {
			t.Errorf("PDF for %s lacks the plan's item", who)
		}
		if strings.Contains(text, "OWNERCODE1") {
			t.Errorf("PDF for %s carries the owner's booking", who)
		}
		if userID == e.viewer.ID && !strings.Contains(text, "VIEWERCODE1") {
			t.Error("the viewer's PDF lacks their own booking")
		}
		if userID == e.editor.ID && strings.Contains(text, "VIEWERCODE1") {
			t.Error("the editor's PDF carries the viewer's booking")
		}
	}

	for who, userID := range map[string]uuid.UUID{"a stranger": e.stranger.ID, "an invitee who never accepted": e.invited.ID} {
		for name, h := range map[string]http.HandlerFunc{"ical": ical, "pdf": pdf} {
			if rec := e.rest(h, userID, http.MethodGet, base+name, ""); rec.Code != http.StatusNotFound {
				t.Errorf("%s export for %s: status %d, want 404", name, who, rec.Code)
			}
		}
	}
}

// A lookup that fails is a server error: 404 is for a trip the caller cannot
// see, and would tell them a trip they own is gone.
func TestExports_ADatabaseFailureIsNotATripNotFound(t *testing.T) {
	e := newAccessEnv(t)
	down, err := pgxpool.New(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	down.Close()
	tripSvc := trip.NewService(down)
	base := "/api/trips/" + e.trip.ID.String() + "/export/"

	for name, h := range map[string]http.HandlerFunc{
		"ical": handlers.NewICalExportHandler(tripSvc, e.authSvc, down).HandleExportICal,
		"pdf":  handlers.NewPDFExportHandler(tripSvc, e.authSvc, down).HandleExportPDF,
	} {
		rec := e.rest(h, e.owner.ID, http.MethodGet, base+name, "")
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s export with the database down: status %d %q, want 500", name, rec.Code, rec.Body.String())
		}
	}
}

func TestSearchItinerary_CoversTripsSharedWithTheCaller(t *testing.T) {
	e := newAccessEnv(t)
	search := handlers.NewSearchHandler(e.authSvc, e.pool).HandleSearchItinerary

	theirs := e.book(e.owner.ID, "OWNERCODE1")
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE itinerary_items SET booking_id = $1, metadata = '{"day_summary":"Ancient Rome"}' WHERE id = $2`,
		theirs.ID, e.colosseum.ID); err != nil {
		t.Fatalf("link item to booking: %v", err)
	}

	found := func(userID uuid.UUID) []map[string]any {
		t.Helper()
		rec := e.rest(search, userID, http.MethodGet, "/api/search/itinerary?q=colosseum", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("search: status %d %q", rec.Code, rec.Body.String())
		}
		var out struct {
			Items []map[string]any `json:"items"`
			Count int              `json:"count"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if out.Count != len(out.Items) {
			t.Fatalf("count %d for %d items", out.Count, len(out.Items))
		}
		return out.Items
	}
	hits := func(userID uuid.UUID) int { return len(found(userID)) }

	for who, tc := range map[string]struct {
		userID uuid.UUID
		want   int
	}{
		"the owner":                     {e.owner.ID, 1},
		"an editor":                     {e.editor.ID, 1},
		"a viewer":                      {e.viewer.ID, 1},
		"an invitee who never accepted": {e.invited.ID, 0},
		"a stranger":                    {e.stranger.ID, 0},
	} {
		if got := hits(tc.userID); got != tc.want {
			t.Errorf("search by %s found %d items, want %d", who, got, tc.want)
		}
	}

	// What GetItinerary shows of an item, and not the booking it is linked to.
	shown := []string{
		"cost_currency", "day_number", "description", "end_time", "estimated_cost_cents",
		"id", "local_end_time", "local_start_time", "order_in_day", "start_time", "timezone", "title", "trip_id", "type",
	}
	if hit := found(e.editor.ID); len(hit) == 1 {
		if got := slices.Sorted(maps.Keys(hit[0])); !slices.Equal(got, shown) {
			t.Errorf("a hit carries %v, want %v", got, shown)
		}
		if hit[0]["id"] != e.colosseum.ID.String() || hit[0]["trip_id"] != e.trip.ID.String() || hit[0]["title"] != "Colosseum" {
			t.Errorf("a hit does not say which item it is: %v", hit[0])
		}
	}

	e.remove(e.viewer)
	if got := hits(e.viewer.ID); got != 0 {
		t.Errorf("search by a removed viewer still found %d items", got)
	}
}

// Someone on the trip who lacks the right is told so; someone who cannot see
// the trip gets the answer an unknown id gets. Neither is a server error.
func TestTripRPCs_RefuseByWhatTheCallerCanSee(t *testing.T) {
	e := newAccessEnv(t)
	h := handlers.NewTripHandler(e.tripSvc, nil, nil, e.queries)
	tripID := e.trip.ID.String()

	calls := map[string]func(ctx context.Context, tripID string) error{
		"UpdateTrip": func(ctx context.Context, id string) error {
			_, err := h.UpdateTrip(ctx, connect.NewRequest(&toquiv1.UpdateTripRequest{Id: id, Title: "Renamed"}))
			return err
		},
		"DeleteTrip": func(ctx context.Context, id string) error {
			_, err := h.DeleteTrip(ctx, connect.NewRequest(&toquiv1.DeleteTripRequest{Id: id}))
			return err
		},
		"CloneTrip": func(ctx context.Context, id string) error {
			_, err := h.CloneTrip(ctx, connect.NewRequest(&toquiv1.CloneTripRequest{TripId: id, Title: "Copy"}))
			return err
		},
		"ReorderItineraryItem": func(ctx context.Context, id string) error {
			_, err := h.ReorderItineraryItem(ctx, connect.NewRequest(&toquiv1.ReorderItineraryItemRequest{
				TripId: id, ItemId: e.colosseum.ID.String(), TargetDay: 3, TargetPosition: 1,
			}))
			return err
		},
		"GetItinerary": func(ctx context.Context, id string) error {
			_, err := h.GetItinerary(ctx, connect.NewRequest(&toquiv1.GetItineraryRequest{TripId: id}))
			return err
		},
		"GetTrip": func(ctx context.Context, id string) error {
			_, err := h.GetTrip(ctx, connect.NewRequest(&toquiv1.GetTripRequest{Id: id}))
			return err
		},
	}
	// The lowest role each call is open to; everyone on the trip below it is
	// refused with permission_denied.
	const (
		viewer = iota + 1
		editor
		owner
	)
	needs := map[string]int{
		"UpdateTrip":           owner,
		"DeleteTrip":           owner,
		"CloneTrip":            owner,
		"ReorderItineraryItem": editor,
		"GetItinerary":         viewer,
		"GetTrip":              viewer,
	}
	members := map[string]struct {
		userID uuid.UUID
		role   int
	}{
		"an editor": {e.editor.ID, editor},
		"a viewer":  {e.viewer.ID, viewer},
	}
	outsiders := map[string]uuid.UUID{"a stranger": e.stranger.ID, "an invitee who never accepted": e.invited.ID}

	for name, call := range calls {
		unknown := wantDenied(t, name+" on an unknown id", call(auth.ContextWithUserID(context.Background(), e.stranger.ID), uuid.NewString()), connect.CodeNotFound)
		for who, userID := range outsiders {
			msg := wantDenied(t, name+" by "+who, call(auth.ContextWithUserID(context.Background(), userID), tripID), connect.CodeNotFound)
			if msg != unknown {
				t.Errorf("%s by %s: %q, want the unknown-id answer %q", name, who, msg, unknown)
			}
		}
		for who, m := range members {
			err := call(auth.ContextWithUserID(context.Background(), m.userID), tripID)
			if m.role >= needs[name] {
				if err != nil {
					t.Errorf("%s by %s: %v, want it allowed", name, who, err)
				}
				continue
			}
			wantDenied(t, name+" by "+who, err, connect.CodePermissionDenied)
		}
	}

	after, err := e.tripSvc.GetByID(context.Background(), e.owner.ID, e.trip.ID)
	if err != nil {
		t.Fatalf("the trip is gone after refused calls: %v", err)
	}
	if after.Title != "Rome" {
		t.Errorf("the trip is titled %q after refused updates", after.Title)
	}
	if n := e.count(`SELECT count(*) FROM trips`); n != 1 {
		t.Errorf("%d trips after refused clones, want 1", n)
	}
}

func TestExtractBookingField_SomeoneElsesBookingIsNotFound(t *testing.T) {
	e := newAccessEnv(t)
	theirs := e.book(e.owner.ID, "OWNERCODE1")
	model := &failingAIProvider{}
	h := handlers.NewBookingHandler(booking.NewService(e.pool, model), e.queries)
	ctx := auth.ContextWithUserID(context.Background(), e.editor.ID)

	ask := func(bookingID string) error {
		_, err := h.ExtractBookingField(ctx, connect.NewRequest(&toquiv1.ExtractBookingFieldRequest{
			BookingId: bookingID, Question: "What is the confirmation code?",
		}))
		return err
	}
	unknown := wantDenied(t, "a booking id that was never issued", ask(uuid.NewString()), connect.CodeNotFound)
	if msg := wantDenied(t, "another member's booking", ask(theirs.ID.String()), connect.CodeNotFound); msg != unknown {
		t.Errorf("another member's booking: %q, want the unknown-id answer %q", msg, unknown)
	}
	if model.calls != 0 {
		t.Errorf("the model was asked %d times about bookings the caller cannot see", model.calls)
	}
}
