package upgrade

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

const (
	defaultDialTimeout           = 15 * time.Second
	defaultTLSHandshakeTimeout   = 15 * time.Second
	defaultResponseHeaderTimeout = 30 * time.Second
	defaultIdleConnTimeout       = 90 * time.Second
	defaultStallTimeout          = 30 * time.Second
	progressBarWidth             = 24
	progressRefreshInterval      = 80 * time.Millisecond
	downloadChunkBytes           = 32 * 1024
	maxInitialDownloadAlloc      = 4 * 1024 * 1024
)

// newDefaultHTTPClient constructs an *http.Client with transport-level connection and
// response-header timeouts but no flat total request timeout, so large downloads succeed
// as long as data continues flowing.
func newDefaultHTTPClient() *http.Client {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   defaultDialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          10,
		IdleConnTimeout:       defaultIdleConnTimeout,
		TLSHandshakeTimeout:   defaultTLSHandshakeTimeout,
		ResponseHeaderTimeout: defaultResponseHeaderTimeout,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{Transport: transport}
}

type downloadOptions struct {
	accept       string
	limit        int64
	stallTimeout time.Duration
	progressOut  io.Writer
	label        string
	forceTTY     bool
}

func httpGetBytes(client *http.Client, url, accept string, limit int64, stallTimeout time.Duration) ([]byte, error) {
	return httpGetWithProgress(client, url, downloadOptions{
		accept:       accept,
		limit:        limit,
		stallTimeout: stallTimeout,
	})
}

