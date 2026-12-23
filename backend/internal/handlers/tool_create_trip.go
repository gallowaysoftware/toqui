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

type tripCreator interface {
	Create(ctx context.Context, userID uuid.UUID, title, description string, startDate, endDate *time.Time) (*dbgen.Trip, error)
	SetDestinations(ctx context.Context, userID, tripID uuid.UUID, countryCodes []string) error
}

// CreateTripTool is a chat tool that lets the AI create a trip on behalf of the user.
// It's injected into selection mode chat so Toqui can say "Let me create that trip for you."
type CreateTripTool struct {
	tripSvc tripCreator
	userID  uuid.UUID
	// onCreated is called after a trip is created so the handler can emit a TripCreated event.
	onCreated func(tripID, title, description string)
}

type createTripArgs struct {
	Title                string   `json:"title"`
	Description          string   `json:"description"`
	DestinationCountry   string   `json:"destination_country"`
	DestinationCountries []string `json:"destination_countries"`
	StartDate            string   `json:"start_date"`
	EndDate              string   `json:"end_date"`
}

func NewCreateTripTool(tripSvc *trip.Service, userID uuid.UUID, onCreated func(tripID, title, description string)) *CreateTripTool {
	return &CreateTripTool{tripSvc: tripSvc, userID: userID, onCreated: onCreated}
}

func (t *CreateTripTool) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "create_trip",
		Description: "Create a new trip for the user. Call this when the user wants to start planning a specific trip. Use the conversation context to set a good title and description. Set start_date and end_date whenever the user has given dates you can pin to calendar days, including relative ones such as 'tonight', 'tomorrow' or 'next Friday', which you work out from today's date in your context. start_date is the day the user arrives, however late; end_date is the last day they are there. A start and a length give both: '5 days from March 3' is start_date March 3 and end_date March 7. When the user arrives late in the evening and then has N days, the first of those days is the day after start_date and end_date is the Nth: said on March 3, 'I land tonight around 10pm and have 2 days' is start_date March 3 and end_date March 5. Leave both out when the user has only named a month, a season or a length, such as '4 days in May 2027', 'sometime next spring' or 'a long weekend': no calendar day has been given, so do NOT invent days.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"title": {
					"type": "string",
					"description": "Short trip title, e.g. 'Japan Spring 2026' or 'Weekend in Paris'"
				},
				"description": {
					"type": "string",
					"description": "Brief trip description based on what the user has said"
				},
				"destination_country": {
					"type": "string",
					"description": "ISO 3166-1 alpha-2 country code for the primary destination, e.g. 'JP', 'FR', 'CR'. Set this for single-country trips."
				},
				"destination_countries": {
					"type": "array",
					"items": {"type": "string"},
					"description": "ISO 3166-1 alpha-2 codes for ALL destination countries on multi-country trips, e.g. ['GR','TR'] for a Greece + Turkey trip. Use this in addition to (or instead of) destination_country whenever the trip spans more than one country."
				},
				"start_date": {
					"type": "string",
					"description": "First day of the trip in YYYY-MM-DD format, e.g. '2026-10-05'. Only when the user has given a day you can pin down; a month alone is not a day. Never a guess."
				},
				"end_date": {
					"type": "string",
					"description": "Last day of the trip in YYYY-MM-DD format, e.g. '2026-10-12'. Name the days one by one instead of adding: 5 days from March 3 are March 3, 4, 5, 6 and 7, so March 7; a late-evening arrival on March 3 and then 3 days are March 4, 5 and 6, so March 6. Only when the user has given the day or the length; never a guess."
				}
			},
			"required": ["title"]
		}`),
	}
}

func (t *CreateTripTool) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	var params createTripArgs
	if err := json.Unmarshal(args, &params); err != nil {
		return nil, fmt.Errorf("parse args: %w", err)
	}

	if params.Title == "" {
		return nil, fmt.Errorf("title is required")
	}

	startDate, endDate, problem := parseTripDateArgs(params.StartDate, params.EndDate)
	if problem != nil {
		problem["message"] += " NO TRIP WAS CREATED. Call create_trip again with corrected dates, or without them."
		return json.Marshal(problem)
	}

	created, err := t.tripSvc.Create(ctx, t.userID, params.Title, params.Description, startDate, endDate)
	if err != nil {
		return nil, fmt.Errorf("create trip: %w", err)
	}

	// Set destinations immediately if the AI provided any (avoids async tagger race condition).
	// Multi-country trips populate destination_countries; single-country trips also set the
	// legacy destination_country field via SetDestinations for backward compat (#133).
	countries := params.DestinationCountries
	if len(countries) == 0 && params.DestinationCountry != "" {
		countries = []string{params.DestinationCountry}
	}
	if len(countries) > 0 {
		if err := t.tripSvc.SetDestinations(ctx, t.userID, created.ID, countries); err != nil {
			slog.Warn("failed to set trip destinations on create",
				"trip_id", created.ID,
				"countries", countries,
				"error", err,
			)
		}
	}

	if t.onCreated != nil {
		t.onCreated(created.ID.String(), created.Title, created.Description.String)
	}

	result := map[string]string{
		"trip_id": created.ID.String(),
		"title":   created.Title,
		"status":  "planning",
		"message": "Trip created successfully. You are now in planning mode for this trip.",
	}
	if created.StartDate.Valid {
		result["start_date"] = created.StartDate.Time.Format(dateFormatISO)
		// Said here and not in the prompt: there it led the model to announce a trip it had not created.
		result["message"] += " Tell the user the dates you saved so they can correct them."
	}
	if created.EndDate.Valid {
		result["end_date"] = created.EndDate.Time.Format(dateFormatISO)
	}
	result["trip_days"] = tripCalendar(dateOrNil(created.StartDate), dateOrNil(created.EndDate))
	if !created.StartDate.Valid {
		result["trip_days"] += " If the plan depends on the dates and the user has not given them, ask once, briefly."
	}
	return json.Marshal(result)
}
