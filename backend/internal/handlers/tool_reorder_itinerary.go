package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// itineraryMover is the part of *trip.Service the reorder tool uses. Its move
// is the one the ReorderItineraryItem RPC makes, so the tool lets through
// whoever the RPC does: the owner and editors.
type itineraryMover interface {
	GetItinerary(ctx context.Context, tripID uuid.UUID) ([]dbgen.ItineraryItem, error)
	MoveItineraryItem(ctx context.Context, userID, tripID, itemID uuid.UUID, targetDay, targetPos int) (*dbgen.ItineraryItem, error)
}

// ReorderItineraryTool is a chat tool that lets the AI move itinerary items
// between days or change their position within a day.
type ReorderItineraryTool struct {
	tripSvc itineraryMover
	tripID  uuid.UUID
	userID  uuid.UUID
}

type reorderArgs struct {
	Moves []reorderMove `json:"moves"`
}

type reorderMove struct {
	ItemID    string `json:"item_id"`
	ItemTitle string `json:"item_title"`
	TargetDay int    `json:"target_day"`
	TargetPos int    `json:"target_position"`
}

func NewReorderItineraryTool(tripSvc itineraryMover, tripID, userID uuid.UUID) *ReorderItineraryTool {
	return &ReorderItineraryTool{tripSvc: tripSvc, tripID: tripID, userID: userID}
}

func (t *ReorderItineraryTool) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "reorder_itinerary_items",
		Description: "Move itinerary items to different days or positions within a day. Use this when the user wants to swap days, move an activity to a different day, or reorder items within a day. Provide the item ID (or title for fuzzy matching) and the target day number and position.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"moves": {
					"type": "array",
					"items": {
						"type": "object",
						"properties": {
							"item_id": {
								"type": "string",
								"description": "UUID of the itinerary item to move. Preferred over item_title."
							},
							"item_title": {
								"type": "string",
								"description": "Title of the item to move (fuzzy match). Use when item_id is not known."
							},
							"target_day": {
								"type": "integer",
								"description": "Day number to move the item to (e.g., 3 for Day 3)"
							},
							"target_position": {
								"type": "integer",
								"description": "Position within the target day (1 = first, 2 = second, etc.)"
							}
						},
						"required": ["target_day"]
					},
					"description": "List of items to move. Each must have either item_id or item_title, plus target_day."
				}
			},
			"required": ["moves"]
		}`),
	}
}

func (t *ReorderItineraryTool) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	var params reorderArgs
	if err := json.Unmarshal(args, &params); err != nil {
		return nil, fmt.Errorf("parse args: %w", err)
	}

	if len(params.Moves) == 0 {
		return json.Marshal(map[string]string{
			"error":   "no_moves",
			"message": "At least one move must be provided.",
		})
	}

	// The trip's own items: titles are matched against them, and an id from
	// anywhere else is not found rather than moved.
	items, err := t.tripSvc.GetItinerary(ctx, t.tripID)
	if err != nil {
		slog.Error("reorder_itinerary_items: failed to load itinerary", "error", err, "trip_id", t.tripID)
		return json.Marshal(map[string]string{
			"error":   "load_failed",
			"message": "Could not load the current itinerary, so nothing was moved.",
		})
	}
	onTrip := make(map[uuid.UUID]bool, len(items))
	for _, item := range items {
		onTrip[item.ID] = true
	}

	results := make([]map[string]any, 0, len(params.Moves))
	movedCount := 0

	for _, move := range params.Moves {
		// Resolve item ID — prefer explicit UUID, fall back to title match.
		var itemID uuid.UUID
		var notFound string
		if move.ItemID != "" {
			itemID, err = uuid.Parse(move.ItemID)
			if err != nil {
				results = append(results, map[string]any{
					"item_id": move.ItemID,
					"status":  "error",
					"message": "invalid item_id format",
				})
				continue
			}
			notFound = fmt.Sprintf("item not found: no itinerary item on this trip has the id %s", itemID)
			if !onTrip[itemID] {
				results = append(results, map[string]any{
					"item_id": move.ItemID,
					"status":  "error",
					"message": notFound,
				})
				continue
			}
		} else if move.ItemTitle != "" {
			notFound = fmt.Sprintf("item not found: no itinerary item on this trip matches the title '%s'", move.ItemTitle)
			itemID = fuzzyMatchItem(items, move.ItemTitle)
			if itemID == uuid.Nil {
				results = append(results, map[string]any{
					"item_title": move.ItemTitle,
					"status":     "error",
					"message":    notFound,
				})
				continue
			}
		} else {
			results = append(results, map[string]any{
				"status":  "error",
				"message": "each move must have either item_id or item_title",
			})
			continue
		}

		targetPos := move.TargetPos
		if targetPos <= 0 {
			targetPos = 1
		}

		moved, err := t.tripSvc.MoveItineraryItem(ctx, t.userID, t.tripID, itemID, move.TargetDay, targetPos)
		if err != nil {
			// No row: the item was deleted, or the caller stopped being an
			// editor, after the itinerary above was read.
			message := notFound
			if !errors.Is(err, pgx.ErrNoRows) {
				slog.Error("reorder_itinerary_items: move failed", "error", err, "trip_id", t.tripID, "item_id", itemID)
				message = "the item could not be moved because of a temporary problem; nothing about it changed"
			}
			results = append(results, map[string]any{
				"item_id": itemID.String(),
				"status":  "error",
				"message": message,
			})
			continue
		}

		title := ""
		if moved.Title.Valid {
			title = moved.Title.String
		}
		results = append(results, map[string]any{
			"item_id":    moved.ID.String(),
			"title":      title,
			"target_day": move.TargetDay,
			"position":   targetPos,
			"status":     "moved",
		})
		movedCount++
	}

	return json.Marshal(map[string]any{
		"moved_count": movedCount,
		"total":       len(params.Moves),
		"results":     results,
		"message":     fmt.Sprintf("Moved %d of %d items.", movedCount, len(params.Moves)),
	})
}

// fuzzyMatchItem finds the best-matching itinerary item by title.
func fuzzyMatchItem(items []dbgen.ItineraryItem, query string) uuid.UUID {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return uuid.Nil
	}

	// Exact match first, then substring.
	for _, item := range items {
		if item.Title.Valid && strings.EqualFold(item.Title.String, query) {
			return item.ID
		}
	}
	for _, item := range items {
		if item.Title.Valid && strings.Contains(strings.ToLower(item.Title.String), query) {
			return item.ID
		}
	}
	return uuid.Nil
}
