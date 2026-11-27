package downloader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestHTTPDownload(t *testing.T) {
	body := "fetchly test payload"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept-Encoding"); got != "identity" {
			t.Errorf("Accept-Encoding = %q, want identity", got)
		}
		if r.Header.Get("User-Agent") == "" {
			t.Error("User-Agent is empty")
		}
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	dir := t.TempDir()
	path, err := Download(context.Background(), Options{URL: server.URL + "/file.txt", OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "file.txt") {
		t.Fatalf("path = %q", path)
	}
	assertContents(t, path, body)
	assertNoPartFiles(t, dir)
}

func TestHTTPSDownload(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "secure payload")
	}))
	defer server.Close()
	dir := t.TempDir()
	path, err := download(context.Background(), Options{URL: server.URL + "/secure.bin", OutputDir: dir}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	assertContents(t, path, "secure payload")
}

func TestHTTPStatusFailures(t *testing.T) {
	for _, status := range []int{201, 204, 206, 301, 304, 401, 403, 404, 407, 416, 429, 500, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				fmt.Fprint(w, "must not be saved")
			}))
			defer server.Close()
			dir := t.TempDir()
			_, err := download(context.Background(), Options{URL: server.URL + "/error.html", OutputDir: dir}, server.Client())
			if err == nil || !strings.Contains(err.Error(), fmt.Sprint(status)) {
				t.Fatalf("error = %v, want status %d", err, status)
			}
			entries, readErr := os.ReadDir(dir)
			if readErr != nil || len(entries) != 0 {
				t.Fatalf("failed response created files: %v, %v", entries, readErr)
			}
		})
	}
}

func TestInvalidURLsAndSchemes(t *testing.T) {
	for _, raw := range []string{"", "   ", "://bad", "https:///file", "ftp://example.com/file", "file:///tmp/file"} {
		t.Run(raw, func(t *testing.T) {
			_, err := download(context.Background(), Options{URL: raw, OutputDir: t.TempDir()}, nil)
			if !errors.Is(err, ErrInvalidURL) {
				t.Fatalf("error = %v, want ErrInvalidURL", err)
			}
		})
	}
}

func TestRedirects(t *testing.T) {
	t.Run("follows and uses final URL", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/redirect" {
				http.Redirect(w, r, "/final.txt", http.StatusFound)
				return
			}
			fmt.Fprint(w, "redirected")
		}))
		defer server.Close()
		dir := t.TempDir()
		path, err := download(context.Background(), Options{URL: server.URL + "/redirect", OutputDir: dir}, newHTTPClient())
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(path) != "final.txt" {
			t.Fatalf("path = %q", path)
		}
		assertContents(t, path, "redirected")
	})
	t.Run("limit", func(t *testing.T) {
		requests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			http.Redirect(w, r, "/loop", http.StatusFound)
		}))
		defer server.Close()
		_, err := download(context.Background(), Options{URL: server.URL + "/loop", OutputDir: t.TempDir()}, newHTTPClient())
		if err == nil || !strings.Contains(err.Error(), "10 redirects") {
			t.Fatalf("error = %v", err)
		}
		if requests != 11 {
			t.Fatalf("requests = %d, want 11", requests)
		}
	})
	t.Run("allows exactly ten redirects", func(t *testing.T) {
		requests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			if r.URL.Path == "/11" {
				fmt.Fprint(w, "ten redirects")
				return
			}
			http.Redirect(w, r, fmt.Sprintf("/%d", requests+1), http.StatusFound)
		}))
		defer server.Close()
		dir := t.TempDir()
		path, err := download(context.Background(), Options{URL: server.URL + "/1", OutputDir: dir}, newHTTPClient())
		if err != nil {
			t.Fatal(err)
		}
		if requests != 11 {
			t.Fatalf("requests = %d, want 11", requests)
		}
		assertContents(t, path, "ten redirects")
	})
	t.Run("rejects unsupported redirect scheme", func(t *testing.T) {
		requests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
		}))
		defer server.Close()
		dir := t.TempDir()
		_, err := download(context.Background(), Options{URL: server.URL + "/redirect", OutputDir: dir}, newHTTPClient())
		if err == nil || !strings.Contains(err.Error(), "unsupported protocol") {
			t.Fatalf("error = %v", err)
		}
		if requests != 1 {
			t.Fatalf("requests = %d, want 1", requests)
		}
		assertNoPartFiles(t, dir)
	})
}

func TestEmptyFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	dir := t.TempDir()
	path, err := Download(context.Background(), Options{URL: server.URL + "/empty", OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	assertContents(t, path, "")
}

func TestUnsupportedContentEncoding(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		fmt.Fprint(w, "encoded")
	}))
	defer server.Close()
	dir := t.TempDir()
	_, err := Download(context.Background(), Options{URL: server.URL + "/file", OutputDir: dir})
	if err == nil || !strings.Contains(err.Error(), "Content-Encoding") {
		t.Fatalf("error = %v", err)
	}
	assertNoPartFiles(t, dir)
}

func TestUnknownContentLength(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		fmt.Fprint(w, "unknown length")
	}))
	defer server.Close()
	dir := t.TempDir()
	total := int64(1)
	path, err := download(context.Background(), Options{
		URL: server.URL + "/stream", OutputDir: dir,
		Progress: func(p Progress) { total = p.Total },
	}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if total != -1 {
		t.Fatalf("total = %d, want -1", total)
	}
	assertContents(t, path, "unknown length")
}

func TestIncompleteDownloads(t *testing.T) {
	t.Run("mismatch", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "20")
			fmt.Fprint(w, "short")
		}))
		defer server.Close()
		dir := t.TempDir()
		_, err := Download(context.Background(), Options{URL: server.URL + "/file", OutputDir: dir})
		if err == nil || !strings.Contains(err.Error(), "incomplete download") {
			t.Fatalf("error = %v", err)
		}
		assertNoPartFiles(t, dir)
	})
	t.Run("unexpected EOF", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			fmt.Fprint(conn, "HTTP/1.1 200 OK\r\nContent-Length: 10\r\nConnection: close\r\n\r\nabc")
		}))
		defer server.Close()
		dir := t.TempDir()
		_, err := Download(context.Background(), Options{URL: server.URL + "/file", OutputDir: dir})
		if err == nil || !strings.Contains(err.Error(), "incomplete download") {
			t.Fatalf("error = %v", err)
		}
		assertNoPartFiles(t, dir)
	})
}

func TestTemporaryPathSubstitutionCannotChangePublishedFile(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "7")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-ready
		parts, err := filepath.Glob(filepath.Join(dir, ".fetchly-*.part"))
		if err != nil || len(parts) != 1 {
			t.Errorf("temporary entries = %v, error = %v", parts, err)
			return
		}
		if err := os.Remove(parts[0]); err != nil {
			t.Error(err)
			return
		}
		if err := os.Symlink(victim, parts[0]); err != nil {
			t.Error(err)
			return
		}
		fmt.Fprint(w, "payload")
	}))
	defer server.Close()

	path, err := Download(context.Background(), Options{
		URL: server.URL + "/file", OutputDir: dir, OutputFilename: "published.bin",
		Progress: func(progress Progress) {
			if !progress.Complete {
				once.Do(func() { close(ready) })
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("published file is not regular: %s", info.Mode())
	}
	assertContents(t, path, "payload")
	info, err = os.Stat(victim)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("victim permissions changed to %04o", info.Mode().Perm())
	}
	assertNoPartFiles(t, dir)
}

func TestOpenTempDirectoryRejectsSymlink(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "temporary")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	handle, err := openTempDirectory(link)
	if handle != nil {
		_ = handle.Close()
	}
	if err == nil {
		t.Fatal("temporary directory symlink was followed")
	}
}

func TestOpenTempDirectoryRejectsNonPrivateMode(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o710); err != nil {
		t.Fatal(err)
	}
	handle, err := openTempDirectory(dir)
	if handle != nil {
		_ = handle.Close()
	}
	if err == nil {
		t.Fatal("non-private temporary directory was accepted")
	}
}

