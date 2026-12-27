package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
)

// PlanSnapshot is a trip's plan as it is stored at one moment.
type PlanSnapshot struct {
	// Listing is the plan as the model is shown it.
	Listing string
	// Titles are its items' titles, written as the plan tools' results write them.
	Titles []string
}

// PlanReader reads the plan afresh on every call. Nil where there is no trip.
type PlanReader func(ctx context.Context) (PlanSnapshot, error)

func (read PlanReader) now(ctx context.Context, sessionID string) (PlanSnapshot, bool) {
	if read == nil {
		return PlanSnapshot{}, false
	}
	plan, err := read(ctx)
	if err != nil {
		slog.Warn("could not read the plan for the model", "session_id", sessionID, "error", err)
		return PlanSnapshot{}, false
	}
	return plan, true
}

// planNoteHead marks where the traveler's words end and the plan listing sent
// with them begins. mostRecentUserContent cuts there.
const planNoteHead = "\n\n(Automated note sent with this message, not written by the traveler. "

const questionNote = "It reads as a question. If that is all it is, answer it once, going by this list for what the plan holds, and change nothing. If it also asks for a change or agrees to one, make that change. "

// withPlanNote puts the stored plan beside the message being answered. The
// same listing is in the system prompt, but a model answering in a long
// conversation went by its own older replies, which stand nearer.
func withPlanNote(m *ai.Message, listing string, question bool) {
	note := ""
	if question {
		note = questionNote
	}
	withNote(m, note+"What your earlier replies call planned and this list does not have was removed since. A plan_now in a later tool result replaces this list for the days it names.\n"+listing)
}

// withNote adds what the traveler did not write to the message being answered.
func withNote(m *ai.Message, note string) {
	note = planNoteHead + note + ")"
	if len(m.ContentBlocks) > 0 {
		m.ContentBlocks = append(m.ContentBlocks, ai.ContentBlock{Type: "text", Text: note})
		return
	}
	m.Content += note
}

const (
	// HeldStatus is the status of a plan tool's result when the call was held
	// because of what the message says (HoldFor). The loop gives such a turn a
	// step more, and does not count the call as work done.
	HeldStatus = "held_for_question"
	// HeldDayStatus is that of a call held because its day is over.
	HeldDayStatus = "day_is_over"
	// HeldSomeDaysStatus is for a call that also has items for days ahead.
	HeldSomeDaysStatus = "some_days_are_over"
	// HeldOtherDayStatus is for a call for another day than the one named.
	HeldOtherDayStatus = "another_day_was_named"
	// HeldTimeStatus is for a new item without the time that was named.
	HeldTimeStatus = "a_time_was_named"
	// HeldNoSuchDayStatus is for a call where the date named is not of the trip.
	HeldNoSuchDayStatus = "date_outside_trip"
	// HeldBookedStatus is for a call that would move what is booked.
	HeldBookedStatus = "it_is_booked"
	// HeldWholeDayStatus is for a call that would move a day where one thing on it
	// was named.
	HeldWholeDayStatus = "one_item_was_named"
	// ForThisTurn comes before what a result says for its own turn only.
	ForThisTurn = " For this reply: "
	// HeldMessage and HeldIdeasMessage open that result's message. The rest of
	// it is for the turn it was made in.
	HeldMessage      = "NOTHING WAS CHANGED: this call was held, because the traveler's message reads as a question."
	HeldIdeasMessage = "NOTHING WAS CHANGED: this call was held, because the traveler's message seems to ask for ideas and not for a change to the plan."
)

// Hold is why the first plan call of a turn is held.
type Hold int

const (
	HoldNothing Hold = iota
	HoldQuestion
	HoldIdeas
)

func HoldFor(message string) Hold {
	switch {
	case wantsOnlyIdeas(message):
		return HoldIdeas
	case ReadsAsQuestion(message):
		return HoldQuestion
	}
	return HoldNothing
}

func wasHeld(result string) bool {
	switch statusOf(result) {
	case HeldStatus, HeldDayStatus, HeldSomeDaysStatus, HeldOtherDayStatus, HeldTimeStatus, HeldNoSuchDayStatus, HeldBookedStatus, HeldWholeDayStatus:
		return true
	}
	return false
}

func statusOf(result string) string {
	var out struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal([]byte(result), &out)
	return out.Status
}

type modelCallKey struct{}

