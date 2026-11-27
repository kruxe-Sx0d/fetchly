# Fetchly

Simple downloads. Clean execution.

Fetchly is an early-stage, Go-based command-line download manager for Linux. It downloads one HTTP or HTTPS URL at a time using only the Go standard library.

> **Filesystem requirement:** Fetchly v0.1.0 publishes completed downloads with a hard link (`os.Link`) so it can never overwrite an existing destination. The destination filesystem must support hard links. Common FAT/exFAT filesystems and some network mounts do not. Fetchly deliberately does **not** fall back to `os.Rename`, because preserving the no-overwrite guarantee is more important than supporting every filesystem in this release.

## Features

- HTTP and HTTPS downloads, with at most 10 redirects
- Explicit identity content encoding and Content-Length integrity checks
- Automatic filenames from Content-Disposition or the URL, with sanitization
- Custom destination directory and filename
- Unique temporary files and safe, no-overwrite publication
- Cancellation and temporary-file cleanup on Ctrl+C or SIGTERM
- Progress, average speed, and ETA on a terminal
- Concise completion output when stderr is redirected
- Clear errors and conventional exit codes
- No third-party Go dependencies

## Requirements

- Linux with procfs mounted at `/proc`
- Go 1.22 or newer to build from source
- A destination filesystem that supports hard links

## Build

```bash
git clone https://github.com/kruxe-Sx0d/fetchly.git
cd fetchly
make build VERSION=v0.1.0
```

The binary is written to `bin/fetchly`. Move or copy it to a directory on your `PATH` if desired.

A direct `go build` or `go run` uses the default version string `dev`; the Makefile injects `VERSION` with Go linker flags.

## Usage

```bash
fetchly [options] URL
```

**All options must appear before the URL.** Go's standard `flag` package stops parsing at the first positional argument. Only one URL is accepted per invocation.

```bash
# Download into the current directory
fetchly https://example.com/file.zip

# Choose a destination directory
fetchly -d ~/Downloads https://example.com/file.zip

# Choose a filename, not a path
fetchly -o archive.zip https://example.com/file.zip

# Combine directory and filename
fetchly -d ~/Downloads -o archive.zip https://example.com/file.zip

# Help and version
fetchly --help
fetchly --version
```

These examples are rejected:

```bash
fetchly https://example.com/file.zip -d ~/Downloads
fetchly -o ../archive.zip https://example.com/file.zip
```

### Options

| Option | Description |
|---|---|
| `-d directory` | Destination directory; defaults to the current directory. Missing directories are created. |
| `-o filename` | Single destination filename without directory components. |
| `-version` | Print `fetchly <version>` and exit. |
| `-h`, `-help`, `--help` | Print usage and exit. |

### Example output

Live progress is written to stderr and updated approximately every 200 milliseconds when stderr is a terminal:

```text
Downloading: ubuntu.iso
[====================----------] 65% | 1.56 GB / 2.40 GB | Speed 12.8 MB/s | ETA 01:05
Downloaded: ubuntu.iso (2.40 GB)
```

When the server does not provide a usable Content-Length, Fetchly shows downloaded bytes and speed, labels the total as unknown, and does not invent a percentage or ETA. Redirected or piped stderr receives no animated progress or terminal control sequences, only a concise completion summary.

## File behavior

- Existing destination files are never overwritten or renamed automatically.
- The output directory is opened once; temporary-file creation and publication use that directory descriptor rather than resolving the destination again.
- Downloads are written into a private `0700` `.fetchly-tmp-*` directory, opened without following symlinks and verified as process-owned, with a visible `.fetchly-*.part` hard-link entry in the destination.
- The private directory descriptor anchors permission changes and publication, so replacing or renaming temporary paths cannot redirect them.
- The temporary file is removed after failure or interruption.
- A successful download is checked for truncation, closed, and set to exact permissions `0644` before publication. `Chmod` sets these bits directly; the process umask is not applied to them.
- Publication uses `os.Link`, which fails if the destination already exists, including a file created by another process during the download.
- If hard links are unsupported, Fetchly returns an error and removes the temporary file. It never falls back to an overwriting rename.
- If publication succeeds but removing the temporary directory entry fails, Fetchly reports a warning with the leftover path and still treats the download as successful.

## Errors and exit codes

| Code | Meaning |
|---|---|
| `0` | Successful download, help, or version |
| `1` | Download, network, HTTP, or filesystem failure |
| `2` | Invalid arguments or usage |
| `130` | Interrupted by Ctrl+C or SIGTERM |

Fetchly accepts only final HTTP `200 OK` responses. Error pages, `204 No Content`, `206 Partial Content`, non-identity Content-Encoding, incomplete responses, and Content-Length mismatches are failures. A `200 OK` response with zero content bytes is a valid empty file.

The first interrupt cancels the request and restores default signal handling. A second interrupt can terminate the process immediately if cleanup is still running.

## Project structure

```text
fetchly/
├── cmd/fetchly/           CLI, signals, and exit codes
├── internal/downloader/   HTTP, files, filenames, and progress
├── go.mod
├── README.md
├── LICENSE
├── .gitignore
└── Makefile
```

## Development

```bash
make test
make vet
make build VERSION=v0.1.0
```

Tests use local HTTP and HTTPS test servers and do not require external websites.

## Limitations

- The destination filesystem must support hard links. FAT/exFAT and some network mounts may not work.
- There is no fallback to `os.Rename`; the no-overwrite guarantee takes priority.
- Resume and multi-connection downloads are not supported.
- Concurrent downloads and download queues are not supported.
- ETA uses average speed (`downloaded bytes / elapsed time`), so it may react slowly to sudden speed changes.
- Authentication, proxy configuration, speed limiting, scheduling, and GUI/TUI interfaces are outside v0.1.0.

## License

MIT. Replace the marked copyright placeholders in [LICENSE](LICENSE) with the actual copyright holder and year before distribution.
