package handlers

import (
	"errors"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// The note the booking import leaves at the end of a plan item's description:
// "Booking: Air Canada (confirmation: ABC123)". A stored code can hold a ")"
// of its own, so the note runs to the end of its line.
var confirmationNote = regexp.MustCompile(`(?i)\s*\(confirmation:[^\n]*`)

// Below this a stored "code" is a fragment ("AB", "123") that turns up in
// ordinary text far more often than as itself.
const minRedactedCodeLength = 4

// Every code is looked for in every text of a public, unauthenticated answer,
// and a hit is checked at the code's full length. A trip has tens of
// bookings, and no confirmation code runs to a line of text.
const (
	maxRedactedCodes      = 300
	maxRedactedCodeLength = 64
)

const redactedCode = "•••"

var errTooManyCodes = errors.New("too many confirmation codes to redact")

// redactTransfers leaves of each transfer on a plan only that it is one: where
// it picks up or drops off can be someone's home. booked are the items whose
// booking is a transfer; an item can outlive its booking, and then has the type.
func redactTransfers(items []dbgen.ItineraryItem, booked []uuid.UUID) {
	for i, item := range items {
		if slices.Contains(booked, item.ID) || strings.EqualFold(strings.TrimSpace(item.Type.String), "transfer") {
			items[i].Type = pgtype.Text{String: "transfer", Valid: true}
			items[i].Title = pgtype.Text{String: "Transfer", Valid: true}
			items[i].Description = pgtype.Text{}
		}
	}
}

func isCodeRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// "ABC123" is also written "ABC 123" and "ABC-123", with whatever space or dash.
func isCodeGap(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Pd, r) }

