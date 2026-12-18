package toolsyotel

import (
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/skosovsky/toolsy"
)

const payloadTruncatedSuffix = "... [truncated]"

// truncatePayload includes the marker within the byte limit and preserves UTF-8.
func truncatePayload(s string, limit int) string {
	// Raw arguments/errors and host redactor results may contain invalid bytes.
	// Normalize before measuring so replacement runes also obey the field cap.
	s = strings.ToValidUTF8(s, "\uFFFD")
	if limit <= 0 || len(s) <= limit {
		return s
	}
	if limit < len(payloadTruncatedSuffix) {
		return utf8SafePrefix(s, limit)
	}
	prefix := utf8SafePrefix(s, limit-len(payloadTruncatedSuffix))
	return prefix + payloadTruncatedSuffix
}

func utf8SafePrefix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.ValidString(s[:maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}

// payloadAccumulator collects streamed output up to maxSize bytes, then appends the truncation suffix once.
type payloadAccumulator struct {
	mu        sync.Mutex
	builder   strings.Builder
	maxSize   int
	truncated bool
}

func newPayloadAccumulator(maxSize int) *payloadAccumulator {
	return &payloadAccumulator{
		mu:        sync.Mutex{},
		builder:   strings.Builder{},
		maxSize:   maxSize,
		truncated: false,
	}
}

func (a *payloadAccumulator) append(part string) {
	if part == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.truncated {
		return
	}
	remaining := a.maxSize - a.builder.Len()
	if remaining <= 0 {
		a.writeSuffixLocked()
		return
	}
	if len(part) <= remaining {
		a.builder.WriteString(part)
		return
	}
	a.builder.WriteString(utf8SafePrefix(part, remaining))
	a.writeSuffixLocked()
}

func (a *payloadAccumulator) writeSuffixLocked() {
	if a.truncated {
		return
	}
	a.truncated = true
	if a.maxSize < len(payloadTruncatedSuffix) {
		return
	}
	bounded := utf8SafePrefix(a.builder.String(), a.maxSize-len(payloadTruncatedSuffix)) + payloadTruncatedSuffix
	a.builder.Reset()
	a.builder.WriteString(bounded)
}

func (a *payloadAccumulator) String() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.builder.String()
}

func chunkPayloadText(c toolsy.Chunk) string {
	if len(c.Data) == 0 {
		return ""
	}
	if c.MimeType != toolsy.MimeTypeText && !utf8.Valid(c.Data) {
		return ""
	}
	return string(c.Data)
}
