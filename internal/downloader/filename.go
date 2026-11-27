package downloader

import (
	"errors"
	"fmt"
	"mime"
	"net/url"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

func ParseURL(raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("%w: URL is empty", ErrInvalidURL)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	if !strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https") {
		return nil, fmt.Errorf("%w: unsupported scheme %q (use http or https)", ErrInvalidURL, parsed.Scheme)
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Hostname() == "" {
		return nil, fmt.Errorf("%w: missing host", ErrInvalidURL)
	}
	return parsed, nil
}

func ValidateOutputFilename(name string) error {
	if name == "" || strings.TrimSpace(name) == "" {
		return errors.New("filename must not be empty")
	}
	if name == "." || name == ".." {
		return errors.New("filename must not be . or ..")
	}
	if strings.ContainsRune(name, '\x00') {
		return errors.New("filename must not contain NUL bytes")
	}
	if strings.ContainsAny(name, "/\\") {
		return errors.New("filename must not contain directory components")
	}
	return nil
}

func filenameFromResponse(disposition string, parsed *url.URL) string {
	if name := contentDispositionFilename(disposition); name != "" {
		if sanitized := sanitizeFilename(name); sanitized != "" {
			return sanitized
		}
	}
	if parsed.Path != "" && !strings.HasSuffix(parsed.Path, "/") {
		if sanitized := sanitizeFilename(filepath.Base(parsed.Path)); sanitized != "" {
			return sanitized
		}
	}
	return "download"
}

func contentDispositionFilename(value string) string {
	_, params, err := mime.ParseMediaType(value)
	if err != nil {
		return ""
	}
	if name := params["filename*"]; name != "" {
		return name
	}
	return params["filename"]
}

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsRune(name, '\x00') || !utf8.ValidString(name) {
		return ""
	}

	var builder strings.Builder
	for _, r := range name {
		switch {
		case r == '/' || r == '\\' || r == '<' || r == '>' || r == ':' || r == '"' || r == '|' || r == '?' || r == '*':
			builder.WriteRune('_')
		case unicode.IsControl(r):
			builder.WriteRune('_')
		default:
			builder.WriteRune(r)
		}
	}
	name = strings.TrimSpace(builder.String())
	if name == "" || name == "." || name == ".." {
		return ""
	}
	if len(name) > 200 {
		name = name[:200]
		for !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
	}
	return name
}

func joinPath(dir, name string) string {
	return filepath.Join(dir, name)
}
