# Fetchly

A simple command-line download manager for Linux, written in Go. It downloads one HTTP/HTTPS link at a time and uses only the Go standard library (no third-party packages).

This is an early version (v0.1.0) and I made it mainly to practice Go and learn how downloads, files, and signals work.

## Features

- Downloads from HTTP and HTTPS links (up to 10 redirects)
- Gets the filename automatically from the server or the URL
- Choose your own folder and filename
- Never overwrites an existing file
- Shows progress, speed, and ETA in the terminal
- Press Ctrl+C to cancel, and the temporary file is cleaned up
- Clear error messages and normal exit codes

## Requirements

- Linux (with `/proc` mounted)
- Go 1.22 or newer
- A filesystem that supports hard links (see Notes below)

## Build

```bash
git clone https://github.com/kruxe-Sx0d/fetchly.git
cd fetchly
make build VERSION=v0.1.0
```

The binary will be created at `bin/fetchly`. You can copy it to a folder in your `PATH` if you want.

## Usage

```bash
fetchly [options] URL
```

Examples:

```bash
# download into the current folder
fetchly https://example.com/file.zip

# choose a folder
fetchly -d ~/Downloads https://example.com/file.zip

# choose a filename
fetchly -o archive.zip https://example.com/file.zip

# both
fetchly -d ~/Downloads -o archive.zip https://example.com/file.zip

# help and version
fetchly --help
fetchly --version
```

**Important:** options must come **before** the URL, and only one URL is allowed. These will NOT work:

```bash
fetchly https://example.com/file.zip -d ~/Downloads
fetchly -o ../archive.zip https://example.com/file.zip
```

(`-o` only takes a filename, not a path.)

## Options

| Option | Description |
|---|---|
| `-d directory` | Where to save the file (default: current folder). Created if missing. |
| `-o filename` | Name of the file (no folders in it). |
| `-version` | Show the version |
| `-h`, `-help` | Show help |

## Example output

```
Downloading: ubuntu.iso
[====================----------] 65% | 1.56 GB / 2.40 GB | Speed 12.8 MB/s | ETA 01:05
Downloaded: ubuntu.iso (2.40 GB)
```

If the server doesn't send the file size, Fetchly shows only the downloaded size and speed (no percentage or ETA).

## How it handles files

- It downloads into a temporary hidden folder first, then moves the file to the final place when it is complete.
- If a file with the same name already exists, it stops with an error instead of replacing it.
- If the download fails or you press Ctrl+C, the temporary file is removed.
- To publish the file safely, it uses a hard link (`os.Link`) instead of rename, because a hard link fails if the destination already exists.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success (or help/version) |
| 1 | Download, network, or file error |
| 2 | Wrong arguments |
| 130 | Stopped with Ctrl+C or SIGTERM |

Only a final `200 OK` response is accepted. Error pages, partial content (206), and incomplete downloads count as failures.

## Project structure

```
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

The tests use local test servers, so they don't need internet.

## Limitations

- The destination must support hard links. FAT/exFAT and some network drives may not work.
- No resume support and no multi-connection downloads
- No download queue (one URL at a time)
- ETA is based on the average speed, so it reacts slowly when the speed changes
- No authentication, proxy settings, or speed limit yet

## License

MIT
