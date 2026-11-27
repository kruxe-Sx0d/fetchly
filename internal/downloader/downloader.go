package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"
)

var (
	ErrInvalidURL      = errors.New("invalid URL")
	ErrInvalidFilename = errors.New("invalid filename")
)

type Options struct {
	URL            string
	OutputDir      string
	OutputFilename string
	Progress       func(Progress)
	Warning        func(string)
}

type Progress struct {
	Filename   string
	Downloaded int64
	Total      int64
	Elapsed    time.Duration
	Complete   bool
}

func Download(ctx context.Context, opts Options) (string, error) {
	return download(ctx, opts, newHTTPClient())
}

func download(ctx context.Context, opts Options, client *http.Client) (string, error) {
	parsed, err := ParseURL(opts.URL)
	if err != nil {
		return "", err
	}
	if opts.OutputFilename != "" {
		if err := ValidateOutputFilename(opts.OutputFilename); err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalidFilename, err)
		}
	}

	dir := opts.OutputDir
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("cannot create output directory %q: %w", dir, err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("cannot access output directory %q: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("output path %q is not a directory", dir)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "Fetchly/0.1.0")

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("download request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: server returned %s", resp.Status)
	}
	encoding := strings.TrimSpace(resp.Header.Get("Content-Encoding"))
	if encoding != "" && !strings.EqualFold(encoding, "identity") {
		return "", fmt.Errorf("unsupported Content-Encoding %q; Fetchly requires identity encoding", encoding)
	}

	filename := opts.OutputFilename
	if filename == "" {
		filenameURL := parsed
		if resp.Request != nil && resp.Request.URL != nil {
			filenameURL = resp.Request.URL
		}
		filename = filenameFromResponse(resp.Header.Get("Content-Disposition"), filenameURL)
	}
	finalPath := joinPath(dir, filename)
	temp, err := os.CreateTemp(dir, ".fetchly-*.part")
	if err != nil {
		return "", fmt.Errorf("cannot create temporary file in %q: %w", dir, err)
	}
	tempPath := temp.Name()
	closed := false
	published := false
	defer func() {
		if !closed {
			_ = temp.Close()
		}
		if !published {
			_ = os.Remove(tempPath)
		}
	}()

	total := resp.ContentLength
	var progress *progressReader
	if opts.Progress != nil {
		progress = newProgressReader(resp.Body, ctx, filename, total, opts.Progress)
		progress.report(progress.snapshot(time.Now(), false))
	}

	var written int64
	if progress != nil {
		written, err = io.Copy(temp, progress)
	} else {
		written, err = io.Copy(temp, &contextReader{ctx: ctx, reader: resp.Body})
	}
	if err != nil {
		return "", copyError(ctx, err, written, total)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if total >= 0 && written != total {
		return "", fmt.Errorf("incomplete download: received %d of %d bytes", written, total)
	}

	err = temp.Close()
	closed = true
	if err != nil {
		return "", fmt.Errorf("cannot close temporary file: %w", err)
	}
	if err := os.Chmod(tempPath, 0o644); err != nil {
		return "", fmt.Errorf("cannot set downloaded file permissions: %w", err)
	}
	if err := publishFile(tempPath, finalPath, os.Link, os.Remove, opts.Warning); err != nil {
		return "", err
	}
	published = true
	if opts.Progress != nil {
		progress.finish()
	}
	return finalPath, nil
}

func copyError(ctx context.Context, err error, written, total int64) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, syscall.ENOSPC) {
		return errors.New("insufficient disk space while writing download")
	}
	if total >= 0 && errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("incomplete download: received %d of %d bytes: %w", written, total, err)
	}
	return fmt.Errorf("failed to read download: %w", err)
}

func publishFile(tempPath, finalPath string, link func(string, string) error, remove func(string) error, warning func(string)) error {
	if err := link(tempPath, finalPath); err != nil {
		if errors.Is(err, syscall.EXDEV) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS) {
			return fmt.Errorf("cannot publish %q: destination filesystem does not support hard links", finalPath)
		}
		return fmt.Errorf("cannot publish %q without overwriting an existing file: %w", finalPath, err)
	}
	if err := remove(tempPath); err != nil && warning != nil {
		warning(fmt.Sprintf("download published, but temporary file could not be removed: %s", tempPath))
	}
	return nil
}

func newHTTPClient() *http.Client {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 10 {
				return errors.New("stopped after 10 redirects")
			}
			if !strings.EqualFold(req.URL.Scheme, "http") && !strings.EqualFold(req.URL.Scheme, "https") {
				return errors.New("redirect to unsupported protocol")
			}
			return nil
		},
	}
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