func httpGetWithProgress(client *http.Client, url string, cfg downloadOptions) ([]byte, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "slophound-upgrade")
	if cfg.accept != "" {
		req.Header.Set("Accept", cfg.accept)
	}

	var stalled atomic.Bool
	var stallTimer *time.Timer
	resetStall := func() {
		if stallTimer != nil {
			stallTimer.Reset(cfg.stallTimeout)
		}
	}
	if cfg.stallTimeout > 0 {
		stallTimer = time.AfterFunc(cfg.stallTimeout, func() {
			stalled.Store(true)
			cancel()
		})
		defer stallTimer.Stop()
	}

	resp, err := client.Do(req)
	if err != nil {
		if stalled.Load() {
			return nil, fmt.Errorf("download stalled after %s waiting for response", cfg.stallTimeout)
		}
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	if cfg.limit > 0 && resp.ContentLength > cfg.limit {
		return nil, fmt.Errorf("payload exceeds %d byte limit", cfg.limit)
	}

	resetStall()

	var prog *progressRenderer
	if cfg.progressOut != nil && cfg.progressOut != io.Discard {
		label := strings.TrimSpace(cfg.label)
		if label == "" {
			label = "release archive"
		}
		prog = newProgressRenderer(cfg.progressOut, label, resp.ContentLength, cfg.forceTTY || isTerminalWriter(cfg.progressOut))
		prog.start()
	}

	var buf bytes.Buffer
	if prealloc := initialDownloadPrealloc(resp.ContentLength, cfg.limit); prealloc > 0 {
		buf.Grow(prealloc)
	}

	chunk := make([]byte, downloadChunkBytes)
	var totalRead int64
	for {
		n, readErr := resp.Body.Read(chunk)
		if n > 0 {
			resetStall()
			totalRead += int64(n)
			if cfg.limit > 0 && totalRead > cfg.limit {
				if prog != nil {
					prog.abort()
				}
				return nil, fmt.Errorf("payload exceeds %d byte limit", cfg.limit)
			}
			_, _ = buf.Write(chunk[:n])
			if prog != nil {
				prog.update(totalRead)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			if prog != nil {
				prog.abort()
			}
			if stalled.Load() {
				return nil, fmt.Errorf("download stalled after %s with no data received", cfg.stallTimeout)
			}
			return nil, readErr
		}
	}

	if prog != nil {
		prog.finish(totalRead)
	}
	return buf.Bytes(), nil
}

type progressRenderer struct {
	w           io.Writer
	label       string
	total       int64
	tty         bool
	startedAt   time.Time
	lastRender  time.Time
	frame       int
	dirtyTTY    bool
	maxTTYWidth int
}

func newProgressRenderer(w io.Writer, label string, total int64, tty bool) *progressRenderer {
	return &progressRenderer{
		w:         w,
		label:     label,
		total:     total,
		tty:       tty,
		startedAt: time.Now(),
	}
}

func (p *progressRenderer) start() {
	if p.tty {
		p.renderTTY(0, false)
		return
	}
	if p.total > 0 {
		fmt.Fprintf(p.w, "Downloading %s (%s)...\n", p.label, formatByteSize(p.total))
	} else {
		fmt.Fprintf(p.w, "Downloading %s...\n", p.label)
	}
}

func (p *progressRenderer) update(done int64) {
	if !p.tty {
		return
	}
	now := time.Now()
	if !p.lastRender.IsZero() && now.Sub(p.lastRender) < progressRefreshInterval {
		return
	}
	p.lastRender = now
	p.renderTTY(done, false)
}

func (p *progressRenderer) finish(done int64) {
	if p.tty {
		p.renderTTY(done, true)
		return
	}
	fmt.Fprintf(p.w, "Downloaded %s (%s, %s/s)\n", p.label, formatByteSize(done), formatSpeed(done, time.Since(p.startedAt)))
}

func (p *progressRenderer) abort() {
	if p.tty && p.dirtyTTY {
		_, _ = io.WriteString(p.w, "\n")
		p.dirtyTTY = false
	}
}

func (p *progressRenderer) renderTTY(done int64, final bool) {
	speed := formatSpeed(done, time.Since(p.startedAt))
	var content string
	if p.total > 0 {
		pct := int((done * 100) / p.total)
		if final || pct > 100 {
			pct = 100
		}
		bar := formatProgressBar(done, p.total, progressBarWidth)
		content = fmt.Sprintf("Downloading %s [%s] %3d%%  %s/%s  %s/s",
			p.label, bar, pct, formatByteSize(done), formatByteSize(p.total), speed)
	} else if final {
		content = fmt.Sprintf("Downloaded %s (%s, %s/s)",
			p.label, formatByteSize(done), speed)
	} else {
		bar := formatIndeterminateBar(p.frame, progressBarWidth)
		p.frame++
		content = fmt.Sprintf("Downloading %s [%s]  %s  %s/s",
			p.label, bar, formatByteSize(done), speed)
	}
	if len(content) > p.maxTTYWidth {
		p.maxTTYWidth = len(content)
	}
	pad := ""
	if len(content) < p.maxTTYWidth {
		pad = strings.Repeat(" ", p.maxTTYWidth-len(content))
	}
	line := "\r" + content + pad
	if final {
		line += "\n"
		p.dirtyTTY = false
	} else {
		p.dirtyTTY = true
	}
	_, _ = io.WriteString(p.w, line)
}

func initialDownloadPrealloc(contentLength, limit int64) int {
	if contentLength <= 0 {
		return 0
	}
	n := contentLength
	if limit > 0 && n > limit {
		n = limit
	}
	if n > maxInitialDownloadAlloc {
		n = maxInitialDownloadAlloc
	}
	return int(n)
}

func formatProgressBar(done, total int64, width int) string {
	if width <= 0 {
		return ""
	}
	if total <= 0 {
		return strings.Repeat("-", width)
	}
	if done < 0 {
		done = 0
	}
	if done > total {
		done = total
	}
	filled := int((done * int64(width)) / total)
	if filled >= width {
		return strings.Repeat("=", width)
	}
	if filled == 0 {
		if done > 0 {
			return ">" + strings.Repeat("-", width-1)
		}
		return strings.Repeat("-", width)
	}
	return strings.Repeat("=", filled-1) + ">" + strings.Repeat("-", width-filled)
}

func formatIndeterminateBar(frame, width int) string {
	if width < 5 {
		return strings.Repeat("=", width)
	}
	span := width - 3
	pos := frame % (span * 2)
	if pos >= span {
		pos = span*2 - pos - 1
	}
	return strings.Repeat(" ", pos) + "<=>" + strings.Repeat(" ", span-pos)
}

func formatByteSize(n int64) string {
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case n < kib:
		return fmt.Sprintf("%d B", n)
	case n < mib:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(kib))
	case n < gib:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(mib))
	default:
		return fmt.Sprintf("%.2f GiB", float64(n)/float64(gib))
	}
}

func formatSpeed(done int64, elapsed time.Duration) string {
	if elapsed <= 0 || done <= 0 {
		return "0 B"
	}
	secs := elapsed.Seconds()
	if secs < 0.001 {
		secs = 0.001
	}
	return formatByteSize(int64(float64(done) / secs))
}

func isTerminalWriter(w io.Writer) bool {
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}
