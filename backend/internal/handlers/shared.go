package handlers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/gallowaysoftware/toqui/backend/internal/audit"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// SharedHandler serves the public shared trip endpoint and the owner's
// endpoints that read, enable and disable sharing.
type SharedHandler struct {
	tripSvc     *trip.Service
	bookingSvc  *booking.Service
	authSvc     *auth.Service
	frontendURL string
}

// NewSharedHandler creates a new SharedHandler.
func NewSharedHandler(tripSvc *trip.Service, authSvc *auth.Service, frontendURL string) *SharedHandler {
	return &SharedHandler{
		tripSvc:     tripSvc,
		authSvc:     authSvc,
		frontendURL: frontendURL,
	}
}

// WithBookingService gives the handler the trip's confirmation codes to
// blank in the public view. Without it only the import's note is dropped.
func (h *SharedHandler) WithBookingService(svc *booking.Service) *SharedHandler {
	h.bookingSvc = svc
	return h
}

// --- JSON response types ---

// The public answer holds what the shared page shows (lib/sharedTrip.ts) and
// nothing else: anyone with the link reads all of it, shown or not.
type sharedTripResponse struct {
	Trip      sharedTripInfo       `json:"trip"`
	Itinerary []sharedItineraryDay `json:"itinerary"`
}

type sharedTripInfo struct {
	Title              string `json:"title"`
	Description        string `json:"description,omitempty"`
	DestinationCountry string `json:"destination_country,omitempty"`
	StartDate          string `json:"start_date,omitempty"`
	EndDate            string `json:"end_date,omitempty"`
}

type sharedItineraryDay struct {
	DayNumber int32                 `json:"day_number"`
	Items     []sharedItineraryItem `json:"items"`
}

type sharedItineraryItem struct {
	Title       string `json:"title"`
	Type        string `json:"type,omitempty"`
	Description string `json:"description,omitempty"`
	// A planned item's own times. A booked item's stay out, with the rest of
	// what the booking says.
	LocalStartTime string `json:"local_start_time,omitempty"`
	LocalEndTime   string `json:"local_end_time,omitempty"`
}

type enableSharingRequest struct {
	TripID string `json:"trip_id"`
}

type enableSharingResponse struct {
	ShareToken string `json:"share_token"`
	ShareURL   string `json:"share_url"`
}

type disableSharingRequest struct {
	TripID string `json:"trip_id"`
}

type sharingStatusResponse struct {
	Shared     bool   `json:"shared"`
	ShareToken string `json:"share_token,omitempty"`
}

