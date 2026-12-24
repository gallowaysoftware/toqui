package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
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

func textArg(name string, raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return "", &argProblem{name + " has to be text"}
	}
	return text, nil
}