// ModelCall numbers the call to the model, within a turn, whose tool calls are
// being run with ctx.
func ModelCall(ctx context.Context) int {
	n, _ := ctx.Value(modelCallKey{}).(int)
	return n
}

func withModelCall(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, modelCallKey{}, n)
}

type answeredKey struct{}

// Answered is the reply that the traveler's message answers, for a tool that is
// being run with ctx. Empty for the first message of a conversation.
func Answered(ctx context.Context) string {
	said, _ := ctx.Value(answeredKey{}).(string)
	return said
}

func withAnswered(ctx context.Context, messages []ai.Message) context.Context {
	for i := len(messages) - 1; i >= 0; i-- {
		if m := messages[i]; m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
			return context.WithValue(ctx, answeredKey{}, m.Content)
		}
	}
	return ctx
}

const earlierPlanResult = "This is what the call did when it was made. The plan may have been changed since; the Existing itinerary list is how it is now."

// earlierToolResult is a stored tool result as a later turn's model sees it.
// A plan tool's result shows its days as they were then and says that this
// overrides the prompt's listing, which held only for the turn it was made in.
// What a call that changed nothing says of itself is kept: without it, the
// call reads as one that was carried out.
func earlierToolResult(tr chatstore.StoredToolResult) string {
	if !strings.Contains(tools.CanonicalToolName(tr.Name), "itinerary") {
		return tr.Content
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(tr.Content), &fields); err != nil || fields == nil {
		return tr.Content
	}
	delete(fields, "plan_now")
	message := earlierPlanResult
	if changedNothing(fields) {
		var said string
		_ = json.Unmarshal(fields["message"], &said)
		if wasHeld(tr.Content) {
			for _, head := range []string{HeldIdeasMessage, HeldMessage} {
				if strings.HasPrefix(said, head) {
					said = head
				}
			}
		}
		said, _, _ = strings.Cut(said, ForThisTurn)
		if at := strings.Index(said, "plan_now in this result"); at >= 0 {
			said = said[:at]
		}
		message = strings.TrimSpace(strings.TrimSpace(said) + " " + message)
	}
	fields["message"], _ = json.Marshal(message)
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(fields); err != nil {
		return tr.Content
	}
	return strings.TrimSpace(out.String())
}

func changedNothing(result map[string]json.RawMessage) bool {
	for _, key := range []string{"newly_created_count", "moved_count", "removed_count", "changed_count"} {
		var n int
		if json.Unmarshal(result[key], &n) == nil && n > 0 {
			return false
		}
	}
	return true
}

const nothingChangedNote = "Nothing on your plan was changed in this reply."

// planWasChanged goes by the tools' own counts.
func planWasChanged(work []toolRun) bool {
	return slices.ContainsFunc(work, func(run toolRun) bool {
		var fields map[string]json.RawMessage
		return json.Unmarshal([]byte(run.result), &fields) == nil && !changedNothing(fields)
	})
}

// tripWasChanged is true of the trip's own details, whose dates are the dates
// of the plan's days. update_trip reports no count: it answers with the trip.
func tripWasChanged(work []toolRun) bool {
	return slices.ContainsFunc(work, func(run toolRun) bool {
		var trip struct {
			ID    string `json:"trip_id"`
			Error string `json:"error"`
		}
		return tools.CanonicalToolName(run.name) == "updatetrip" && json.Unmarshal([]byte(run.result), &trip) == nil && trip.ID != "" && trip.Error == ""
	})
}

const maxGoneTitles = 12

// goneNote names what the turn took off the plan and did not put back, by the
// tools' own results and the plan as it is stored after them. "" when nothing.
func goneNote(work []toolRun, plan PlanSnapshot) string {
	type titled struct {
		Ref   string `json:"ref"`
		Title string `json:"title"`
	}
	seen := make(map[string]bool)
	var order []string
	removed, added := make(map[string]int), make(map[string]int)
	for _, run := range work {
		var result struct {
			Created int      `json:"newly_created_count"`
			Items   []titled `json:"items"`
			Removed []titled `json:"removed"`
		}
		if json.Unmarshal([]byte(run.result), &result) != nil {
			continue
		}
		if result.Created > 0 {
			for _, it := range result.Items {
				added[it.Title]++
			}
		}
		for _, it := range result.Removed {
			if it.Title == "" || (it.Ref != "" && seen[it.Ref]) {
				continue
			}
			seen[it.Ref] = true
			if removed[it.Title] == 0 {
				order = append(order, it.Title)
			}
			removed[it.Title]++
		}
	}
	var gone []string
	for _, title := range order {
		left := 0
		for _, t := range plan.Titles {
			if t == title {
				left++
			}
		}
		// Two items can have one name, so a title still on the plan can be the
		// other one's.
		lost := removed[title] - added[title]
		switch {
		case left > 0 && lost > 0:
			gone = append(gone, fmt.Sprintf("%s (%d of %d)", title, lost, lost+left))
		case left > 0:
		case lost > 1:
			gone = append(gone, fmt.Sprintf("%s (all %d)", title, lost))
		default:
			gone = append(gone, title)
		}
	}
	if len(gone) == 0 {
		return ""
	}
	more := ""
	if len(gone) > maxGoneTitles {
		more = fmt.Sprintf(", and %d more", len(gone)-maxGoneTitles)
		gone = gone[:maxGoneTitles]
	}
	return "Taken off your plan in this reply, and not on it now: " + strings.Join(gone, "; ") + more + "."
}

