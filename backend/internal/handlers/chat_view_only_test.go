package handlers

import (
	"strings"
	"testing"

	"github.com/gallowaysoftware/toqui/backend/internal/trip"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// A viewer is given no write tools, so their prompt must not tell the model
// to use them, in planning or on an active trip.
func TestBuildTripContext_ViewerIsToldTheyCannotEdit(t *testing.T) {
	for _, status := range []string{"planning", "active"} {
		plan := kyoto()
		viewer := buildTripContext(testToday, "Rome", "", "IT", nil, pgtype.Date{}, pgtype.Date{}, status, nil, plan, nil, 1, nil, "", trip.RoleViewer, uuid.Nil)
		editor := buildTripContext(testToday, "Rome", "", "IT", nil, pgtype.Date{}, pgtype.Date{}, status, nil, plan, nil, 1, nil, "", trip.RoleEditor, uuid.Nil)
		owner := buildTripContext(testToday, "Rome", "", "IT", nil, pgtype.Date{}, pgtype.Date{}, status, nil, plan, nil, 1, nil, "", trip.RoleOwner, uuid.Nil)

		for _, want := range []string{"VIEW-ONLY ACCESS", "can read the plan but cannot change it", "owner or an editor"} {
			if !strings.Contains(viewer, want) {
				t.Errorf("%s: viewer's context lacks %q", status, want)
			}
		}
		for _, mustNot := range []string{
			"ITINERARY TOOL USAGE", "you MUST create itinerary items",
			"create_itinerary_items", "delete_itinerary_items", "move_itinerary_items", "edit_itinerary_items", "update_trip",
			"CHANGING WHAT IS ON THE PLAN", "plan_now", "[04fa2fc7]", "its ref",
		} {
			if strings.Contains(viewer, mustNot) {
				t.Errorf("%s: viewer's context still says %q", status, mustNot)
			}
		}
		for _, want := range []string{"    1. Hike: Kurama to Kibune\n", planCurrent} {
			if !strings.Contains(viewer, want) {
				t.Errorf("%s: viewer's context lacks %q", status, want)
			}
		}
		for who, context := range map[string]string{"editor": editor, "owner": owner} {
			for _, want := range []string{
				"    1. [04fa2fc7] Hike: Kurama to Kibune\n", planCurrent, "CHANGING WHAT IS ON THE PLAN",
				"delete_itinerary_items", "move_itinerary_items", "edit_itinerary_items", "plan_now",
				"every item in the existing itinerary above starts with its ref",
				"never show a ref to the traveler",
			} {
				if !strings.Contains(context, want) {
					t.Errorf("%s: the %s's context lacks %q", status, who, want)
				}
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

func TestBuildTripContext_OnAnActiveTripMovingIsSomethingToBeAskedFor(t *testing.T) {
	active := buildTripContext(testToday, "Rome", "", "IT", nil, pgtype.Date{}, pgtype.Date{}, "active", nil, kyoto(), nil, 1, nil, "", trip.RoleOwner, uuid.Nil)
	for _, want := range []string{
		"Only call create_itinerary_items, delete_itinerary_items, move_itinerary_items or edit_itinerary_items when the user EXPLICITLY asks to add, remove, move, swap, reorder or change something",
		`"move the hike to day 7"`, `"swap day 2 and day 7"`,
	} {
		if !strings.Contains(active, want) {
			t.Errorf("the context of an active trip lacks %q", want)
		}
	}
}

// With nothing on the plan there is no listing above for refs to be in.
func TestBuildTripContext_AnEmptyPlanIsNotSaidToBeListed(t *testing.T) {
	empty := buildTripContext(testToday, "Rome", "", "IT", nil, pgtype.Date{}, pgtype.Date{}, "planning", nil, nil, nil, 1, nil, "", trip.RoleOwner, uuid.Nil)
	if strings.Contains(empty, "existing itinerary above") || strings.Contains(empty, "Existing itinerary (") {
		t.Errorf("the context of an empty plan points at a listing it does not have")
	}
	for _, want := range []string{"CHANGING WHAT IS ON THE PLAN: nothing is on the plan yet.", "Every item you add gets a ref", "move_itinerary_items", "delete_itinerary_items"} {
		if !strings.Contains(empty, want) {
			t.Errorf("the context of an empty plan lacks %q", want)
		}
	}
}
