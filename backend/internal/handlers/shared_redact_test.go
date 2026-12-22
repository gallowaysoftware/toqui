package handlers

import (
	"fmt"
	"strings"
	"testing"
)

func TestConfirmationRedactor(t *testing.T) {
	for _, tc := range []struct {
		name  string
		codes []string
		in    string
		want  string
	}{
		{"the import's note goes, its provider stays", []string{"2EXA24"}, "Booking: Air Canada (confirmation: 2EXA24)", "Booking: Air Canada"},
		{"the note goes when its booking is no longer known", nil, "Booking: Aeromexico (confirmation: FADBYW)", "Booking: Aeromexico"},
		{"the note goes whole when the code holds a bracket", nil, "Booking: Expedia (confirmation: ABC123 (Air Canada) / XYZ789 (WestJet))", "Booking: Expedia"},
		{"and when the bracket splits the code", []string{"AB)C123"}, "Booking: X (confirmation: AB)C123)", "Booking: X"},
		{"only the note's own line goes", nil, "Booking: Hyatt (confirmation: 4002) late\nAsk for a cot", "Booking: Hyatt\nAsk for a cot"},
		{"the note is found in any letter case", nil, "Hyatt (Confirmation: 4002)", "Hyatt"},

		{"a known code is blanked wherever it was written", []string{"2EXA24"}, "Show 2EXA24 at the desk", "Show ••• at the desk"},
		{"in any letter case", []string{"2EXA24"}, "ref 2exa24", "ref •••"},
		{"written with spaces or dashes it was stored without", []string{"40023835", "2EXA24"}, "Hyatt 4002 3835, AC 2EXA-24", "Hyatt •••, AC •••"},
		{"stored with spaces or dashes it is written without", []string{"ABC 123", "123-456-789"}, "ABC123 and 123456789", "••• and •••"},
		{"whatever the space or dash", []string{"ABC123"}, "ABC\u00a0123, ABC\u2013123, ABC\u2011123", "•••, •••, •••"},
		{"stored with spaces around it", []string{" 40023835 "}, "Hyatt 40023835", "Hyatt •••"},
		{"a mixed code is blanked inside a longer string too", []string{"2EXA24"}, "ref:AC2EXA24X", "ref:AC•••X"},
		{"two codes that start alike leave one blank", []string{"2EXA24", "2EXA24LONG7"}, "code 2EXA24LONG7", "code •••"},
		{"in whichever order they are known", []string{"2EXA24LONG7", "2EXA24"}, "code 2EXA24LONG7 end", "code ••• end"},
		{"a code inside another's match adds nothing", []string{"XABC1Y", "ABC1"}, "ref XABC1Y end", "ref ••• end"},
		{"a code that overlaps itself leaves no tail", []string{"A1A1"}, "x A1A1A1 y", "x ••• y"},
		{"codes that overlap leave one blank over both", []string{"AB12CD", "CD34EF"}, "ref AB12CD34EF end", "ref ••• end"},
		{"a code is text, not a pattern", []string{"A1.B+C"}, "A1.B+C and A1xB+C", "••• and A1xB+C"},
		{"a non-Latin code is matched by character", []string{"ЖК12Щ4"}, "код жк12щ4", "код •••"},
		{"text that is not valid UTF-8 keeps its bytes around the blank", []string{"2EXA24"}, "a\xffb 2EXA24 \xfe", "a\xffb ••• \xfe"},
		{"and a blank ends where a broken byte in the code does", []string{"AB12\xff"}, "AB12\xff tail", "••• tail"},

		{"each code of a value that holds several", []string{"ABC123 (Air Canada) / XYZ789 (WestJet)"}, "XYZ789 on WestJet, ABC123 on Air Canada", "••• on WestJet, ••• on Air Canada"},
		{"a one-word part in capitals is a code, a name is not", []string{"FADBYW / Aeromexico"}, "Aeromexico FADBYW", "Aeromexico •••"},
		{"a spaced or dashed code keeps whole beside a name", []string{"123-456-789 (Hilton)", "1234 5678 (Marriott)"}, "Hilton 123-456-789 or 123456789; Marriott 12345678", "Hilton ••• or •••; Marriott •••"},
		{"a code after a label is found by itself", []string{"Confirmation # 4002-3835", "BOOKING REF ABC123"}, "Hyatt 40023835, ref ABC123", "Hyatt •••, ref •••"},
		{"a number after a label or a name is found by itself", []string{"Hilton 40023835", "BOOKING REF 5512-7781", "Hyatt Regency / Conf 88213 now"}, "show 40023835, 55127781 and 88213", "show •••, ••• and •••"},
		{"two codes with a word between are each found", []string{"ABC123 and DEF456"}, "ref DEF456, then ABC123", "ref •••, then •••"},
		{"each number among words is found by itself", []string{"Confirmation 4002 3835 PIN code 1234", "Expedia 7391234567890 Hotel 55127781"}, "conf 40023835, pin 1234; 7391234567890 / 55127781", "conf •••, pin •••; ••• / •••"},
		{"a grouped code with a letters-only group keeps whole", []string{"ref 4002 ABCD 3835 ok"}, "show 4002-ABCD-3835", "show •••"},
		{"a part with a digit is a code, in one word or lower case or after a label", []string{"40023835 (Hilton)", "Conf# 88213", "abc123 (Air Canada)"}, "show 40023835, 88213 and ABC123 on Air Canada", "show •••, ••• and ••• on Air Canada"},
		{"a dashed code beside a name is found whole", []string{"AB-1234-CD (Hilton)"}, "show AB-1234-CD", "show •••"},
		{"a mixed word beside a number is found by itself", []string{"ABC123 40023835"}, "ref ABC123 end", "ref ••• end"},
		{"the label's own words are not codes", []string{"BOOKING REF ABC123"}, "Booking: Air Canada, ref desk", "Booking: Air Canada, ref desk"},
		{"the numbers either side of a letters-only piece are", []string{"MX-2027-CUN-0312"}, "Mexico 2027, meet 0312", "Mexico •••, meet •••"},
		{"the pieces of one dashed code are not codes", []string{"TOUR-2027-0312", "RES-HOTEL-88213"}, "Walking tour in 2027, meet 0312 at the hotel", "Walking tour in 2027, meet 0312 at the hotel"},
		{"a name in capitals of several words is not a code", []string{"ABC123 (AIR CANADA)"}, "Flight to Canada with Air Canada", "Flight to Canada with Air Canada"},
		{"a word of a script without capitals is not a code", []string{"מלון / 12345"}, "מלון טוב", "מלון טוב"},
		{"punctuation around a lone code is not part of it", []string{"(kxqwjm)", "#40023835."}, "PNR KXQWJM, Hyatt 4002 3835", "PNR •••, Hyatt •••"},
		{"a code with punctuation of its own is blanked as stored, and its numbered part", []string{"HX/77-21"}, "ref HX/7721 or 7721, not HX", "ref ••• or •••, not HX"},

		{"a code that is a word is blanked only where it stands alone", []string{"RATE"}, "Separate rooms; corporate rate", "Separate rooms; corporate •••"},
		{"a code that is a number likewise", []string{"2027"}, "Summer 2027, ref 20270320", "Summer •••, ref 20270320"},
		{"a word-like code after a rejected overlap is still found", []string{"ABAB"}, "XAB ABAB", "XAB •••"},
		{"a shorter code is found where the longer one it starts did not stand alone", []string{"ABCD", "ABCDEFGH"}, "ABCD EFGHX", "••• EFGHX"},
		{"a word-like non-Latin code keeps to whole words", []string{"окно"}, "окно у окна, заокно", "••• у окна, заокно"},
		{"punctuation is no part of a word", []string{"KXQWJM"}, "#KXQWJM, AC-KXQWJM, ref_KXQWJM_ok, PNRKXQWJM", "#•••, AC-•••, ref_•••_ok, PNRKXQWJM"},

		{"a code of three characters is left", []string{"AB1"}, "gate AB1", "gate AB1"},
		{"a code of four is not", []string{"AB12"}, "gate AB12", "gate •••"},
		{"length is counted in characters", []string{"ок1"}, "ок1", "ок1"},
		{"and in letters and digits", []string{"A.1./", "", "   ", "/()/"}, "A.1./ and A1", "A.1./ and A1"},
		{"the limit counts characters, not bytes", []string{strings.Repeat("ЖК12", 16)}, "x " + strings.Repeat("ЖК12", 16) + " y", "x ••• y"},
		{"a code of sixty-four characters is looked for", []string{strings.Repeat("AB12", 16)}, "x " + strings.Repeat("AB12", 16) + " y", "x ••• y"},
		{"a longer value is not a code", []string{strings.Repeat("AB12", 16) + "C"}, "x " + strings.Repeat("AB12", 16) + "C y", "x " + strings.Repeat("AB12", 16) + "C y"},
		{"other text is untouched", []string{"2EXA24"}, "Dinner at 19:30 (window table)", "Dinner at 19:30 (window table)"},
	} {
		public, err := confirmationRedactor(tc.codes)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := public(tc.in); got != tc.want {
			t.Errorf("%s: with %q, %q became %q, want %q", tc.name, tc.codes, tc.in, got, tc.want)
		}
	}
}

func TestConfirmationRedactor_RefusesMoreCodesThanItWillSearchFor(t *testing.T) {
	codes := make([]string, maxRedactedCodes+1)
	for i := range codes {
		codes[i] = fmt.Sprintf("CODE%06d", i)
	}
	if _, err := confirmationRedactor(codes); err == nil {
		t.Errorf("%d codes were accepted", len(codes))
	}
	if _, err := confirmationRedactor(codes[:maxRedactedCodes]); err != nil {
		t.Errorf("%d codes were refused: %v", maxRedactedCodes, err)
	}
	// The same code a thousand times over is one code.
	if _, err := confirmationRedactor(strings.Split(strings.Repeat("SAME01,", 5000), ",")); err != nil {
		t.Errorf("repeats were counted: %v", err)
	}
}
