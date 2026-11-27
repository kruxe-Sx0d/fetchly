package downloader

import (
	"context"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

const progressInterval = 200 * time.Millisecond

type progressReader struct {
	ctx      context.Context
	reader   io.Reader
	filename string
	total    int64
	written  int64
	started  time.Time
	lastDraw time.Time
	report   func(Progress)
}

func newProgressReader(reader io.Reader, ctx context.Context, filename string, total int64, report func(Progress)) *progressReader {
	now := time.Now()
	return &progressReader{
		ctx:      ctx,
		reader:   reader,
		filename: filename,
		total:    total,
		started:  now,
		lastDraw: now,
		report:   report,
	}
}

func (r *progressReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(p)
	r.written += int64(n)
	now := time.Now()
	if now.Sub(r.lastDraw) >= progressInterval {
		r.report(r.snapshot(now, false))
		r.lastDraw = now
	}
	return n, err
}

func (r *progressReader) finish() {
	r.report(r.snapshot(time.Now(), true))
}

func (r *progressReader) fail() {
	r.report(Progress{
		Filename:   r.filename,
		Downloaded: r.written,
		Total:      r.total,
		Elapsed:    time.Since(r.started),
		Failed:     true,
	})
}

func (r *progressReader) snapshot(now time.Time, complete bool) Progress {
	return Progress{
		Filename:   r.filename,
		Downloaded: r.written,
		Total:      r.total,
		Elapsed:    now.Sub(r.started),
		Complete:   complete,
	}
}

func ProgressHandler(w io.Writer, interactive bool) func(Progress) {
	started := false
	return func(progress Progress) {
		if progress.Failed {
			if interactive && started {
				fmt.Fprint(w, "\r\x1b[K\n")
			}
			return
		}
		if progress.Complete {
			if interactive {
				fmt.Fprintf(w, "\r\x1b[KDownloaded: %s (%s)\n", progress.Filename, formatBytes(progress.Downloaded))
			} else {
				fmt.Fprintf(w, "Downloaded: %s (%s)\n", progress.Filename, formatBytes(progress.Downloaded))
			}
			return
		}
		if !interactive {
			return
		}
		if !started {
			fmt.Fprintf(w, "Downloading: %s\n", progress.Filename)
			started = true
		}
		fmt.Fprintf(w, "\r\x1b[K%s", formatProgress(progress))
	}
}

func formatProgress(progress Progress) string {
	speed := measurableSpeed(progress)
	var size, eta string
	if progress.Total >= 0 {
		percent := 0.0
		if progress.Total > 0 {
			percent = float64(progress.Downloaded) / float64(progress.Total) * 100
		}
		percent = math.Max(0, math.Min(100, percent))
		size = fmt.Sprintf("%s / %s", formatBytes(progress.Downloaded), formatBytes(progress.Total))
		if speed > 0 {
			remaining := progress.Total - progress.Downloaded
			eta = fmt.Sprintf(" | ETA %s", formatETA(time.Duration(float64(remaining)/speed*float64(time.Second))))
		}
		return fmt.Sprintf("[%s] %.0f%% | %s | Speed %s%s", progressBar(percent), percent, size, formatSpeed(speed), eta)
	}
	size = fmt.Sprintf("%s (total unknown)", formatBytes(progress.Downloaded))
	return fmt.Sprintf("[%s] | %s | Speed %s", strings.Repeat("?", 30), size, formatSpeed(speed))
}

func measurableSpeed(progress Progress) float64 {
	if progress.Downloaded == 0 || progress.Elapsed < 100*time.Millisecond {
		return 0
	}
	return float64(progress.Downloaded) / progress.Elapsed.Seconds()
}

func progressBar(percent float64) string {
	filled := int(percent / 100 * 30)
	return strings.Repeat("=", filled) + strings.Repeat("-", 30-filled)
}

func formatSpeed(speed float64) string {
	if speed <= 0 {
		return "-"
	}
	units := []string{"B/s", "KB/s", "MB/s", "GB/s"}
	value := speed
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%.0f %s", value, units[unit])
	}
	return fmt.Sprintf("%s %s", formatDecimal(value), units[unit])
}

func formatBytes(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	units := []string{"KB", "MB", "GB"}
	value := float64(bytes) / 1024
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	return formatDecimal(value) + " " + units[unit]
}

func formatDecimal(value float64) string {
	formatted := strconv.FormatFloat(value, 'f', 2, 64)
	return strings.TrimRight(strings.TrimRight(formatted, "0"), ".")
}

func formatETA(duration time.Duration) string {
	seconds := int64(math.Ceil(duration.Seconds()))
	if seconds < 0 {
		seconds = 0
	}
	hours := seconds / 3600
	minutes := (seconds % 3600) / 60
	secs := seconds % 60
	if hours > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", hours, minutes, secs)
	}
	return fmt.Sprintf("%02d:%02d", minutes, secs)
}
