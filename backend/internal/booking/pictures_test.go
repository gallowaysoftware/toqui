package booking

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func pictureAs(t *testing.T, encode func(*bytes.Buffer, image.Image) error) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := encode(&b, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func asPNG(b *bytes.Buffer, im image.Image) error  { return png.Encode(b, im) }
func asJPEG(b *bytes.Buffer, im image.Image) error { return jpeg.Encode(b, im, nil) }
func asGIF(b *bytes.Buffer, im image.Image) error  { return gif.Encode(b, im, nil) }

// sized is data, a PNG, with a header that says it is width x height.
func sized(data []byte, width, height uint32) []byte {
	data = slices.Clone(data)
	binary.BigEndian.PutUint32(data[16:], width)
	binary.BigEndian.PutUint32(data[20:], height)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	return data
}

// ingestPictures imports pictures that a model reads as said, and as answers
// after that. It returns the text of each booking stored.
func ingestPictures(t *testing.T, typed string, pictures [][]byte, said string, answers ...string) (stored []string, asked []*ai.ChatRequest, result *IngestResult, err error) {
	t.Helper()
	replies := append([]string{said}, answers...)
	svc := newTestService(&stubQueries{tb: t,
		createBookingForOwnerOrEditorFn: func(_ context.Context, p dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
			stored = append(stored, p.RawSource.String)
			return dbgen.Booking{ID: uuid.New(), Type: p.Type, Title: p.Title}, nil
		},
	}, &stubAIProvider{tb: t, chatStream: func(ctx context.Context, req *ai.ChatRequest) (<-chan ai.Event, error) {
		asked = append(asked, req)
		if len(asked) > len(replies) {
			t.Fatalf("asked %d times", len(asked))
		}
		return streamingResponse(replies[len(asked)-1])(ctx, req)
	}})
	result, err = svc.IngestPictures(context.Background(), uuid.New(), "", "", typed, pictures)
	return stored, asked, result, err
}

const (
	museum  = `{"type":"activity","title":"Museum","start_time":"2027-06-12T10:30"}`
	kayak   = `{"type":"activity","title":"Kayak","start_time":"2027-06-13T14:00"}`
	nothing = `{"type":"none"}`
)

func TestIngestPictures_BooksWhatTheySay(t *testing.T) {
	pictures := [][]byte{pictureAs(t, asPNG), pictureAs(t, asJPEG)}
	stored, asked, _, err := ingestPictures(t, "For Sam's birthday", pictures, "Museum\n12 June 2027 | 10:30", museum)
	if err != nil {
		t.Fatal(err)
	}
	const text = "For Sam's birthday\n\nMuseum\n12 June 2027 | 10:30"
	if !slices.Equal(stored, []string{text}) || !strings.HasSuffix(asked[1].Messages[0].Content, text) {
		t.Errorf("stored %q", stored)
	}
	var sent []string
	for _, b := range asked[0].Messages[0].ContentBlocks {
		if b.Type == "image" {
			sent = append(sent, b.Source.MediaType)
		}
	}
	if !slices.Equal(sent, []string{"image/png", "image/jpeg"}) {
		t.Errorf("sent %v", sent)
	}
}

func TestIngestPictures_ReadsEachBookingOnItsOwn(t *testing.T) {
	two := [][]byte{pictureAs(t, asPNG), pictureAs(t, asPNG)}
	for _, tc := range []struct {
		name, said string
		pictures   [][]byte
		answers    []string
		stored     []string
		leftOut    bool
	}{
		{"two tickets", "Museum 10:30\n=====\nKayak 14:00", two, []string{museum, kayak}, []string{"Museum 10:30", "Kayak 14:00"}, false},
		{"an advert first", "Sale 5%\n=====\nKayak 14:00", two, []string{nothing, kayak}, []string{"Kayak 14:00"}, true},
		{"a landscape first", "NO TEXT\n=====\nKayak 14:00", two, []string{kayak}, []string{"Kayak 14:00"}, true},
		{"in a code fence", "```\nMuseum 10:30\n=====\nKayak 14:00\n```", two, []string{museum, kayak}, []string{"Museum 10:30", "Kayak 14:00"}, false},
		{"a line in the picture itself", "Museum 10:30\n=====\nEntry", two[:1], []string{museum}, []string{"Museum 10:30\n\nEntry"}, false},
		{"more parts than pictures", "Museum 10:30\n=====\nEntry\n=====\n10:30", two, []string{museum}, []string{"Museum 10:30\n\nEntry\n\n10:30"}, false},
	} {
		stored, _, result, err := ingestPictures(t, "", tc.pictures, tc.said, tc.answers...)
		if err != nil || !slices.Equal(stored, tc.stored) || len(result.Also) != len(tc.stored)-1 || result.LeftOut != tc.leftOut {
			t.Errorf("%s: stored %q, %+v, %v", tc.name, stored, result, err)
		}
	}
}

func TestIngestPictures_Refuses(t *testing.T) {
	good := pictureAs(t, asPNG)
	for _, tc := range []struct {
		name    string
		picture []byte
		said    string
		answers []string
		want    error
	}{
		{"a landscape", good, "NO TEXT", nil, ErrNotABooking},
		{"a landscape, with a full stop", good, "No text.", nil, ErrNotABooking},
		{"a sign", good, "HOTEL", nil, ErrNotABooking},
		{"an advert", good, "Sale 5%", []string{nothing}, ErrNotABooking},
		{"a GIF", pictureAs(t, asGIF), "", nil, ErrBadPicture},
		{"no picture", []byte("%PDF-1.7"), "", nil, ErrBadPicture},
		{"one that unpacks to gigabytes", sized(good, 60000, 60000), "", nil, ErrBadPicture},
	} {
		stored, asked, _, err := ingestPictures(t, "", [][]byte{good, tc.picture}, tc.said, tc.answers...)
		if !errors.Is(err, tc.want) || stored != nil {
			t.Errorf("%s: stored %q, %v, want %v", tc.name, stored, err, tc.want)
		}
		if errors.Is(tc.want, ErrBadPicture) && len(asked) > 0 {
			t.Errorf("%s: was sent to the model", tc.name)
		}
	}
	if _, asked, _, err := ingestPictures(t, "", [][]byte{sized(good, 8064, 6048)}, "Museum 10:30", museum); err != nil || len(asked) != 2 {
		t.Errorf("a phone's largest photo: asked %d times, %v", len(asked), err)
	}
}

// A model that stops short or says nothing has not found that nothing is booked.
func TestIngestPictures_AFailedReadingIsNoAnswer(t *testing.T) {
	for name, events := range map[string][]ai.Event{
		"cut off": {{Type: ai.EventTextDelta, Text: "Museum"}, {Type: ai.EventDone, StopReason: "max_tokens"}},
		"stopped": {{Type: ai.EventTextDelta, Text: "Museum"}, {Type: ai.EventDone, StopReason: "content_filter"}},
		"silent":  {{Type: ai.EventDone, StopReason: "end_turn"}},
	} {
		svc := newTestService(&stubQueries{tb: t}, &stubAIProvider{tb: t, chatStream: func(context.Context, *ai.ChatRequest) (<-chan ai.Event, error) {
			ch := make(chan ai.Event, len(events))
			for _, e := range events {
				ch <- e
			}
			close(ch)
			return ch, nil
		}})
		if _, err := svc.IngestPictures(context.Background(), uuid.New(), "", "", "", [][]byte{pictureAs(t, asPNG)}); err == nil || errors.Is(err, ErrNotABooking) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
