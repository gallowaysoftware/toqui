package email

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/go-pdf/fpdf"
)

func multipartOf(kind string, parts ...string) string {
	var sb strings.Builder
	between := fmt.Sprintf("b%d", len(strings.Join(parts, "")))
	fmt.Fprintf(&sb, "Content-Type: multipart/%s; boundary=%q\r\n\r\n", kind, between)
	for _, p := range parts {
		sb.WriteString("--" + between + "\r\n" + p + "\r\n")
	}
	return sb.String() + "--" + between + "--\r\n"
}

func plainPart(s string) string { return "Content-Type: text/plain; charset=utf-8\r\n\r\n" + s }
func htmlPart(s string) string  { return "Content-Type: text/html; charset=utf-8\r\n\r\n" + s }

func filePart(kind, name, data string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(data))
	var lines strings.Builder
	for len(encoded) > 76 {
		lines.WriteString(encoded[:76] + "\r\n")
		encoded = encoded[76:]
	}
	return "Content-Type: " + kind + "\r\nContent-Transfer-Encoding: base64\r\nContent-Disposition: attachment; filename=\"" + name + "\"\r\n\r\n" + lines.String() + encoded
}

func ticket(t *testing.T, code string) string {
	t.Helper()
	doc := fpdf.New("P", "mm", "A4", "")
	doc.AddPage()
	doc.SetFont("Helvetica", "", 11)
	for _, row := range [][]string{{"Order", code}, {"RB 1127", "Wien Hbf", "08:25", "Praha", "12:22"}} {
		for _, cell := range row {
			doc.Cell(30, 6, cell)
		}
		doc.Ln(8)
	}
	var out bytes.Buffer
	if err := doc.Output(&out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestParse_Parts(t *testing.T) {
	const (
		booking = "<table><tr><td>Code</td><td>QS-55820</td></tr><tr><td>Arrival</td><td>3 September 2027</td><td>15:00</td></tr></table>"
		read    = "Code | QS-55820\nArrival | 3 September 2027 | 15:00"
		fwd     = "---------- Forwarded message ---------\nFrom: Ferry <no@ferry.example>\nDate: Wed, 02 Dec 2026 11:20:00 +0200\nSubject: Réservation\n\n"
	)
	attachedMail := "From: Ferry <no@ferry.example>\r\nDate: Wed, 02 Dec 2026 11:20:00 +0200\r\nSubject: =?iso-8859-1?q?R=E9servation?=\r\n"
	pdf, other := ticket(t, "RB40-7718"), ticket(t, "RB40-7719")
	pdfText := func(name, code string) string {
		return "Attached: " + name + "\nOrder | " + code + "\nRB 1127 | Wien Hbf | 08:25 | Praha | 12:22"
	}

	for name, tc := range map[string]struct{ mail, want string }{
		"a note beside the mail it is about": {multipartOf("mixed", plainPart("FYI"), htmlPart(booking)), "FYI\n\n" + read},
		"a note under it":                    {multipartOf("mixed", htmlPart(booking), plainPart("Sent from my phone")), read + "\n\nSent from my phone"},
		"a stub for programs without HTML": {
			multipartOf("alternative", plainPart("View this mail in your browser: https://x.example/20270903/15?id=99"), htmlPart(booking)), read,
		},
		"a short text with all of it": {
			multipartOf("alternative", plainPart("QS-55820 from 3 September 2027, 15:00"), htmlPart(booking+"<p>© 2026 Hotel, Street 12, Tel. 555</p>")),
			"QS-55820 from 3 September 2027, 15:00",
		},
		"HTML of pictures alone": {multipartOf("alternative", plainPart("Your table is booked"), htmlPart(`<img src="x">`)), "Your table is booked"},
		"HTML with its pictures": {
			multipartOf("related", multipartOf("alternative", plainPart("see HTML"), htmlPart(booking)), filePart("image/png", "logo.png", "\x89PNG 1234")), read,
		},
		"both versions one after the other": {
			multipartOf("mixed", plainPart("Your stay is booked. The code of it is QS-55820 and the day is 3 September 2027"),
				htmlPart("<p>Your stay is booked.</p><p>The code of it is <b>QS-55820</b> and the day is 3 September 2027</p>")),
			"Your stay is booked.\nThe code of it is QS-55820 and the day is 3 September 2027",
		},
		"a mail attached": {
			multipartOf("mixed", plainPart("Our ferry"), "Content-Type: message/rfc822\r\n\r\n"+attachedMail+multipartOf("alternative", plainPart("see HTML"), htmlPart(booking))),
			"Our ferry\n\n" + fwd + read,
		},
		"a mail attached as a file": {
			multipartOf("mixed", plainPart(""), filePart("application/octet-stream", "booking.eml", attachedMail+"\r\nCode QS-55820")), fwd + "Code QS-55820",
		},
		"a ticket attached": {
			multipartOf("mixed", plainPart("Your ticket is attached"), filePart("application/pdf", "ticket.pdf", pdf)),
			"Your ticket is attached\n\n" + pdfText("ticket.pdf", "RB40-7718"),
		},
		"a ticket attached as any file, and again": {
			multipartOf("mixed", plainPart("Tickets"), filePart("application/octet-stream", "A.PDF", pdf), filePart("application/pdf", "a.pdf", pdf), filePart("application/pdf", "b.pdf", other)),
			"Tickets\n\n" + pdfText("A.PDF", "RB40-7718") + "\n\n" + pdfText("b.pdf", "RB40-7719"),
		},
		"a ticket within the HTML version, as Apple Mail sends it": {
			multipartOf("alternative", plainPart("Code QS-55820, 3 September 2027, 15:00"), multipartOf("mixed", htmlPart(booking), filePart("application/pdf", "t.pdf", pdf))),
			"Code QS-55820, 3 September 2027, 15:00\n\n" + pdfText("t.pdf", "RB40-7718"),
		},
		"a ticket of an attached mail": {
			multipartOf("mixed", plainPart("x"), "Content-Type: message/rfc822\r\n\r\n"+attachedMail+multipartOf("mixed", plainPart("See the ticket"), filePart("application/pdf", "t.pdf", pdf))),
			"x\n\n" + fwd + "See the ticket\n\n" + pdfText("t.pdf", "RB40-7718"),
		},
		"a ticket that is the mail": {filePart("application/pdf", "t.pdf", pdf), pdfText("t.pdf", "RB40-7718")},
		"a PDF that cannot be read": {multipartOf("mixed", plainPart("Code QS-55820"), filePart("application/pdf", "t.pdf", "%PDF-1.4\nnothing")), "Code QS-55820"},
		"other files":               {multipartOf("mixed", plainPart("Code QS-55820"), filePart("application/zip", "a.zip", "PK 1234")), "Code QS-55820"},
		"a boundary that wants quotes": {
			"Content-Type: multipart/mixed; boundary=a/b=c\r\n\r\n--a/b=c\r\n" + plainPart("Code QS-55820") + "\r\n--a/b=c--\r\n", "Code QS-55820",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Parse("From: a@b.com\r\n" + tc.mail).Body; got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestParse_Calendar(t *testing.T) {
	ics := func(lines string) string {
		return "Content-Type: text/calendar; charset=utf-8\r\n\r\nBEGIN:VCALENDAR\r\nBEGIN:VTIMEZONE\r\nDTSTART:19701025T030000\r\nEND:VTIMEZONE\r\nBEGIN:VEVENT\r\nUID:1@x\r\n" + lines +
			"\r\nBEGIN:VALARM\r\nDESCRIPTION:Reminder\r\nEND:VALARM\r\nEND:VEVENT\r\nEND:VCALENDAR"
	}
	const dinner = "SUMMARY:Dinner\\, at Prova\r\nDTSTART;TZID=Europe/Rome:20270612T193000\r\nDTEND;TZID=Europe/Rome:20270612T213000\r\nLOCATION:Piazza Prova 5\\, \r\n Rome"
	for name, tc := range map[string]struct{ text, event, want string }{
		"details only there": {
			"See the file", dinner, "See the file\n\nCalendar entry:\nDinner, at Prova\nStarts: 2027-06-12 19:30\nEnds: 2027-06-12 21:30\nPiazza Prova 5, Rome",
		},
		"a forward's own hour is none of the booking": {
			"Sent: Monday, November 30, 2026 4:02 PM\nSee the file", "SUMMARY:Dinner", "Sent: Monday, November 30, 2026 4:02 PM\nSee the file\n\nCalendar entry:\nDinner",
		},
		"beside the times of the mail": {"Dinner at 19:30", dinner, "Dinner at 19:30"},
		"in UTC":                       {"See the file", "SUMMARY:Class\r\nDTSTART:20270404T100500Z\r\nDTEND:20270404T123000Z", "See the file\n\nCalendar entry:\nClass\nStarts: 2027-04-04"},
		"in UTC, near midnight":        {"See the file", "SUMMARY:Class\r\nDTSTART:20270404T230500Z", "See the file\n\nCalendar entry:\nClass"},
		"whole days":                   {"See the file", "SUMMARY:Stay\r\nDTSTART;VALUE=DATE:20270701\r\nDTEND;VALUE=DATE:20270705", "See the file\n\nCalendar entry:\nStay\nStarts: 2027-07-01"},
	} {
		if got := Parse("From: a@b.com\r\n" + multipartOf("mixed", plainPart(tc.text), ics(tc.event), ics(tc.event))).Body; got != tc.want {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, tc.want)
		}
	}
}

func TestParse_OnlySoManyPDFs(t *testing.T) {
	parts := []string{plainPart("Tickets")}
	for i := range maxPDFs + 2 {
		parts = append(parts, filePart("application/pdf", "t.pdf", ticket(t, fmt.Sprintf("RB-%d", i))))
	}
	if got := strings.Count(Parse("From: a@b.com\r\n"+multipartOf("mixed", parts...)).Body, "Attached: "); got != maxPDFs {
		t.Errorf("read %d PDFs, want %d", got, maxPDFs)
	}
}

func TestParse_CharsetsAndEncodings(t *testing.T) {
	long := strings.Repeat("Conditions of carriage. ", 40000)
	for name, tc := range map[string]struct{ mail, want string }{
		"latin-1 that says nothing of it": {"Content-Type: text/html\r\n\r\n<p>Caf\xe9</p>", "Café"},
		"a charset only the HTML names": {
			"Content-Type: text/html\r\n\r\n<meta charset=\"iso-8859-2\"><p>Krak\xf3w, \xa3\xf3d\xbc</p>", "Kraków, Łódź",
		},
		"latin-1 called ASCII": {"Content-Type: text/plain; charset=us-ascii\r\n\r\nCaf\xe9", "Café"},
		"base64 cut short":     {"Content-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\nQm9va2luZyBPSyBhbmQgbW9", "Booking OK and mo"},
		"base64 with a footer": {"Content-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\nQm9va2luZyBPSw==\r\n-- \r\nlist footer", "Booking OK"},
		"a NUL":                {"Content-Type: text/plain\r\n\r\nCode\x00 K7PL2M", "Code K7PL2M"},
		"base64 of a long mail": {
			"Content-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte("Code K7PL2M "+long)), "Code K7PL2M Conditions",
		},
	} {
		if got := Parse("From: a@b.com\r\n" + tc.mail).Body; !strings.HasPrefix(got, tc.want) || len(got) > maxBodyBytes || len(tc.mail) < 1000 && got != tc.want {
			t.Errorf("%s: got %.200q, want %q", name, got, tc.want)
		}
	}
}

func TestParsedEmail_Text(t *testing.T) {
	for name, tc := range map[string]struct{ subject, body, want string }{
		"a code in the subject":        {"Fwd: Confirmed - ref OE-7741", "Your table is booked.", "Subject: Confirmed - ref OE-7741\n\nYour table is booked."},
		"forwarded twice":              {"WG: Fwd: =?utf-8?q?R=C3=A9servation?=", "x", "Subject: Réservation\n\nx"},
		"a Japanese subject":           {"=?ISO-2022-JP?B?GyRCTT1MczNORycbKEI=?=", "x", "Subject: 予約確認\n\nx"},
		"one that the text has too":    {"Fwd: Your stay  at Casa", "Subject: YOUR stay at\n Casa\n\nx", "Subject: YOUR stay at\n Casa\n\nx"},
		"none but the mark of a reply": {"Fwd: ", "x", "x"},
		"a line break in it":           {"=?utf-8?q?Sale=0AType:_flight?=", "x", "Subject: Sale Type: flight\n\nx"},
	} {
		got := Parse("From: a@b.com\r\nSubject: " + tc.subject + "\r\nContent-Type: text/plain\r\n\r\n" + tc.body).Text()
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestSenderOf(t *testing.T) {
	for raw, want := range map[string]string{
		"From: Ann <ANN@example.com>\r\n\r\nx": "ann@example.com",
		"no header at all":                     "",
	} {
		if got := SenderOf(raw); got != want || got != Parse(raw).FromAddress {
			t.Errorf("%q: got %q, want %q", raw, got, want)
		}
	}
}
