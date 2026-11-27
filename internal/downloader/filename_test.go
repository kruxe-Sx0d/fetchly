package downloader

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFilenameFromURL(t *testing.T) {
	tests := []struct{ raw, want string }{
		{"https://example.com/files/report.txt", "report.txt"},
		{"https://example.com/files/hello%20world.txt", "hello world.txt"},
		{"https://example.com/", "download"},
		{"https://example.com/folder/", "download"},
		{"https://example.com", "download"},
	}
	for _, test := range tests {
		parsed, err := url.Parse(test.raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := filenameFromResponse("", parsed); got != test.want {
			t.Errorf("filename = %q, want %q", got, test.want)
		}
	}
}

func TestFilenameFromContentDisposition(t *testing.T) {
	tests := []struct{ disposition, want string }{
		{`attachment; filename="server.txt"`, "server.txt"},
		{`attachment; filename*=UTF-8''caf%C3%A9.txt`, "café.txt"},
		{`attachment; filename="unterminated`, "url.txt"},
		{`attachment; filename="   "`, "url.txt"},
		{`attachment; filename=".."`, "url.txt"},
	}
	for _, test := range tests {
		parsed, _ := url.Parse("https://example.com/url.txt")
		if got := filenameFromResponse(test.disposition, parsed); got != test.want {
			t.Errorf("filename = %q, want %q", got, test.want)
		}
	}
}

func TestFilenameSanitization(t *testing.T) {
	tests := []struct{ name, want string }{
		{"../../outside.txt", ".._.._outside.txt"},
		{`..\outside.txt`, ".._outside.txt"},
		{"bad:name?.txt", "bad_name_.txt"},
		{"line\nbreak.txt", "line_break.txt"},
		{"   ", ""}, {".", ""}, {"..", ""}, {"bad\x00name", ""},
	}
	for _, test := range tests {
		if got := sanitizeFilename(test.name); got != test.want {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestFilenameLengthLimitPreservesUTF8(t *testing.T) {
	got := sanitizeFilename(strings.Repeat("界", 100) + ".txt")
	if len(got) > 200 || !utf8.ValidString(got) {
		t.Fatalf("invalid filename %q", got)
	}
}

func TestRemoteFilenameCannotEscapeDestination(t *testing.T) {
	parsed, _ := url.Parse("https://example.com/safe.txt")
	name := filenameFromResponse(`attachment; filename="../../outside.txt"`, parsed)
	if filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		t.Fatalf("unsafe filename %q", name)
	}
}

func TestValidateOutputFilename(t *testing.T) {
	for _, name := range []string{"archive.zip", "hello world.txt", "café.bin"} {
		if err := ValidateOutputFilename(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"", " ", ".", "..", "../x", "dir/file", `dir\file`, "bad\x00name"} {
		if err := ValidateOutputFilename(name); err == nil {
			t.Errorf("%q succeeded", name)
		}
	}
}