func TestRemoveTempDirectoryDoesNotFollowPivotSymlink(t *testing.T) {
	outputDir := t.TempDir()
	victimDir := t.TempDir()
	victim := filepath.Join(victimDir, "important")
	if err := os.WriteFile(victim, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	pivot := filepath.Join(outputDir, "pivot")
	if err := os.Symlink(victimDir, pivot); err != nil {
		t.Fatal(err)
	}
	outputHandle, err := os.Open(outputDir)
	if err != nil {
		t.Fatal(err)
	}
	defer outputHandle.Close()
	if err := removeTempDirectoryAt(outputHandle, filepath.Join(pivot, "important")); err != nil {
		t.Fatal(err)
	}
	assertContents(t, victim, "unchanged")
}

func TestTemporaryDirectoryRenameCannotChangePublishedFile(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "7")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-ready
		privateDirs, err := filepath.Glob(filepath.Join(dir, ".fetchly-tmp-*"))
		if err != nil || len(privateDirs) != 1 {
			t.Errorf("private directories = %v, error = %v", privateDirs, err)
			return
		}
		parts, err := filepath.Glob(filepath.Join(privateDirs[0], ".fetchly-*.part"))
		if err != nil || len(parts) != 1 {
			t.Errorf("private temporary entries = %v, error = %v", parts, err)
			return
		}
		if err := os.Rename(privateDirs[0], filepath.Join(dir, "renamed")); err != nil {
			t.Error(err)
			return
		}
		if err := os.Mkdir(privateDirs[0], 0o700); err != nil {
			t.Error(err)
			return
		}
		if err := os.Symlink(victim, parts[0]); err != nil {
			t.Error(err)
			return
		}
		visibleParts, err := filepath.Glob(filepath.Join(dir, ".fetchly-*.part"))
		if err != nil || len(visibleParts) != 1 {
			t.Errorf("visible temporary entries = %v, error = %v", visibleParts, err)
			return
		}
		if err := os.Remove(visibleParts[0]); err != nil {
			t.Error(err)
			return
		}
		if err := os.Symlink(victim, visibleParts[0]); err != nil {
			t.Error(err)
			return
		}
		fmt.Fprint(w, "payload")
	}))
	defer server.Close()

	path, err := Download(context.Background(), Options{
		URL: server.URL + "/file", OutputDir: dir, OutputFilename: "published.bin",
		Progress: func(progress Progress) {
			if !progress.Complete && !progress.Failed {
				once.Do(func() { close(ready) })
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("published file is not regular: %v", info.Mode())
	}
	assertContents(t, path, "payload")
	assertContents(t, victim, "unchanged")
	info, err = os.Stat(victim)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("victim permissions = %o, want 600", info.Mode().Perm())
	}
	assertNoPartFiles(t, dir)
	if _, err := os.Stat(filepath.Join(dir, "renamed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("renamed private temporary directory remains: %v", err)
	}
}

func TestFailedDownloadTerminatesTerminalProgress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "20")
		fmt.Fprint(w, "short")
	}))
	defer server.Close()
	var output bytes.Buffer
	handler := ProgressHandler(&output, true)
	var events []Progress
	dir := t.TempDir()
	_, err := Download(context.Background(), Options{
		URL: server.URL + "/file", OutputDir: dir,
		Progress: func(progress Progress) {
			events = append(events, progress)
			handler(progress)
		},
	})
	if err == nil {
		t.Fatal("incomplete download succeeded")
	}
	if len(events) == 0 || !events[len(events)-1].Failed {
		t.Fatalf("progress events = %+v", events)
	}
	if !strings.HasSuffix(output.String(), "\r\x1b[K\n") || strings.Contains(output.String(), "Downloaded:") {
		t.Fatalf("failure output = %q", output.String())
	}
	assertNoPartFiles(t, dir)
}

func TestOutputDirectoryRenameCannotRedirectPublication(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "downloads")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	moved := dir + "-moved"
	ready := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "7")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-ready
		if err := os.Rename(dir, moved); err != nil {
			t.Error(err)
			return
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Error(err)
			return
		}
		fmt.Fprint(w, "payload")
	}))
	defer server.Close()

	_, err := Download(context.Background(), Options{
		URL: server.URL + "/file", OutputDir: dir, OutputFilename: "published.bin",
		Progress: func(progress Progress) {
			if !progress.Complete && !progress.Failed {
				once.Do(func() { close(ready) })
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertContents(t, filepath.Join(moved, "published.bin"), "payload")
	if _, err := os.Stat(filepath.Join(dir, "published.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("publication was redirected to replacement directory: %v", err)
	}
}

func TestPublishErrorClassification(t *testing.T) {
	tests := []struct {
		name    string
		linkErr error
		want    string
		notWant string
	}{
		{"existing destination", os.ErrExist, "already exists", ""},
		{"unsupported hard links", syscall.EOPNOTSUPP, "does not support hard links", ""},
		{"permission failure", syscall.EPERM, "operation not permitted", "existing file"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := publishFile("temp", "final", "final", func(string, string) error { return test.linkErr }, func(string) error {
				t.Fatal("temporary file removed after link failure")
				return nil
			}, nil)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
			if test.notWant != "" && strings.Contains(err.Error(), test.notWant) {
				t.Fatalf("misleading error = %v", err)
			}
		})
	}
}

func TestCustomFilenameAndDirectory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "custom")
	}))
	defer server.Close()
	dir := filepath.Join(t.TempDir(), "nested", "downloads")
	path, err := Download(context.Background(), Options{
		URL: server.URL + "/remote", OutputDir: dir, OutputFilename: "chosen.bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "chosen.bin") {
		t.Fatalf("path = %q", path)
	}
	assertContents(t, path, "custom")
}