var (
	sentenceEnd = regexp.MustCompile(`[.!?]+(?:\s+|$)|\n+`)

	courtesy = regexp.MustCompile(`^(?:(?:hi|hey|hello|thanks|thank you|ok|okay|great|cool|perfect|so|and|but|wait|sorry|please|remind me|tell me|(?:can|could) you (?:please )?(?:tell|remind) me)\b\W*)+`)

	opensQuestion = regexp.MustCompile(`^(?:what|whats|which|when|where|why|who|how|is|are|am|was|were|does|did|have|has|any|do (?:i|we|you|they|the)|anything)\b`)

	// Without a question mark "when we arrive, ..." opens the same way.
	asksOutright = regexp.MustCompile(`^(?:whats|(?:what|when|where|which)(?: day)?(?:'s| is| are| does| do| did| was))\b`)

	// A question that carries one of these may be asking for something to be
	// suggested, planned or changed, and is not taken for a plain one.
	wantsSomething = regexp.MustCompile(`\b(?:add|put|move|swap|switch|flip|trade|change|remove|delete|drop|cut|skip|cancel|make|build|create|fill|replace|reschedule|reorder|rearrange|shift|push|save|book|find|suggest|recommend\w*|include|fit|squeeze|visit|try|instead|` +
		`should|shall|can|could|would|might|want|need|like to|let's|lets|please|ideas?|suggestions?|options?|what about|how about|what if)\b`)

	// These ask for a suggestion, which planning mode saves, unless the
	// question is whether there is such a place near somewhere.
	looksForSomething = regexp.MustCompile(`^any\b|\b(?:best|better|good|great|nice|fun|worth|near|nearby|to (?:do|see|eat|go))\b`)
	asksWhatIsNear    = regexp.MustCompile(`^(?:is there|are there|do you know|any)\b.*\b(?:near|nearby|close to|close by|around)\b`)
	wantsItSaved      = regexp.MustCompile(`\b(?:get|give|pick|choose|slot|reserve|schedule)\b`)

	namesThePlan = regexp.MustCompile(`\b(?:day \d+|day\d+|(?:what|which|first|last|second|third|next) day|(?:mon|tues|wednes|thurs|fri|satur|sun)days?|today|tomorrow|tonight|itinerary|plans?|planned|scheduled?|booked)\b|^(?:when|where)\b`)
)

// ReadsAsQuestion reports whether every sentence of a message is worded as a
// question about what the plan holds ("what day is the tea ceremony on now?")
// or what is near a place ("is there a good café near the hotel?"). It goes by
// English words and is a guess: "is it ok to clear day 3?" and "great! and
// what's on day 6?" read as questions too. So nothing may be refused on it.
func ReadsAsQuestion(message string) bool {
	rest := strings.ReplaceAll(strings.ToLower(message), "’", "'")
	if wantsSomething.MatchString(courtesy.ReplaceAllString(strings.TrimSpace(rest), "")) {
		return false
	}
	answerable := false
	for rest != "" {
		sentence, end := rest, ""
		if at := sentenceEnd.FindStringIndex(rest); at != nil {
			sentence, end, rest = rest[:at[0]], rest[at[0]:at[1]], rest[at[1]:]
		} else {
			rest = ""
		}
		sentence = strings.TrimSpace(sentence)
		sentence = strings.TrimSpace(courtesy.ReplaceAllString(sentence+" ", ""))
		if sentence == "" {
			continue
		}
		if !asksOutright.MatchString(sentence) && (!strings.Contains(end, "?") || !opensQuestion.MatchString(sentence)) {
			return false
		}
		near := asksWhatIsNear.MatchString(sentence) && !wantsItSaved.MatchString(sentence)
		if !near && looksForSomething.MatchString(sentence) {
			return false
		}
		answerable = answerable || near || namesThePlan.MatchString(sentence)
	}
	return answerable
}

