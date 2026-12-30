package validate_test

import (
	"testing"

	"buf.build/go/protovalidate"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
)

func TestIngestBookingRequest_NeedsATextOrAPicture(t *testing.T) {
	pictures := func(n int) [][]byte {
		all := make([][]byte, n)
		for i := range all {
			all[i] = []byte("x")
		}
		return all
	}
	for _, tc := range []struct {
		name string
		req  *toquiv1.IngestBookingRequest
		ok   bool
	}{
		{"text", &toquiv1.IngestBookingRequest{RawText: "Museum"}, true},
		{"pictures", &toquiv1.IngestBookingRequest{Pictures: pictures(5)}, true},
		{"neither", &toquiv1.IngestBookingRequest{}, false},
		{"six pictures", &toquiv1.IngestBookingRequest{Pictures: pictures(6)}, false},
		{"an empty picture", &toquiv1.IngestBookingRequest{Pictures: [][]byte{{}}}, false},
		{"over 10 MB", &toquiv1.IngestBookingRequest{Pictures: [][]byte{make([]byte, 10<<20+1)}}, false},
	} {
		if err := protovalidate.Validate(tc.req); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}
