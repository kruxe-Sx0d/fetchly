package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kruxe-Sx0d/fetchly/internal/downloader"
)

func TestHelpExitCodes(t *testing.T) {
	for _, arg := range []string{"-h", "-help", "--help"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{arg}, &stdout, &stderr); code != 0 {
			t.Fatalf("%s: exit code = %d", arg, code)
		}
		if !strings.Contains(stderr.String(), "Usage: fetchly [options] URL") {
			t.Fatalf("usage = %q", stderr.String())
		}
	}
}

func TestVersionExitCode(t *testing.T) {
	oldVersion := version
	version = "v0.1.0"
	defer func() { version = oldVersion }()
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--version"}, &stdout, &stderr); code != 0 || stdout.String() != "fetchly v0.1.0\n" {
		t.Fatalf("code = %d, stdout = %q", code, stdout.String())
	}
}

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{nil, "missing URL"},
		{[]string{"https://example.com/file", "-d", "dir"}, "options must appear before the URL"},
		{[]string{"https://example.com/a", "https://example.com/b"}, "exactly one URL"},
		{[]string{"-o", "../file", "https://example.com/file"}, "invalid -o filename"},
		{[]string{"-o", "", "https://example.com/file"}, "invalid -o filename"},
		{[]string{"ftp://example.com/file"}, "unsupported scheme"},
		{[]string{"-unknown"}, "flag provided but not defined"},
	}
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		if code := run(test.args, &stdout, &stderr); code != 2 {
			t.Errorf("%v: exit code = %d, want 2", test.args, code)
		}
		if !strings.Contains(stderr.String(), test.want) {
			t.Errorf("%v: stderr = %q, want %q", test.args, stderr.String(), test.want)
		}
	}
}

func TestCLIHTTPFailureExitCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	code := run([]string{server.URL + "/missing"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "404") {
		t.Fatalf("HTTP failure was silent: %q", stderr.String())
	}
}

func TestCLIExistingFileErrorNamesPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "replacement")
	}))
	defer server.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "existing.bin")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"-d", dir, "-o", "existing.bin", server.URL + "/file"}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), path) {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	contents, err := os.ReadFile(path)
	if err != nil || string(contents) != "original" {
		t.Fatalf("existing file changed: %q, %v", contents, err)
	}
}

func TestCLICustomDirectoryAndFilename(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "cli payload")
	}))
	defer server.Close()
	dir := filepath.Join(t.TempDir(), "nested")
	var stdout, stderr bytes.Buffer
	code := run([]string{"-d", dir, "-o", "chosen.bin", server.URL + "/remote"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	contents, err := os.ReadFile(filepath.Join(dir, "chosen.bin"))
	if err != nil || string(contents) != "cli payload" {
		t.Fatalf("contents = %q, error = %v", contents, err)
	}
	if strings.ContainsAny(stderr.String(), "\r\x1b") {
		t.Fatalf("animated output redirected: %q", stderr.String())
	}
}

func TestDownloadExitCode(t *testing.T) {
	if code := downloadExitCode(context.Background(), nil); code != 0 {
		t.Fatalf("success code = %d", code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if code := downloadExitCode(ctx, nil); code != 0 {
		t.Fatalf("successful result with canceled context = %d", code)
	}
	wrapped := fmt.Errorf("request: %w", context.Canceled)
	if code := downloadExitCode(ctx, wrapped); code != 130 {
		t.Fatalf("wrapped cancellation = %d", code)
	}
	simultaneous := fmt.Errorf("write: %w", syscall.ENOSPC)
	if code := downloadExitCode(ctx, simultaneous); code != 130 {
		t.Fatalf("cancellation did not win = %d", code)
	}
	if code := downloadExitCode(context.Background(), errors.New("network")); code != 1 {
		t.Fatalf("failure code = %d", code)
	}
	if code := downloadExitCode(context.Background(), fmt.Errorf("parse: %w", downloader.ErrInvalidURL)); code != 2 {
		t.Fatalf("usage code = %d", code)
	}
}

func TestSignalCancellationExitCodeAndCleanup(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			started := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				close(started)
				<-r.Context().Done()
			}))
			defer server.Close()
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFetchlySignalHelper$", "--", "-d", dir, server.URL+"/slow")
			cmd.Env = append(os.Environ(), "FETCHLY_SIGNAL_HELPER=1")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill() }()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("request did not start")
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			err := cmd.Wait()
			if ctx.Err() != nil {
				t.Fatalf("process did not exit after signal: %v", ctx.Err())
			}
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 130 {
				t.Fatalf("process error = %v, want 130", err)
			}
			entries, readErr := os.ReadDir(dir)
			if readErr != nil || len(entries) != 0 {
				t.Fatalf("temporary files remain: %v, %v", entries, readErr)
			}
		})
	}
}

func TestFetchlySignalHelper(t *testing.T) {
	if os.Getenv("FETCHLY_SIGNAL_HELPER") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Exit(run(os.Args[i+1:], os.Stdout, os.Stderr))
		}
	}
	os.Exit(2)
}

func TestTerminalDetection(t *testing.T) {
	if stderrIsTerminal(&bytes.Buffer{}) {
		t.Fatal("buffer reported as terminal")
	}
	file, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if stderrIsTerminal(file) {
		t.Fatal("regular file reported as terminal")
	}
}
