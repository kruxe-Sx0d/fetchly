package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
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
	Failed     bool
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
	outputDirHandle, err := os.Open(dir)
	if err != nil {
		return "", fmt.Errorf("cannot open output directory %q: %w", dir, err)
	}
	defer outputDirHandle.Close()
	info, err := outputDirHandle.Stat()
	if err != nil {
		return "", fmt.Errorf("cannot access output directory %q: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("output path %q is not a directory", dir)
	}
	outputDirPath := filepath.Join("/proc/self/fd", strconv.Itoa(int(outputDirHandle.Fd())))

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
	finalLinkPath := filepath.Join(outputDirPath, filename)
	tempDir, err := os.MkdirTemp(outputDirPath, ".fetchly-tmp-")
	if err != nil {
		return "", fmt.Errorf("cannot create temporary directory in %q: %w", dir, err)
	}
	tempDirPath := filepath.Join(dir, filepath.Base(tempDir))
	tempDirHandle, err := openTempDirectory(tempDir)
	if err != nil {
		return "", fmt.Errorf("cannot open temporary directory securely: %w", err)
	}
	defer tempDirHandle.Close()

	privateDirPath := filepath.Join("/proc/self/fd", strconv.Itoa(int(tempDirHandle.Fd())))
	temp, err := os.CreateTemp(privateDirPath, ".fetchly-*.part")
	if err != nil {
		_ = removeTempDirectory(tempDirHandle, outputDirHandle)
		_ = tempDirHandle.Close()
		return "", fmt.Errorf("cannot create temporary file in %q: %w", dir, err)
	}
	tempName := filepath.Base(temp.Name())
	tempPath := filepath.Join(tempDirPath, tempName)
	// The descriptor keeps the source anchored if the temporary directory is renamed.
	safeTempPath := temp.Name()
	visiblePath := filepath.Join(dir, tempName)
	visibleLinkPath := filepath.Join(outputDirPath, tempName)
	if err := os.Link(safeTempPath, visibleLinkPath); err != nil {
		_ = temp.Close()
		_ = os.Remove(safeTempPath)
		_ = removeTempDirectory(tempDirHandle, outputDirHandle)
		_ = tempDirHandle.Close()
		return "", fmt.Errorf("cannot create temporary file in %q: %w", dir, err)
	}
	closed := false
	published := false
	defer func() {
		if !closed {
			_ = temp.Close()
		}
		if !published {
			_ = os.Remove(safeTempPath)
			_ = os.Remove(visibleLinkPath)
			_ = removeTempDirectory(tempDirHandle, outputDirHandle)
		}
	}()

	total := resp.ContentLength
	completed := false
	var progress *progressReader
	if opts.Progress != nil {
		progress = newProgressReader(resp.Body, ctx, filename, total, opts.Progress)
		progress.report(progress.snapshot(time.Now(), false))
		defer func() {
			if !completed {
				progress.fail()
			}
		}()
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
	if err := os.Chmod(safeTempPath, 0o644); err != nil {
		return "", fmt.Errorf("cannot set downloaded file permissions: %w", err)
	}
	warn := func(message string) {
		if opts.Warning != nil {
			opts.Warning(message)
		}
	}
	publishWarning := func(message string) {
		warn(strings.Replace(message, safeTempPath, tempPath, 1))
	}
	if err := publishFile(safeTempPath, finalPath, finalLinkPath, os.Link, os.Remove, publishWarning); err != nil {
		return "", err
	}
	published = true
	if err := os.Remove(visibleLinkPath); err != nil {
		warn(fmt.Sprintf("download published, but temporary file could not be removed: %s", visiblePath))
	}
	if err := removeTempDirectory(tempDirHandle, outputDirHandle); err != nil && !errors.Is(err, syscall.ENOTEMPTY) {
		warn(fmt.Sprintf("download published, but temporary directory could not be removed: %s", tempDirPath))
	}
	if opts.Progress != nil {
		completed = true
		progress.finish()
	}
	return finalPath, nil
}

func openTempDirectory(path string) (*os.File, error) {
	flags := syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, err := syscall.Open(path, flags, 0)
	if err != nil {
		return nil, err
	}
	handle := os.NewFile(uintptr(fd), path)
	info, err := handle.Stat()
	if err != nil {
		_ = handle.Close()
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0o077 != 0 {
		_ = handle.Close()
		return nil, errors.New("temporary directory is not a private process-owned directory")
	}
	if err := handle.Chmod(0o700); err != nil {
		_ = handle.Close()
		return nil, err
	}
	return handle, nil
}

func removeTempDirectory(handle, outputHandle *os.File) error {
	fdPath := filepath.Join("/proc/self/fd", strconv.Itoa(int(handle.Fd())))
	currentPath, err := os.Readlink(fdPath)
	if err != nil {
		return err
	}
	return removeTempDirectoryAt(outputHandle, currentPath)
}

const atRemoveDir = 0x200 // Linux AT_REMOVEDIR; syscall does not export this flag.

func removeTempDirectoryAt(outputHandle *os.File, currentPath string) error {
	if strings.HasSuffix(currentPath, " (deleted)") {
		return nil
	}
	parentPath := filepath.Dir(currentPath)
	flags := syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	parentFD, err := syscall.Open(parentPath, flags, 0)
	if err != nil {
		if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) {
			return nil
		}
		return err
	}
	parent := os.NewFile(uintptr(parentFD), parentPath)
	defer parent.Close()
	parentInfo, err := parent.Stat()
	if err != nil {
		return err
	}
	outputInfo, err := outputHandle.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(parentInfo, outputInfo) {
		return nil
	}
	name, err := syscall.BytePtrFromString(filepath.Base(currentPath))
	if err != nil {
		return err
	}
	_, _, errno := syscall.Syscall6(
		syscall.SYS_UNLINKAT,
		uintptr(parentFD),
		uintptr(unsafe.Pointer(name)),
		uintptr(atRemoveDir),
		0,
		0,
		0,
	)
	if errno != 0 {
		return errno
	}
	return nil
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

func publishFile(tempPath, finalPath, targetPath string, link func(string, string) error, remove func(string) error, warning func(string)) error {
	if err := link(tempPath, targetPath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("cannot publish %q: destination already exists", finalPath)
		}
		if errors.Is(err, syscall.EXDEV) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS) {
			return fmt.Errorf("cannot publish %q: destination filesystem does not support hard links", finalPath)
		}
		return fmt.Errorf("cannot publish %q: %w", finalPath, err)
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