func TestInvalidCustomFilenames(t *testing.T) {
	for _, name := range []string{" ", ".", "..", "../x", "dir/file", `dir\file`, "bad\x00name"} {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			_, err := download(context.Background(), Options{
				URL: "http://example.com/file", OutputDir: t.TempDir(), OutputFilename: name,
			}, nil)
			if !errors.Is(err, ErrInvalidFilename) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestExistingDestinationIsPreserved(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "replacement")
	}))
	defer server.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "existing.bin")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Download(context.Background(), Options{URL: server.URL + "/file", OutputDir: dir, OutputFilename: "existing.bin"})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("error = %v", err)
	}
	assertContents(t, path, "original")
	assertNoPartFiles(t, dir)
}

func TestDestinationAppearingDuringDownloadIsPreserved(t *testing.T) {
	dir := t.TempDir()
	finalPath := filepath.Join(dir, "race.bin")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		if err := os.WriteFile(finalPath, []byte("created by another process"), 0o644); err != nil {
			t.Error(err)
			return
		}
		fmt.Fprint(w, "download bytes")
	}))
	defer server.Close()
	_, err := Download(context.Background(), Options{URL: server.URL + "/file", OutputDir: dir, OutputFilename: "race.bin"})
	if err == nil {
		t.Fatal("download overwrote a destination created during transfer")
	}
	assertContents(t, finalPath, "created by another process")
	assertNoPartFiles(t, dir)
}

func TestInterruptedDownloadCleansTemporaryFile(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := Download(ctx, Options{URL: server.URL + "/slow", OutputDir: dir})
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("download did not stop")
	}
	assertNoPartFiles(t, dir)
}

func TestInvalidOutputDirectory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "payload")
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(file, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Download(context.Background(), Options{URL: server.URL + "/file", OutputDir: file})
	if err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("error = %v", err)
	}
	assertContents(t, file, "keep")
}

func TestCopyErrorMessages(t *testing.T) {
	err := copyError(context.Background(), fmt.Errorf("write: %w", syscall.ENOSPC), 0, 10)
	if err == nil || !strings.Contains(err.Error(), "insufficient disk space") {
		t.Fatalf("ENOSPC error = %v", err)
	}
	err = copyError(context.Background(), io.ErrUnexpectedEOF, 3, 10)
	if err == nil || !strings.Contains(err.Error(), "3 of 10 bytes") {
		t.Fatalf("EOF error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := copyError(ctx, syscall.ENOSPC, 0, 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
}

func TestFinalPermissions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "permissions")
	}))
	defer server.Close()
	dir := t.TempDir()
	path, err := Download(context.Background(), Options{URL: server.URL + "/file", OutputDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("permissions = %04o", info.Mode().Perm())
	}
}

func TestPublishCleanupFailureIsWarning(t *testing.T) {
	dir := t.TempDir()
	tempPath := filepath.Join(dir, ".fetchly-test.part")
	finalPath := filepath.Join(dir, "result")
	if err := os.WriteFile(tempPath, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	var warning string
	err := publishFile(tempPath, finalPath, finalPath, os.Link, func(string) error { return syscall.EPERM }, func(message string) {
		warning = message
	})
	if err != nil {
		t.Fatal(err)
	}
	assertContents(t, finalPath, "data")
	assertContents(t, tempPath, "data")
	if !strings.Contains(warning, tempPath) {
		t.Fatalf("warning = %q", warning)
	}
}

func assertContents(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("contents = %q, want %q", got, want)
	}
}

func assertNoPartFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".fetchly-") && strings.HasSuffix(entry.Name(), ".part") {
			t.Fatalf("temporary file remains: %s", entry.Name())
		}
	}
}