// HandlePublicView handles GET /shared/{token} — returns trip + itinerary (no auth).
func (h *SharedHandler) HandlePublicView(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// A copy kept by a proxy would go on answering after the owner stops sharing.
	w.Header().Set("Cache-Control", "no-store")

	// Extract token from path: /shared/{token}
	token := strings.TrimPrefix(r.URL.Path, "/shared/")
	if token == "" || strings.Contains(token, "/") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	ctx := r.Context()

	t, err := h.tripSvc.GetByShareToken(ctx, token)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		slog.Error("get trip by share token failed", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	items, err := h.tripSvc.GetItinerary(ctx, t.ID)
	if err != nil {
		slog.Error("get itinerary for shared trip failed", "trip_id", t.ID, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	transfers, err := h.tripSvc.TransferItems(ctx, t.ID)
	if err != nil {
		slog.Error("get transfers for shared trip failed", "trip_id", t.ID, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	redactTransfers(items, transfers)

	// Whoever holds a confirmation code can change or cancel the booking, and
	// a link gets passed around: no answer is better than an unchecked one.
	var codes []string
	if h.bookingSvc != nil {
		codes, err = h.bookingSvc.ConfirmationCodesByTrip(ctx, t.ID)
		if err != nil {
			slog.Error("get confirmation codes for shared trip failed", "trip_id", t.ID, "error", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	redact, err := confirmationRedactor(codes)
	if err != nil {
		slog.Error("redact shared trip failed", "trip_id", t.ID, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Nobody is left to read the answer of a request that has ended.
	public := func(text string) string {
		if ctx.Err() != nil {
			return ""
		}
		return redact(text)
	}

	resp := sharedTripResponse{
		Trip:      buildSharedTripInfo(t, public),
		Itinerary: buildSharedItinerary(items, public),
	}

	if ctx.Err() != nil {
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		slog.Error("failed to encode shared trip response", "error", err)
	}
}

// HandleShare handles /api/trips/share: GET reads whether the trip is shared,
// POST shares it.
func (h *SharedHandler) HandleShare(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		h.HandleStatus(w, r)
		return
	}
	h.HandleEnable(w, r)
}

// HandleStatus handles GET /api/trips/share?trip_id= — whether the caller's
// own trip is shared, and the token of its link if so.
func (h *SharedHandler) HandleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	userID, ok := h.authenticateRequest(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	tripID, err := uuid.Parse(r.URL.Query().Get("trip_id"))
	if err != nil {
		http.Error(w, "invalid trip_id", http.StatusBadRequest)
		return
	}

	token, err := h.tripSvc.ShareToken(r.Context(), userID, tripID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "trip not found", http.StatusNotFound)
			return
		}
		slog.Error("get sharing status failed", "user_id", userID, "trip_id", tripID, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	// The token is the whole of the link's secret.
	w.Header().Set("Cache-Control", "private, no-store")
	if err := json.NewEncoder(w).Encode(sharingStatusResponse{
		Shared:     token != "",
		ShareToken: token,
	}); err != nil {
		slog.Error("failed to encode sharing status response", "error", err)
	}
}

// HandleEnable handles POST /api/trips/share — shares the caller's own trip
// and answers with its link. A trip already shared keeps the link it has.
func (h *SharedHandler) HandleEnable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	userID, ok := h.authenticateRequest(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MB limit
	var req enableSharingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	tripID, err := uuid.Parse(req.TripID)
	if err != nil {
		http.Error(w, "invalid trip_id", http.StatusBadRequest)
		return
	}

	token, created, err := h.tripSvc.EnableSharing(r.Context(), userID, tripID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "trip not found", http.StatusNotFound)
			return
		}
		slog.Error("enable sharing failed", "user_id", userID, "trip_id", tripID, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if created {
		audit.Log(audit.EventTripShare, "user_id", userID.String(), "trip_id", tripID.String())
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(enableSharingResponse{
		ShareToken: token,
		ShareURL:   h.frontendURL + "/shared/" + token,
	}); err != nil {
		slog.Error("failed to encode enable sharing response", "error", err)
	}
}

// HandleDisable handles POST /api/trips/unshare — takes the link off the
// caller's own trip, after which its old address answers 404.
func (h *SharedHandler) HandleDisable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	userID, ok := h.authenticateRequest(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MB limit
	var req disableSharingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	tripID, err := uuid.Parse(req.TripID)
	if err != nil {
		http.Error(w, "invalid trip_id", http.StatusBadRequest)
		return
	}

	stopped, err := h.tripSvc.DisableSharing(r.Context(), userID, tripID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "trip not found", http.StatusNotFound)
			return
		}
		slog.Error("disable sharing failed", "user_id", userID, "trip_id", tripID, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if stopped {
		audit.Log(audit.EventTripUnshare, "user_id", userID.String(), "trip_id", tripID.String())
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(map[string]string{"status": "ok"}); err != nil {
		slog.Error("failed to encode disable sharing response", "error", err)
	}
}

// authenticateRequest delegates to the shared authenticateRESTRequest helper.
func (h *SharedHandler) authenticateRequest(r *http.Request) (uuid.UUID, bool) {
	return authenticateRESTRequest(r, h.authSvc)
}

// buildSharedTripInfo converts a dbgen.Trip to the public-safe response format.
func buildSharedTripInfo(t *dbgen.Trip, public func(string) string) sharedTripInfo {
	info := sharedTripInfo{Title: public(t.Title)}
	if t.Description.Valid {
		info.Description = public(t.Description.String)
	}
	// A code where the assistant placed the trip, else whatever was typed.
	if t.DestinationCountry.Valid {
		info.DestinationCountry = public(t.DestinationCountry.String)
	}
	if t.StartDate.Valid {
		info.StartDate = t.StartDate.Time.Format("2006-01-02")
	}
	if t.EndDate.Valid {
		info.EndDate = t.EndDate.Time.Format("2006-01-02")
	}
	return info
}

// buildSharedItinerary groups itinerary items by day for the public response.
func buildSharedItinerary(items []dbgen.ItineraryItem, public func(string) string) []sharedItineraryDay {
	dayMap := make(map[int32]*sharedItineraryDay)
	var dayOrder []int32

	for _, item := range items {
		dayNum := int32(0)
		if item.DayNumber.Valid {
			dayNum = item.DayNumber.Int32
		}

		day, ok := dayMap[dayNum]
		if !ok {
			day = &sharedItineraryDay{
				DayNumber: dayNum,
				Items:     []sharedItineraryItem{},
			}
			dayMap[dayNum] = day
			dayOrder = append(dayOrder, dayNum)
		}

		si := sharedItineraryItem{}
		if item.Title.Valid {
			si.Title = public(item.Title.String)
		}
		if item.Type.Valid {
			si.Type = public(item.Type.String)
		}
		if item.Description.Valid {
			si.Description = public(item.Description.String)
		}

		if !item.BookingID.Valid {
			si.LocalStartTime = item.LocalStartTime.String()
			si.LocalEndTime = item.LocalEndTime.String()
		}

		day.Items = append(day.Items, si)
	}

	result := make([]sharedItineraryDay, 0, len(dayOrder))
	for _, dayNum := range dayOrder {
		result = append(result, *dayMap[dayNum])
	}
	return result
}