func squeeze(s string) string {
	return strings.Map(func(r rune) rune {
		if isCodeGap(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

func hasDigit(s string) bool  { return strings.IndexFunc(s, unicode.IsDigit) >= 0 }
func hasLetter(s string) bool { return strings.IndexFunc(s, unicode.IsLetter) >= 0 }

// Capitals of a script that has them: every word of one that has none would pass otherwise.
func isCapitals(s string) bool {
	return strings.IndexFunc(s, unicode.IsUpper) >= 0 && strings.IndexFunc(s, unicode.IsLower) < 0
}

// codeUnits picks out of one stored confirmation code the strings to look
// for, squeezed. A parser or a person can store more than the code:
//   - the value as stored;
//   - its one part, when punctuation only surrounds it ("#ABC123");
//   - of a value in several parts ("ABC123 (Air Canada) / XYZ789 (WestJet)"),
//     each part with a digit, or that is one word in capitals;
//   - of several words ("BOOKING REF ABC123"), each that mixes letters and
//     digits; each run of words with a digit ("Confirmation 4002 3835 PIN
//     1234"); and what is left once the words without a digit are taken off
//     both ends ("4002 ABCD 3835").
func codeUnits(stored string) []string {
	units := []string{squeeze(stored)}
	parts := strings.FieldsFunc(stored, func(r rune) bool { return !isCodeRune(r) && !isCodeGap(r) })
	for _, part := range parts {
		words := strings.FieldsFunc(part, isCodeGap)
		if len(parts) == 1 || hasDigit(part) || (len(words) == 1 && isCapitals(part)) {
			units = append(units, squeeze(part))
		}
		// A part of one word is already there if it has a digit.
		if len(words) > 1 {
			for _, word := range words {
				if hasDigit(word) && hasLetter(word) {
					units = append(units, squeeze(word))
				}
			}
			first, last := 0, len(words)
			for first < last && !hasDigit(words[first]) {
				first++
			}
			for last > first && !hasDigit(words[last-1]) {
				last--
			}
			units = append(units, squeeze(strings.Join(words[first:last], "")))
			for at := first; at < last; {
				end := at
				for end < last && hasDigit(words[end]) {
					end++
				}
				units = append(units, squeeze(strings.Join(words[at:end], "")))
				at = end + 1
			}
		}
	}
	return units
}

type knownCode struct {
	squeezed string
	runes    int
	// A code of only letters or only digits reads like a word or a year: it
	// is blanked where it stands alone, not inside a longer word or number.
	standsAlone bool
}

// squeezedText is a text as the codes are looked for in it, with the way
// back to where each of its characters stood.
type squeezedText struct {
	text       string
	offset     []int // of each rune in text
	start, end []int // of the same rune in the original
}

func squeezeText(original string) squeezedText {
	var sq squeezedText
	var text strings.Builder
	for i, r := range original {
		if isCodeGap(r) {
			continue
		}
		size := utf8.RuneLen(r)
		if r == utf8.RuneError {
			_, size = utf8.DecodeRuneInString(original[i:])
		}
		sq.offset = append(sq.offset, text.Len())
		sq.start = append(sq.start, i)
		sq.end = append(sq.end, i+size)
		text.WriteRune(unicode.ToLower(r))
	}
	sq.text = text.String()
	return sq
}

type span struct{ start, end int }

func (c knownCode) find(original string, sq squeezedText, found []span) []span {
	mine := len(found)
	for from := 0; from < len(sq.offset); {
		at := strings.Index(sq.text[sq.offset[from]:], c.squeezed)
		if at < 0 {
			break
		}
		first := sort.SearchInts(sq.offset, sq.offset[from]+at)
		last := first + c.runes - 1
		// One rune on, not past the match: the code may still stand alone starting inside it.
		from = first + 1
		s := span{sq.start[first], sq.end[last]}
		if c.standsAlone {
			before, _ := utf8.DecodeLastRuneInString(original[:s.start])
			after, _ := utf8.DecodeRuneInString(original[s.end:])
			if (s.start > 0 && isCodeRune(before)) || (s.end < len(original) && isCodeRune(after)) {
				continue
			}
		}
		// One code's hits come in order, and a run of them that overlap is one span.
		if n := len(found); n > mine && s.start < found[n-1].end {
			found[n-1].end = s.end
			continue
		}
		found = append(found, s)
	}
	return found
}

// confirmationRedactor returns what makes text fit for a public link: it
// blanks the given confirmation codes wherever they were written, then drops
// the import's confirmation note, which outlives its booking and so may hold
// a code no longer known.
//
// It is a search, with these misses: a code shorter than
// minRedactedCodeLength or longer than maxRedactedCodeLength outside the
// note; one written with other punctuation than it was stored with; a
// letters-only or digits-only code glued to more letters or digits; a
// letters-only code stored beside other words with no punctuation between,
// or in lower case beside other parts; a number stored right beside another
// number or a mixed word; a code with punctuation inside it stored beside
// other words; any code of a booking no longer on the trip, outside the note.
func confirmationRedactor(codes []string) (func(string) string, error) {
	seen := map[string]bool{}
	var known []knownCode
	for _, code := range codes {
		for _, unit := range codeUnits(code) {
			var nLetters, nDigits int
			for _, r := range unit {
				switch {
				case unicode.IsDigit(r):
					nDigits++
				case unicode.IsLetter(r):
					nLetters++
				}
			}
			runes := utf8.RuneCountInString(unit)
			if nLetters+nDigits < minRedactedCodeLength || runes > maxRedactedCodeLength || seen[unit] {
				continue
			}
			seen[unit] = true
			known = append(known, knownCode{
				squeezed:    unit,
				runes:       runes,
				standsAlone: nLetters == 0 || nDigits == 0,
			})
		}
	}
	if len(known) > maxRedactedCodes {
		return nil, errTooManyCodes
	}
	return func(text string) string {
		if len(known) > 0 {
			sq := squeezeText(text)
			var found []span
			for _, code := range known {
				found = code.find(text, sq, found)
			}
			sort.Slice(found, func(i, j int) bool { return found[i].start < found[j].start })
			var out strings.Builder
			copied := 0
			for _, s := range found {
				if s.start >= copied {
					out.WriteString(text[copied:s.start])
					out.WriteString(redactedCode)
				}
				if s.end > copied {
					copied = s.end
				}
			}
			out.WriteString(text[copied:])
			text = out.String()
		}
		return strings.TrimSpace(confirmationNote.ReplaceAllString(text, ""))
	}, nil
}
