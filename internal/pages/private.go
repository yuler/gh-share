package pages

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"strings"
	"time"
)

const (
	// PrivatePayloadVersion is the schema version for structured encrypted private payloads.
	PrivatePayloadVersion = 2
	// PrivatePlaceholderTitle is the redacted outer title used for private share pages.
	PrivatePlaceholderTitle = "Private Share"
)

// PrivatePayload is the JSON structure encrypted inside a private share's envelope.
// Legacy private shares encrypted raw body HTML directly; ParsePrivatePayload handles both.
type PrivatePayload struct {
	Version int      `json:"v"`
	Title   string   `json:"title,omitempty"`
	Lede    string   `json:"lede,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Body    string   `json:"body"`
}

// MarshalPrivatePayload serializes a PrivatePayload to JSON with the current schema version.
func MarshalPrivatePayload(p PrivatePayload) ([]byte, error) {
	if p.Version == 0 {
		p.Version = PrivatePayloadVersion
	}
	return json.Marshal(p)
}

// ParsePrivatePayload decodes decrypted private share bytes.
// If the plaintext is a structured JSON PrivatePayload (object with a string "body" field),
// it returns the parsed payload and true. Otherwise it treats the plaintext as legacy raw HTML
// and returns PrivatePayload{Body: string(plaintext)} and false.
func ParsePrivatePayload(plaintext []byte) (PrivatePayload, bool) {
	trimmed := bytes.TrimSpace(plaintext)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var raw struct {
			Version int      `json:"v"`
			Title   string   `json:"title"`
			Lede    string   `json:"lede"`
			Tags    []string `json:"tags"`
			Body    *string  `json:"body"`
		}
		if err := json.Unmarshal(trimmed, &raw); err == nil && raw.Body != nil {
			return PrivatePayload{
				Version: raw.Version,
				Title:   raw.Title,
				Lede:    raw.Lede,
				Tags:    raw.Tags,
				Body:    *raw.Body,
			}, true
		}
	}
	return PrivatePayload{Body: string(plaintext)}, false
}

// GenerateRandomSlug generates an opaque slug of the form YYYY-MM-DD-<8-char-hex>
// using crypto/rand so private share URLs do not leak titles.
func GenerateRandomSlug() (string, error) {
	b := make([]byte, 4)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", fmt.Errorf("failed to generate random slug: %w", err)
	}
	today := time.Now().Format("2006-01-02")
	return fmt.Sprintf("%s-%s", today, hex.EncodeToString(b)), nil
}

// GenerateRandomMediaFilename generates an opaque encrypted media filename of the form
// m-<16-char-hex>.enc using crypto/rand so original filenames are not leaked.
func GenerateRandomMediaFilename() (string, error) {
	b := make([]byte, 8)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", fmt.Errorf("failed to generate random media filename: %w", err)
	}
	return fmt.Sprintf("m-%s.enc", hex.EncodeToString(b)), nil
}

// extForMIME returns a file extension (including leading dot) for common media MIME types.
func extForMIME(mimeType string) string {
	m := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch m {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/svg+xml":
		return ".svg"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	}
	if exts, err := mime.ExtensionsByType(m); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ""
}
