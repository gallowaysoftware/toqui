package handlers

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/clock"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// SearchHandler serves cross-trip search endpoints.
type SearchHandler struct {
	authSvc *auth.Service
	queries *dbgen.Queries
}

// NewSearchHandler creates a new SearchHandler.
func NewSearchHandler(authSvc *auth.Service, pool *pgxpool.Pool) *SearchHandler {
	return &SearchHandler{
		authSvc: authSvc,
		queries: dbgen.New(pool),
	}
}

// HandleSearchItinerary handles GET /api/search/itinerary?q=ramen&limit=20
func (h *SearchHandler) HandleSearchItinerary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	userID, ok := authenticateRESTRequest(r, h.authSvc)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		http.Error(w, "q parameter is required", http.StatusBadRequest)
		return
	}

	limit := int32(20)
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = int32(n)
		}
	}
	if limit > 100 {
		limit = 100
	}

	items, err := h.queries.SearchItineraryItems(r.Context(), dbgen.SearchItineraryItemsParams{
		UserID:     userID,
		Query:      pgtype.Text{String: q, Valid: true},
		MaxResults: limit,
	})
	if err != nil {
		slog.Error("search itinerary items failed", "error", err, "user_id", userID)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	hits := make([]itinerarySearchHit, len(items))
	for i, item := range items {
		hits[i] = newItinerarySearchHit(item)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"items": hits,
		"count": len(hits),
	})
}

// itinerarySearchHit is an item as GetItinerary shows it to anyone who can
// read the trip. Hits come from shared trips too, so the row's other columns
// (the linked booking, raw metadata) stay out.
type itinerarySearchHit struct {
	ID                 uuid.UUID          `json:"id"`
	TripID             uuid.UUID          `json:"trip_id"`
	DayNumber          pgtype.Int4        `json:"day_number"`
	OrderInDay         pgtype.Int4        `json:"order_in_day"`
	Type               pgtype.Text        `json:"type"`
	Title              pgtype.Text        `json:"title"`
	Description        pgtype.Text        `json:"description"`
	StartTime          pgtype.Timestamptz `json:"start_time"`
	EndTime            pgtype.Timestamptz `json:"end_time"`
	Timezone           pgtype.Text        `json:"timezone"`
	LocalStartTime     clock.Time         `json:"local_start_time"`
	LocalEndTime       clock.Time         `json:"local_end_time"`
	EstimatedCostCents pgtype.Int8        `json:"estimated_cost_cents"`
	CostCurrency       pgtype.Text        `json:"cost_currency"`
}

func newItinerarySearchHit(item dbgen.ItineraryItem) itinerarySearchHit {
	return itinerarySearchHit{
		ID:                 item.ID,
		TripID:             item.TripID,
		DayNumber:          item.DayNumber,
		OrderInDay:         item.OrderInDay,
		Type:               item.Type,
		Title:              item.Title,
		Description:        item.Description,
		StartTime:          item.StartTime,
		EndTime:            item.EndTime,
		Timezone:           item.Timezone,
		LocalStartTime:     item.LocalStartTime,
		LocalEndTime:       item.LocalEndTime,
		EstimatedCostCents: item.EstimatedCostCents,
		CostCurrency:       item.CostCurrency,
	}
}

// HandleSearchBookings handles GET /api/search/bookings?q=delta&limit=20
func (h *SearchHandler) HandleSearchBookings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	userID, ok := authenticateRESTRequest(r, h.authSvc)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		http.Error(w, "q parameter is required", http.StatusBadRequest)
		return
	}

	limit := int32(20)
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = int32(n)
		}
	}
	if limit > 100 {
		limit = 100
	}

	bookings, err := h.queries.SearchBookings(r.Context(), dbgen.SearchBookingsParams{
		UserID:     userID,
		Query:      pgtype.Text{String: q, Valid: true},
		MaxResults: limit,
	})
	if err != nil {
		slog.Error("search bookings failed", "error", err, "user_id", userID)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	for i, b := range bookings {
		bookings[i].Title = booking.ShownTitle(b)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"bookings": bookings,
		"count":    len(bookings),
	})
}
