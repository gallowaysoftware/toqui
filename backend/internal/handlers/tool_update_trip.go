package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

type tripUpdater interface {
	Update(ctx context.Context, userID, tripID uuid.UUID, title, description, status string, startDate, endDate *time.Time, budgetCents *int64, currency, notes, coverImageURL, timezone string) (*dbgen.Trip, error)
	SetDestinations(ctx context.Context, userID, tripID uuid.UUID, countryCodes []string) error
}

// UpdateTripTool is a chat tool that lets the AI modify a trip's title,
// description, or destination countries through conversation. It's injected
// into planning and companion modes so the AI can say "Let me update that
// for you" when the user wants to change trip details.
type UpdateTripTool struct {
	tripSvc   tripUpdater
	tripID    uuid.UUID
	userID    uuid.UUID
	onUpdated func(tripID, title, description string, countries []string)
}

type updateTripArgs struct {
	Title                string   `json:"title"`
	Description          string   `json:"description"`
	DestinationCountries []string `json:"destination_countries"`
	StartDate            string   `json:"start_date"`
	EndDate              string   `json:"end_date"`
}

const tripDaysSupersede = `The trip's dates changed: for the rest of this turn trip_days in this result replaces the "Trip days" list and the day labels on the existing itinerary in your instructions, which show the dates as they were before.`

func NewUpdateTripTool(
	tripSvc *trip.Service,
	tripID uuid.UUID,
	userID uuid.UUID,
	onUpdated func(tripID, title, description string, countries []string),
) *UpdateTripTool {
	return &UpdateTripTool{
		tripSvc:   tripSvc,
		tripID:    tripID,
		userID:    userID,
		onUpdated: onUpdated,
	}
}

func (t *UpdateTripTool) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "update_trip",
		Description: "Update the current trip's title, description, destination countries, or travel dates. Call this when the user wants to rename the trip, change the description, add/change destinations, or set/change the travel date range. Only provide the fields you want to change — omitted fields stay the same.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"title": {
					"type": "string",
					"description": "New trip title, e.g. 'Japan Spring 2026' or 'Weekend in Paris'"
				},
				"description": {
					"type": "string",
					"description": "New trip description summarizing the travel plans"
				},
				"destination_countries": {
					"type": "array",
					"items": {"type": "string"},
					"description": "ISO 3166-1 alpha-2 country codes for the destination countries, e.g. ['JP'] or ['GR','TR']. Replaces the entire list of destinations."
				},
				"start_date": {
					"type": "string",
					"description": "Trip start date in YYYY-MM-DD format, e.g. '2026-10-05'. Set when the user specifies when they're traveling."
				},
				"end_date": {
					"type": "string",
					"description": "Trip end date in YYYY-MM-DD format, e.g. '2026-10-12'. Set when the user specifies when they're returning."
				}
			}
		}`),
	}
}

func (t *UpdateTripTool) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	var params updateTripArgs
	if err := json.Unmarshal(args, &params); err != nil {
		return nil, fmt.Errorf("parse args: %w", err)
	}

	// At least one field must be provided.
	if params.Title == "" && params.Description == "" && len(params.DestinationCountries) == 0 && params.StartDate == "" && params.EndDate == "" {
		return json.Marshal(map[string]string{
			"error":   "no_fields",
			"message": "At least one of title, description, destination_countries, start_date, or end_date must be provided.",
		})
	}

	startDate, endDate, problem := parseTripDateArgs(params.StartDate, params.EndDate)
	if problem != nil {
		return json.Marshal(problem)
	}

	// Update title/description/dates via the trip service. The Update method
	// uses COALESCE so empty strings leave the existing value untouched.
	updated, err := t.tripSvc.Update(ctx, t.userID, t.tripID, params.Title, params.Description, "", startDate, endDate, nil, "", "", "", "")
	if err != nil {
		return nil, fmt.Errorf("update trip: %w", err)
	}

	// Update destinations if provided.
	if len(params.DestinationCountries) > 0 {
		if err := t.tripSvc.SetDestinations(ctx, t.userID, t.tripID, params.DestinationCountries); err != nil {
			slog.Warn("failed to set trip destinations on update",
				"trip_id", t.tripID,
				"countries", params.DestinationCountries,
				"error", err,
			)
			// Non-fatal: title/description update already succeeded.
		}
	}

	if t.onUpdated != nil {
		t.onUpdated(
			updated.ID.String(),
			updated.Title,
			updated.Description.String,
			params.DestinationCountries,
		)
	}

	result := map[string]any{
		"trip_id": updated.ID.String(),
		"title":   updated.Title,
		"message": "Trip updated successfully.",
	}
	if updated.Description.Valid {
		result["description"] = updated.Description.String
	}
	if len(params.DestinationCountries) > 0 {
		result["destination_countries"] = params.DestinationCountries
	}
	if updated.StartDate.Valid {
		result["start_date"] = updated.StartDate.Time.Format(dateFormatISO)
	}
	if updated.EndDate.Valid {
		result["end_date"] = updated.EndDate.Time.Format(dateFormatISO)
	}
	// The system prompt is not rebuilt inside a turn, so after the dates move
	// the model holds the old day table beside this one and has to be told
	// which to believe.
	if startDate != nil || endDate != nil {
		result["trip_days"] = tripCalendar(dateOrNil(updated.StartDate), dateOrNil(updated.EndDate))
		result["message"] = "Trip updated successfully. " + tripDaysSupersede
	}
	return json.Marshal(result)
}
