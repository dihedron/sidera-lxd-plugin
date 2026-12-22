package version

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dihedron/sidereal-lxd-plugin/pkg/metadata"
)

var (
	current = regexp.MustCompile(`Current Version\s+: 3\.4\.6\n`)
	unknown = regexp.MustCompile(`Latest Version\s+: unknown \(`)
)

// server answers every request with body and status, and counts them.
func server(t *testing.T, status int, body string) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if r.UserAgent() != "sidereal-lxd" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("the request carries %q, %v", r.UserAgent(), r.Header)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	was := releaseURL
	releaseURL = s.URL
	t.Cleanup(func() { releaseURL = was })
	return &n
}

// output runs the command as version 3.4.6 and gives what it prints and logs.
func output(t *testing.T, cmd Version) (string, string) {
	t.Helper()
	was := metadata.Version
	metadata.Version = "3.4.6"
	t.Cleanup(func() { metadata.Version = was })
	var out, log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	cmd.out = &out
	if err := cmd.Execute(nil); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	return out.String(), log.String()
}

// AC-9: without -u there is no request, and the entry is Current Version.
func TestNoCheckByDefault(t *testing.T) {
	n := server(t, 200, `{"tag_name":"v3.4.7"}`)
	for _, verbose := range []bool{false, true} {
		out, _ := output(t, Version{Verbose: verbose})
		if strings.Contains(out, "available") || strings.Contains(out, "Latest") {
			t.Errorf("verbose %v: %q", verbose, out)
		}
		if verbose && (!current.MatchString(out) || strings.Contains(out, "  - Version ")) {
			t.Errorf("the entry: %q", out)
		}
	}
	if n.Load() != 0 {
		t.Errorf("%d requests", n.Load())
	}
}

// AC-10, AC-11.
func TestCheck(t *testing.T) {
	for _, c := range []struct{ tag, note, latest string }{
		{"v3.4.7", " (3.4.7 available)", "3.4.7"},
		{"3.5.0", " (3.5.0 available)", "3.5.0"},
		{"v3.4.6", "", "3.4.6"},
		{"v3.4.5", "", "3.4.5"},
	} {
		server(t, 200, fmt.Sprintf(`{"tag_name":%q,"name":"x"}`, c.tag))
		out, log := output(t, Version{CheckForUpdates: true})
		line := strings.TrimSpace(out)
		if strings.Contains(line, "\n") || c.note != "" && !strings.HasSuffix(line, c.note) || c.note == "" && strings.Contains(line, "available") {
			t.Errorf("%s: compact %q", c.tag, out)
		}
		out, _ = output(t, Version{CheckForUpdates: true, Verbose: true})
		cur, lat := strings.Index(out, "Current Version"), strings.Index(out, "Latest Version")
		if cur < 0 || lat < cur || !regexp.MustCompile(`Latest Version\s+: `+regexp.QuoteMeta(c.latest)+"\n").MatchString(out) || strings.Contains(out[cur:lat], "Major") {
			t.Errorf("%s: verbose %q", c.tag, out)
		}
		if log != "" {
			t.Errorf("a successful check logged %q", log)
		}
	}
}

// AC-12, AC-13: whatever goes wrong, the command succeeds, warns and says so.
func TestCheckFails(t *testing.T) {
	huge := `{"tag_name":"v3.4.7","body":"` + strings.Repeat("x", 1100<<10) + `"}`
	for name, c := range map[string]struct {
		status int
		body   string
	}{
		"403":        {403, `{"message":"rate limit"}`},
		"500":        {500, ``},
		"not json":   {200, `<html>`},
		"huge":       {200, huge},
		"no tag":     {200, `{}`},
		"short":      {200, `{"tag_name":"3.4"}`},
		"rc":         {200, `{"tag_name":"3.4.7-rc1"}`},
		"markup":     {200, `{"tag_name":"<script>"}`},
		"escape":     {200, `{"tag_name":"v3.4.7\u001b[31m"}`},
		"redirected": {302, ``},
	} {
		server(t, c.status, c.body)
		out, log := output(t, Version{CheckForUpdates: true})
		if strings.Contains(out, "available") || strings.Contains(out, "\x1b") || strings.Contains(out, "<script>") {
			t.Errorf("%s: compact %q", name, out)
		}
		out, _ = output(t, Version{CheckForUpdates: true, Verbose: true})
		if !unknown.MatchString(out) || strings.Contains(out, "\x1b") || strings.Contains(out, "<script>") || strings.Contains(out, "rc1") {
			t.Errorf("%s: verbose %q", name, out)
		}
		if !strings.Contains(log, "level=WARN") || strings.Contains(log, "\x1b") {
			t.Errorf("%s: log %q", name, log)
		}
	}
	// a server that is down
	releaseURL = "http://127.0.0.1:1"
	if out, log := output(t, Version{CheckForUpdates: true, Verbose: true}); !strings.Contains(out, "unknown (") || !strings.Contains(log, "WARN") {
		t.Errorf("a server that is down: %q, %q", out, log)
	}
}

// the answer of a release with many assets (the real one is 68 KB) is read
func TestCheckBigAnswer(t *testing.T) {
	server(t, 200, `{"tag_name":"v3.4.7","body":"`+strings.Repeat("x", 200<<10)+`"}`)
	if out, _ := output(t, Version{CheckForUpdates: true}); !strings.Contains(out, "(3.4.7 available)") {
		t.Errorf("%q", out)
	}
}

// AC-12: a slow server costs the timeout, no more.
func TestCheckTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	t.Cleanup(slow.Close)
	releaseURL, timeout = slow.URL, 100*time.Millisecond
	t.Cleanup(func() {
		releaseURL, timeout = "https://api.github.com/repos/dihedron/sidereal-lxd-plugin/releases/latest", 5*time.Second
	})
	start := time.Now()
	out, _ := output(t, Version{CheckForUpdates: true, Verbose: true})
	if time.Since(start) > 2*time.Second || !strings.Contains(out, "unknown (") {
		t.Errorf("after %v: %q", time.Since(start), out)
	}
}

// AC-14: PrintFull writes to the writer it is given.
func TestPrintFullWriter(t *testing.T) {
	var b bytes.Buffer
	metadata.PrintFull(&b, "")
	if !strings.Contains(b.String(), "Current Version") {
		t.Errorf("%q", b.String())
	}
}

func TestLatestRefusesAnotherHost(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed a redirect") }))
	t.Cleanup(other.Close)
	n := server(t, 200, "")
	releaseURL = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	})).URL
	if _, err := latest(context.Background()); err == nil {
		t.Error("a redirect was followed")
	}
	_ = n
}
