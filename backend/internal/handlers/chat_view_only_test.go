package handlers

import (
	"strings"
	"testing"

	"github.com/gallowaysoftware/toqui/backend/internal/trip"

	"github.com/jackc/pgx/v5/pgtype"
)

// A viewer is given no write tools, so their prompt must not tell the model
// to use them, in planning or on an active trip.
func TestBuildTripContext_ViewerIsToldTheyCannotEdit(t *testing.T) {
	for _, status := range []string{"planning", "active"} {
		viewer := buildTripContext(testToday, "Rome", "", "IT", nil, pgtype.Date{}, pgtype.Date{}, status, nil, nil, nil, 1, nil, "", trip.RoleViewer)
		editor := buildTripContext(testToday, "Rome", "", "IT", nil, pgtype.Date{}, pgtype.Date{}, status, nil, nil, nil, 1, nil, "", trip.RoleEditor)

		for _, want := range []string{"VIEW-ONLY ACCESS", "can read the plan but cannot change it", "owner or an editor"} {
			if !strings.Contains(viewer, want) {
				t.Errorf("%s: viewer's context lacks %q", status, want)
			}
		}
		for _, mustNot := range []string{
			"ITINERARY TOOL USAGE", "you MUST create itinerary items",
			"create_itinerary_items", "delete_itinerary_items", "reorder_itinerary_items", "update_trip",
		} {
			if strings.Contains(viewer, mustNot) {
				t.Errorf("%s: viewer's context still says %q", status, mustNot)
			}
		}
		if strings.Contains(editor, "VIEW-ONLY ACCESS") {
			t.Errorf("%s: someone who can edit was told they cannot", status)
		}
		if !strings.Contains(editor, "ITINERARY TOOL USAGE") {
			t.Errorf("%s: someone who can edit lost the tool instructions", status)
		}
	}
}
