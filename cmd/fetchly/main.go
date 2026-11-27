package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/kruxe-Sx0d/fetchly/internal/downloader"
)

var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("fetchly", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "Print version information")
	outputDir := fs.String("d", ".", "Destination directory")
	outputName := fs.String("o", "", "Destination filename (not a path)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: fetchly [options] URL")
		fmt.Fprintln(stderr, "\nOptions:")
		fs.PrintDefaults()
		fmt.Fprintln(stderr, "\nAll options must appear before the URL. Only one URL is accepted.")
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *showVersion {
		fmt.Fprintf(stdout, "fetchly %s\n", version)
		return 0
	}
	if fs.NArg() != 1 {
		if fs.NArg() == 0 {
			fmt.Fprintln(stderr, "fetchly: missing URL")
		} else {
			fmt.Fprintln(stderr, "fetchly: expected exactly one URL; all options must appear before the URL")
		}
		fs.Usage()
		return 2
	}
	outputNameSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "o" {
			outputNameSet = true
		}
	})
	if outputNameSet {
		if err := downloader.ValidateOutputFilename(*outputName); err != nil {
			fmt.Fprintf(stderr, "fetchly: invalid -o filename: %v\n", err)
			fs.Usage()
			return 2
		}
	}
	if _, err := downloader.ParseURL(fs.Arg(0)); err != nil {
		fmt.Fprintf(stderr, "fetchly: %v\n", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	go func() {
		<-ctx.Done()
		stop()
	}()

	opts := downloader.Options{
		URL:            fs.Arg(0),
		OutputDir:      *outputDir,
		OutputFilename: *outputName,
		Progress:       downloader.ProgressHandler(stderr, stderrIsTerminal(stderr)),
		Warning: func(message string) {
			fmt.Fprintf(stderr, "Warning: %s\n", message)
		},
	}

	_, err := downloader.Download(ctx, opts)
	code := downloadExitCode(ctx, err)
	if err != nil {
		if code == 130 {
			fmt.Fprintln(stderr, "fetchly: interrupted")
		} else {
			fmt.Fprintf(stderr, "fetchly: %v\n", err)
		}
	}
	return code
}

func downloadExitCode(ctx context.Context, err error) int {
	if err == nil {
		return 0
	}
	if ctx.Err() != nil {
		return 130
	}
	return classifyError(err)
}

func classifyError(err error) int {
	if errors.Is(err, downloader.ErrInvalidURL) || errors.Is(err, downloader.ErrInvalidFilename) {
		return 2
	}
	return 1
}