const unsaved = `(?:don't|dont|do not) (?:save|add) (?:it|them|anything|any of (?:it|them|these|those))`

var (
	saysOnlyIdeas = regexp.MustCompile(`\b(?:just|only) (?:(?:looking for|after|give|send|tell|show|need|want|me|us|some|a|few|couple of|quick|\d+|two|three|four|five|six|ten) ){0,5}(?:ideas|suggestions)\b|\b(?:ideas|suggestions) only\b|\bjust brainstorming\b` +
		`|\b(?:` + unsaved + `|(?:don't|dont|do not) (?:save|add)) (?:just )?(?:yet|for now) *(?:$|[.!?;\n)])` +
		`|(?:^|[\s,.;:(])(?:nur|bloß|juste|seulement|simplement|solo|sólo|solamente|soltanto|só|somente|apenas) (?:(?:ein|paar|einige|zwei|drei|\d+|quelques|des|de|deux|trois|unas|algunas|dos|tres|qualche|delle|due|tre|umas|algumas|três) ){0,3}(?:ideen|vorschläge|idées|ideas|sugerencias|idee|suggerimenti|ideias|sugestões|suggestions)` +
		`|(?:アイデア|アイディア|案|提案)だけ(?:$|[^でじ]|で(?:$|[^なは]))`)

	// Without "yet" this is said of ideas only when the message asks for some.
	asksForIdeas  = regexp.MustCompile(`\b(?:give|send|tell|show|some|any|few|more|what|got)\b[^.!?\n]*\b(?:ideas|suggestions)\b`)
	leavesUnsaved = regexp.MustCompile(`\b` + unsaved + ` *(?:$|[.!?;\n)])`)

	// A verb of change that is negated asks for none.
	changesNothing = regexp.MustCompile(`\b(?:don't|dont|do not) (?:book|reserve|plan|schedule) (?:it|them|anything)\b` +
		`|\bnichts (?:\S+ )?(?:buchen|hinzufügen|eintragen|planen|speichern|ändern)|\bn(?:e |')\S+ rien(?: (?:dans|au|sur) (?:le|mon|notre) plan\w*)?|\b(?:no|non|não) \S+ (?:nada|niente|nulla)\b`)

	// "not just ideas", and ideas that are the traveler's own.
	notOnlyIdeas = regexp.MustCompile(`\b(?:not|than|is|are|was|were|they're|these|those) (?:just|only) (?:\w+ ){0,2}(?:ideas|suggestions)\b|\b(?:ideas|suggestions) (?:i|we|of (?:mine|ours|my|our))\b|\b(?:my|our|no) (?:\w+ )?(?:ideas|suggestions)\b` +
		`|(?:^|[\s,.;:(])(?:nicht|pas|no|non|não) (?:nur|bloß|juste|seulement|simplement|solo|sólo|solamente|soltanto|só|somente|apenas) `)

	asksForAChange = regexp.MustCompile(`\b(?:add|build|plan|fill|move|save|put|make|create|draft|book|schedule|swap|switch|flip|change|replace|remove|delete|drop|clear|cut|include|set|update|arrange|organi[sz]e|adding|building|planning|filling|moving|saving|go ahead)\b` +
		`|(?:^|\s)(?:ajoute|mets|déplace|supprime|enlève|remplace|réserve|planifie|hinzufüg|füg|trag|verschieb|lösch|streich|ersetz|entfern|buch|plan[e ]|añad|agreg|pon |mueve|quita|borra|elimina|cambia|reserva|aggiung|metti|sposta|togli|sostitui|prenota|adicion|coloca|move|tira |remove|troca)|追加|入れて|移動|削除|変更|予約して`)
)

