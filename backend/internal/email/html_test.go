package email

import (
	"strings"
	"testing"
	"time"
)

func TestParse_HTMLText(t *testing.T) {
	for name, tc := range map[string]struct{ html, want string }{
		"cells of a row are kept apart": {
			`<table><tr><th>Departs</th><th>Arrives</th></tr><tr><td>10:05</td><td>12:30</td></tr></table>`,
			"Departs | Arrives\n10:05 | 12:30",
		},
		"an empty cell keeps its place": {
			`<table><tr><th>Flight</th><th>Seat</th><th>Meal</th></tr><tr><td>NV 412</td><td></td><td>Vegan</td></tr><tr><td>NV 880</td><td>14C</td><td>&nbsp;</td></tr></table>`,
			"Flight | Seat | Meal\nNV 412 | | Vegan\nNV 880 | 14C",
		},
		"a column of space is none": {
			`<table><tr><td>YOW</td><td width="20">&nbsp;</td><td>CUN</td></tr></table>`,
			"YOW | CUN",
		},
		"a cell over two columns": {
			`<table><tr><th colspan="2">When</th><th>Seat</th></tr><tr><td>1 May</td><td>10:05</td><td>14C</td></tr></table>`,
			"When | | Seat\n1 May | 10:05 | 14C",
		},
		"cells of several lines follow one another": {
			`<table><tr><td><p>Check-in</p><p>Tue, Jul 6</p></td><td><p>Checkout</p><p>Sat, Jul 10</p></td></tr></table>`,
			"Check-in\nTue, Jul 6\nCheckout\nSat, Jul 10",
		},
		"tables in tables": {
			`<table><tr><td><table><tr><td><table><tr><td>Code</td><td>K7PL2M</td></tr></table></td></tr><tr><td>Hotel</td></tr></table></td></tr></table>`,
			"Code | K7PL2M\nHotel",
		},
		"other blocks": {
			`<dl><dt>Check-in</dt><dd>2 May</dd></dl>Paid<hr>Terms<select><option>1</option><option>2</option></select>`,
			"Check-in\n2 May\nPaid\n\nTerms\n1\n2",
		},
		"line breaks": {`Seat 14C<br>Meal<br><br>Terms`, "Seat 14C\nMeal\n\nTerms"},
		"white space of the source": {
			"<p>\n      Check-in:\n      <b>Friday</b>,\n\t2&nbsp;&nbsp;May</p>",
			"Check-in: Friday, 2 May",
		},
		"what stands together stays together": {`<p>K7<b>PL</b><span>2M</span></p>`, "K7PL2M"},
		"what is only styled apart": {
			`<p>8:20 AM<sup>+1</sup> €45<sup>50</sup> <span style="display: inline-block">YOW</span><span style="display:inline-block">CUN</span></p>`,
			"8:20 AM +1 €45 50 YOW CUN",
		},
		"the text of an image": {`<p><img src="l.png" alt="Nordvik Air"><img alt="">NV 412<img alt="*"></p>`, "Nordvik Air NV 412"},
		"invisible characters": {
			"<p>K7P\u200bL2\u00adM\ufeff</p><p>Voil\u00e0&zwnj;&nbsp;&zwnj;&nbsp;&zwnj;&nbsp;</p><p>\u0645\u06cc\u200c\u0631\u0648\u062f</p>",
			"K7PL2M\nVoil\u00e0\u200c\n\u0645\u06cc\u200c\u0631\u0648\u062f",
		},
		"a preheader is not shown": {
			`<div style="display:none; max-height:0">You are going to Porto!</div><p>Code K7PL2M</p>`,
			"Code K7PL2M",
		},
		"the same again for a small screen": {
			`<p>Code K7PL2M</p><div hidden><p>K7PL2M</p></div><div style="max-height: 0px; overflow: hidden">K7PL2M</div>`,
			"Code K7PL2M",
		},
		"a code that only the preheader has": {
			`<div style="display:none">Booking K7PL2M</div><p>You are going to Porto!</p>`,
			"Booking K7PL2M\nYou are going to Porto!",
		},
		"a font size of 0 hides nothing": {
			`<table><tr><td style="font-size:0"><span style="font-size:14px">Code K7PL2M</span></td></tr></table>`,
			"Code K7PL2M",
		},
		"text laid out by hand":        {"<pre>NV 412   YHZ  06:15\nNV 880   YYZ  09:50</pre>", "NV 412   YHZ  06:15\nNV 880   YYZ  09:50"},
		"no scripts, styles or titles": {`<title>t</title><style>p{}</style><noscript><img src="x"></noscript><p>Code</p><script>1</script>`, "Code"},
	} {
		t.Run(name, func(t *testing.T) {
			got := Parse("From: a@b.com\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + tc.html).Body
			if got != tc.want {
				t.Errorf("got\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

func TestParse_LargeHTMLIsReadInTime(t *testing.T) {
	cell := `<td>` + strings.Repeat("x ", 50) + `</td>`
	for name, html := range map[string]string{
		"nested tables": strings.Repeat("<table><tr><td>a", 100) + strings.Repeat("<table><tr>"+cell+cell+"</tr></table>", 10000),
		"unclosed tags": strings.Repeat("<div>", 300000),
		"wide cells":    strings.Repeat(`<table><tr><td colspan="99999999">a</td></tr></table>`, 20000),
		"white space":   strings.Repeat(" ", 3<<20),
	} {
		start := time.Now()
		Parse("From: a@b.com\r\nContent-Type: text/html\r\n\r\n" + html)
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
	}
}
