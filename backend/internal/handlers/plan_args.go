package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gallowaysoftware/toqui/backend/internal/clock"
)

// argProblem is an argument a plan tool could not use, in words fit for the
// model: it names the argument and what it should hold, and no Go type.
type argProblem struct{ text string }

func (p *argProblem) Error() string { return p.text }

func argsProblem(err error) string {
	var problem *argProblem
	var wrongType *json.UnmarshalTypeError
	switch {
	case errors.As(err, &problem):
		return problem.text
	case errors.As(err, &wrongType) && wrongType.Field != "":
		return fmt.Sprintf("%s holds the wrong kind of value", wrongType.Field)
	default:
		return "the arguments have to be one JSON object"
	}
}

func readPlanArgs(args json.RawMessage) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(args, &fields); err != nil {
		return nil, &argProblem{"the arguments have to be one JSON object"}
	}
	for name, raw := range fields {
		if string(raw) == "null" {
			delete(fields, name)
		}
	}
	return fields, nil
}

// wholeNumber reads a whole number the ways a model writes one: 6, 6.0 or
// "6".
func wholeNumber(raw json.RawMessage) (int, bool) {
	text := strings.TrimSpace(string(raw))
	var quoted string
	if json.Unmarshal(raw, &quoted) == nil {
		text = strings.TrimSpace(quoted)
	}
	if n, err := strconv.Atoi(text); err == nil {
		return n, true
	}
	f, err := strconv.ParseFloat(text, 64)
	// ParseFloat reads hexadecimal too: "0x7p0" is 7 to it.
	if err != nil || strings.ContainsAny(text, "xX") || f != math.Trunc(f) || math.Abs(f) >= 1<<53 {
		return 0, false
	}
	return int(f), true
}

func nullAsAbsent(raw json.RawMessage) json.RawMessage {
	if string(raw) == "null" {
		return nil
	}
	return raw
}

// wholeArg is 0 for an argument that was left out.
func wholeArg(name string, raw json.RawMessage) (int, error) {
	if len(raw) == 0 {
		return 0, nil
	}
	n, ok := wholeNumber(raw)
	if !ok {
		return 0, &argProblem{name + " has to be a whole number, such as 6"}
	}
	return n, nil
}

func listArg(raw json.RawMessage) []json.RawMessage {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	return []json.RawMessage{raw}
}

// wholeListArg takes one number where a list was asked for.
func wholeListArg(name string, raw json.RawMessage) ([]int, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var out []int
	for _, one := range listArg(raw) {
		n, ok := wholeNumber(one)
		if !ok {
			return nil, &argProblem{name + " has to be a list of whole numbers, such as [6, 7]"}
		}
		out = append(out, n)
	}
	return out, nil
}

// refListArg takes one ref where a list was asked for, and a ref of digits
// only that arrived as a number.
func refListArg(name string, raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var out []string
	for _, one := range listArg(raw) {
		var ref string
		if json.Unmarshal(one, &ref) != nil {
			digits := strings.TrimSpace(string(one))
			if _, err := strconv.ParseUint(digits, 10, 64); err != nil {
				return nil, &argProblem{name + ` has to be a list of refs, such as ["3a20af00", "88c9dee7"]`}
			}
			ref = digits
		}
		out = append(out, ref)
	}
	return out, nil
}

// besideArgs reads after and before, of which one entry may have one. ref is
// empty when it has neither.
func besideArgs(of string, after, before json.RawMessage) (ref string, isAfter bool, err error) {
	for _, arg := range []struct {
		name string
		raw  json.RawMessage
	}{{"after", after}, {"before", before}} {
		refs, err := refListArg(arg.name, nullAsAbsent(arg.raw))
		if err != nil || len(refs) > 1 {
			return "", false, &argProblem{fmt.Sprintf(`%s%s has to be the ref of one item, such as "3a20af00"`, arg.name, of)}
		}
		if len(refs) == 0 || strings.TrimSpace(refs[0]) == "" {
			continue
		}
		if ref != "" {
			return "", false, &argProblem{fmt.Sprintf("after and before%s cannot both be given: send the one the traveler said", of)}
		}
		ref, isAfter = refs[0], arg.name == "after"
	}
	return ref, isAfter, nil
}

func textArg(name string, raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return "", &argProblem{name + " has to be text"}
	}
	return text, storable(name, text)
}

// storable refuses the one character a JSON text can hold and Postgres cannot.
func storable(name, text string) error {
	if strings.ContainsRune(text, 0) {
		return &argProblem{name + " has a NUL character in it, which cannot be saved: send it without"}
	}
	return nil
}

// notTooLong refuses a text of more than limit characters.
func notTooLong(name, text string, limit int) error {
	if utf8.RuneCountInString(text) > limit {
		return &argProblem{fmt.Sprintf("%s is longer than %d characters", name, limit)}
	}
	return nil
}

var clockText = regexp.MustCompile(`^([0-9]{1,2})(?::([0-9]{2})(?::00)?)?([ap]m)?$`)

// clockArg reads a clock time the ways a model writes one: 15:00, 9:30, 3pm,
// "3:30 p.m.". of names what it is for, in the refusal. given is false for an
// argument that was left out or is blank, and true with no time for "none".
func clockArg(name, of string, raw json.RawMessage) (at clock.Time, given bool, err error) {
	problem := &argProblem{fmt.Sprintf(`%s%s could not be read as a time (%s): it has to be a 24-hour clock time, such as "15:00", with no date and no zone`, name, of, sanitizeForPrompt(string(raw), 40))}
	text, err := textArg(name, nullAsAbsent(raw))
	if err != nil {
		return clock.Time{}, false, problem
	}
	text = strings.ToLower(strings.Join(strings.Fields(text), ""))
	switch text {
	case "":
		return clock.Time{}, false, nil
	case "none":
		return clock.Time{}, true, nil
	}
	parts := clockText.FindStringSubmatch(strings.NewReplacer("a.m.", "am", "p.m.", "pm").Replace(text))
	// A bare number is not said to be an hour.
	if len(parts) == 0 || (parts[2] == "" && parts[3] == "") {
		return clock.Time{}, false, problem
	}
	hour, _ := strconv.Atoi(parts[1])
	minute, _ := strconv.Atoi(parts[2])
	switch {
	case minute > 59:
		return clock.Time{}, false, problem
	case parts[3] != "":
		if hour < 1 || hour > 12 {
			return clock.Time{}, false, problem
		}
		hour %= 12
		if parts[3] == "pm" {
			hour += 12
		}
	case hour == 24 && minute == 0 && name == "end_time":
	case hour > 23:
		return clock.Time{}, false, problem
	}
	return clock.Of(hour*60 + minute), true, nil
}