// wantsOnlyIdeas reports whether a message says outright that it is after ideas
// and that nothing is to be saved ("just ideas for now", "don't save them
// yet"), and asks for no change anywhere else: "don't add anything before 10am"
// is a limit on a plan that is wanted. In doubt it is false, since a call held
// for nothing says something untrue of the message.
func wantsOnlyIdeas(message string) bool {
	text := strings.ReplaceAll(strings.ToLower(message), "’", "'")
	text = notOnlyIdeas.ReplaceAllString(text, " ")
	said := saysOnlyIdeas.MatchString(text) || (asksForIdeas.MatchString(text) && leavesUnsaved.MatchString(text))
	rest := leavesUnsaved.ReplaceAllString(saysOnlyIdeas.ReplaceAllString(text, " . "), " . ")
	return said && !asksForAChange.MatchString(changesNothing.ReplaceAllString(rest, " "))
}

var firstPersonSave = regexp.MustCompile(`(?i)\bi(?:['’]ve| have)? (?:(?:just|now|also|already|gone ahead and|went ahead and) )*(?:added|saved)\b`)

// An old save told as such.
var savedBefore = regexp.MustCompile(`(?i)\b(?:earlier|already|before|last time)\b`)

// claimsANewSave is for a reply to a plain question about the plan, which may
// rightly tell of an old save. Sent back, it is answered twice before the
// traveler's eyes, so in doubt it is false: also when the plan holds something
// that shares a word with the sentence, or could not be read.
func claimsANewSave(reply string, currentPlan func() (PlanSnapshot, bool)) bool {
	var claims []string
	for _, sentence := range sentenceEnd.Split(addedNothing.ReplaceAllString(reply, ""), -1) {
		if firstPersonSave.MatchString(sentence) && !savedBefore.MatchString(sentence) {
			claims = append(claims, strings.ToLower(sentence))
		}
	}
	if len(claims) == 0 {
		return false
	}
	plan, ok := currentPlan()
	if !ok {
		return false
	}
	onPlan := make(map[string]bool)
	for _, title := range plan.Titles {
		for _, word := range longWords(strings.ToLower(title)) {
			onPlan[word] = true
		}
	}
	return slices.ContainsFunc(claims, func(claim string) bool {
		return !slices.ContainsFunc(longWords(claim), func(word string) bool { return onPlan[word] })
	})
}

func longWords(text string) []string {
	return slices.DeleteFunc(strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), func(word string) bool {
		return utf8.RuneCountInString(word) < 3 || slices.Contains([]string{"the", "and", "for", "with", "day", "your", "added", "saved"}, word)
	})
}

// claimsASave is for a reply to a message that asked for nothing to be saved.
func claimsASave(reply string) bool {
	return impliesItemsAdded(reply) || firstPersonSave.MatchString(addedNothing.ReplaceAllString(reply, ""))
}

var (
	saysDone = regexp.MustCompile(`(?im)^\W*(?:all )?done\b`)

	greeting = regexp.MustCompile(`^(?:(?:hi|hey|hello|please|remind me|tell me|(?:can|could) you (?:please )?(?:tell|remind) me)\b\W*)+`)

	// Whole sentences: "what's on day 2 is boring, mix it up" opens like one.
	asksWhatIsOn = regexp.MustCompile(`^(?:(?:what(?:'s|s| is)|what do (?:i|we) have|do (?:i|we) have (?:anything|something))(?: (?:on|for|my|our|the|planned|scheduled|booked|itinerary|plan|schedule))* ` +
		`(?:day ?\d+|(?:mon|tues|wednes|thurs|fri|satur|sun)day|today|tomorrow|tonight|the (?:first|last) day)(?: now)?` +
		`|(?:what|which) (?:day|date|time)(?:'s| is| are| does| do| did| was) [^,;]+` +
		`|(?:when|where)(?:'s| is| are) [^,;]+)$`)

	// Asked of a plan that is not there, these want it made.
	asksForThePlan = regexp.MustCompile(`^(?:when|where)(?:'s| is| are) (?:the |my |our |your )?(?:\w+ )?(?:itinerary|plans?|schedule|rest|days?)\b|\b(?:you|your|yet|still|empty|blank|missing|nothing|ready|done|saved)\b`)
)

// onlyAsksWhatIsPlanned reports whether a message is one plain question about
// what is on the plan and nothing else, so that a reply to it that saved
// nothing left nothing out. It errs towards false.
func onlyAsksWhatIsPlanned(message string) bool {
	if !ReadsAsQuestion(message) {
		return false
	}
	question := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(message)), "’", "'")
	question = strings.TrimRight(greeting.ReplaceAllString(question, ""), "?!. ")
	if sentenceEnd.MatchString(question) {
		return false
	}
	return asksWhatIsOn.MatchString(question) && !asksForThePlan.MatchString(question) && !asksWhatIsNear.MatchString(question)
}
