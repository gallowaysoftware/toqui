package ai

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
)

// SSEReader reads Server-Sent Events from an HTTP response body.
// Both Claude and Gemini Vertex AI use the SSE format with "data: " prefixed lines.
// This shared implementation ensures consistent parsing and proper error checking.
type SSEReader struct {
	scanner *bufio.Scanner
	// OnLine, when set, is called for every non-blank line read, including
	// the comment and event lines Next does not return.
	OnLine func()
}

// maxSSELineSize is the maximum size of a single SSE line (1 MB).
// The default bufio.Scanner buffer (64 KB) can silently truncate large tool-call
// JSON payloads. This ensures we handle even the largest AI responses.
const maxSSELineSize = 1 << 20

// NewSSEReader creates a new SSE reader from an io.Reader (typically an HTTP response body).
func NewSSEReader(r io.Reader) *SSEReader {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 0, 64*1024), maxSSELineSize)
	return &SSEReader{scanner: s}
}

// Next returns the next SSE data payload as a raw string.
// It skips blank lines, event type lines, and handles the [DONE] sentinel.
//
// Returns:
//   - (data, false, nil) for a normal data line
//   - ("", true, nil) when the stream is finished ([DONE] or EOF)
//   - ("", false, err) on context cancellation or read error
func (s *SSEReader) Next(ctx context.Context) (data string, done bool, err error) {
	for s.scanner.Scan() {
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		default:
		}

		line := s.scanner.Text()
		if line != "" && s.OnLine != nil {
			s.OnLine()
		}

		// Skip blank lines and non-data lines (e.g., "event: ..." or "id: ...").
		if !strings.HasPrefix(line, "data: ") {
			continue
		}

		payload := strings.TrimPrefix(line, "data: ")

		// Claude uses [DONE] as a sentinel. Gemini just closes the connection.
		if payload == "[DONE]" {
			return "", true, nil
		}

		return payload, false, nil
	}

	// Scanner finished — check for read errors.
	if err := s.scanner.Err(); err != nil {
		return "", false, fmt.Errorf("stream read: %w", err)
	}

	// Clean EOF — stream ended normally.
	return "", true, nil
}
