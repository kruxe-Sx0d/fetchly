package downloader

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestProgressWithKnownSize(t *testing.T) {
	output := formatProgress(Progress{Downloaded: 2048, Total: 3072, Elapsed: 2 * time.Second})
	for _, want := range []string{"67%", "2 KB / 3 KB", "Speed 1 KB/s", "ETA 00:01"} {
		if !strings.Contains(output, want) {
			t.Errorf("progress %q missing %q", output, want)
		}
	}
}

func TestProgressWithUnknownSize(t *testing.T) {
	output := formatProgress(Progress{Downloaded: 2048, Total: -1, Elapsed: 2 * time.Second})
	if !strings.Contains(output, "total unknown") || !strings.Contains(output, "Speed 1 KB/s") {
		t.Fatalf("progress = %q", output)
	}
	if strings.Contains(output, "%") || strings.Contains(output, "ETA") {
		t.Fatalf("fabricated percentage or ETA: %q", output)
	}
}

func TestProgressOmitsUnstableEarlySpeedAndETA(t *testing.T) {
	output := formatProgress(Progress{Downloaded: 1024, Total: 2048, Elapsed: time.Millisecond})
	if strings.Contains(output, "ETA") || !strings.Contains(output, "Speed -") {
		t.Fatalf("progress = %q", output)
	}
}

func TestNonTerminalProgressHasNoAnimation(t *testing.T) {
	var output bytes.Buffer
	handler := ProgressHandler(&output, false)
	handler(Progress{Filename: "file", Downloaded: 1, Total: 2, Elapsed: time.Second})
	if output.Len() != 0 {
		t.Fatalf("live output = %q", output.String())
	}
	handler(Progress{Filename: "file", Downloaded: 2, Total: 2, Complete: true})
	if strings.ContainsAny(output.String(), "\r\x1b") {
		t.Fatalf("terminal controls in output: %q", output.String())
	}
	if !strings.Contains(output.String(), "Downloaded: file (2 B)") {
		t.Fatalf("completion output = %q", output.String())
	}
}

func TestTerminalProgress(t *testing.T) {
	var output bytes.Buffer
	handler := ProgressHandler(&output, true)
	handler(Progress{Filename: "file", Downloaded: 1, Total: 2, Elapsed: time.Second})
	handler(Progress{Filename: "file", Downloaded: 2, Total: 2, Complete: true})
	if !strings.Contains(output.String(), "Downloading: file") || !strings.Contains(output.String(), "50%") || !strings.Contains(output.String(), "\r\x1b[K") {
		t.Fatalf("output = %q", output.String())
	}
}

func TestTerminalProgressFailureTerminatesLiveLine(t *testing.T) {
	var output bytes.Buffer
	handler := ProgressHandler(&output, true)
	handler(Progress{Filename: "file", Downloaded: 1, Total: 2, Elapsed: time.Second})
	handler(Progress{Filename: "file", Downloaded: 1, Total: 2, Elapsed: 2 * time.Second, Failed: true})
	if !strings.HasSuffix(output.String(), "\r\x1b[K\n") {
		t.Fatalf("failed progress line was not terminated: %q", output.String())
	}
	if strings.Contains(output.String(), "Downloaded:") {
		t.Fatalf("failure printed a success summary: %q", output.String())
	}
}

func TestNonTerminalProgressFailureIsSilent(t *testing.T) {
	var output bytes.Buffer
	handler := ProgressHandler(&output, false)
	handler(Progress{Filename: "file", Failed: true})
	if output.Len() != 0 {
		t.Fatalf("non-terminal failure output = %q", output.String())
	}
}

func TestReadableUnits(t *testing.T) {
	for _, test := range []struct {
		bytes int64
		want  string
	}{{0, "0 B"}, {1023, "1023 B"}, {1024, "1 KB"}, {1024 * 1024, "1 MB"}, {1024 * 1024 * 1024, "1 GB"}} {
		if got := formatBytes(test.bytes); got != test.want {
			t.Errorf("formatBytes(%d) = %q, want %q", test.bytes, got, test.want)
		}
	}
}
