package email

import (
	"strings"
	"testing"
	"time"
)

// Anyone with an account can send a mail made to keep the server busy.
func TestParse_HostileNesting(t *testing.T) {
	head := "From: a@example.com\nContent-Type: multipart/mixed; boundary=b\n\n"
	for name, raw := range map[string]string{
		"many parts": head + strings.Repeat("--b\n\nx\n", 60_000) +
			strings.Repeat("--b\nContent-Type: text/html\n\ny\n", 60_000) + "--b--\n",
		"mails in mails": "From: a@example.com\n" + strings.Repeat("Content-Type: message/rfc822\n\n", 200_000) + "x",
		"encoded mails in mails": "From: a@example.com\n" +
			strings.Repeat("Content-Type: message/rfc822\nContent-Transfer-Encoding: quoted-printable\n\n", 60_000) + "x",
		"wide cells": "From: a@example.com\nContent-Type: text/html\n\n<table><tr>" +
			strings.Repeat("<td colspan=40>x", 120_000),
	} {
		start := time.Now()
		Parse(raw)
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("%s took %v", name, took)
		}
	}
}

func TestParse_LongMessageLeavesRoomForWhatIsAttached(t *testing.T) {
	body := Parse("From: a@example.com\nContent-Type: multipart/mixed; boundary=b\n\n--b\n\n" +
		strings.Repeat("Terms and conditions. ", 12_000) +
		"\n--b\nContent-Type: message/rfc822\n\nSubject: Your booking\n\nCode K7PL2M\n--b--\n").Body
	if !strings.Contains(body, "Code K7PL2M") || len(body) > maxBodyBytes {
		t.Errorf("%d bytes, ending in %q", len(body), body[len(body)-60:])
	}
}

func TestNamesHour(t *testing.T) {
	for text, want := range map[string]bool{
		"at 14:30":                true,
		"18h30":                   true,
		"7 pm":                    true,
		"7.30pm":                  true,
		"um 18.30 Uhr":            true,
		"alle 18.30":              true,
		"às 18.30":                true,
		"Total: 250.00 EUR":       false,
		"Total: EUR 12.50":        false,
		"on 14.03.2027":           false,
		"Tel. +39 06.12.34":       false,
		"Date: Mon, 1 Mar, 09:15": false,
		"On Fri, 14 Mar 2027 at 10:05 AM Sam wrote:":                  false,
		"On Fri, 14 Mar 2027 at 10:05 AM Sam <s@example.com>\nwrote:": false,
	} {
		if got := namesHour(text); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
}

func TestStripHTML_Height(t *testing.T) {
	got := stripHTML(`<p>Hotel Sol</p><p style="max-height:0.5em;overflow:hidden">Lisbon</p>` +
		`<p style="max-height:0px;overflow:hidden">Just for you</p>`)
	if got != "Hotel Sol\nLisbon" {
		t.Errorf("got %q", got)
	}
}

func TestParse_PicturesAreNoParts(t *testing.T) {
	body := Parse("From: a@example.com\nContent-Type: multipart/mixed; boundary=b\n\n" +
		strings.Repeat("--b\nContent-Type: image/png\n\nx\n", 2*maxParts) +
		"--b\nContent-Type: message/rfc822\n\nSubject: Your booking\n\nCode K7PL2M\n--b--\n").Body
	if !strings.Contains(body, "K7PL2M") {
		t.Errorf("got %q", body)
	}
}
