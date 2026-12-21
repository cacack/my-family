package updatecheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const releasesJSON = `[
	{"tag_name": "v0.28.0-rc.1", "html_url": "https://github.com/cacack/my-family/releases/tag/v0.28.0-rc.1", "prerelease": true},
	{"tag_name": "v0.27.0", "html_url": "https://github.com/cacack/my-family/releases/tag/v0.27.0"},
	{"tag_name": "v0.26.0", "html_url": "https://github.com/cacack/my-family/releases/tag/v0.26.0"}
]`

// page is a release page of the repository, named by an id.
func page(id string) string { return releasePages + "tag/" + id }

func TestNewest(t *testing.T) {
	tests := []struct {
		name     string
		running  string
		releases []release
		want     Result
	}{
		{
			name:    "newer stable release",
			running: "0.26.0",
			releases: []release{
				{TagName: "v0.26.0", HTMLURL: page("26")},
				{TagName: "v0.27.1", HTMLURL: page("271")},
				{TagName: "v0.27.0", HTMLURL: page("27")},
			},
			want: Result{State: StateAvailable, LatestVersion: "v0.27.1", URL: page("271")},
		},
		{
			name:     "running tag has its v",
			running:  "v0.26.0",
			releases: []release{{TagName: "v0.27.0", HTMLURL: page("27")}},
			want:     Result{State: StateAvailable, LatestVersion: "v0.27.0", URL: page("27")},
		},
		{
			name:     "release tag without its v",
			running:  "0.26.0",
			releases: []release{{TagName: "0.27.0", HTMLURL: page("27")}},
			want:     Result{State: StateAvailable, LatestVersion: "0.27.0", URL: page("27")},
		},
		{
			name:    "newer prerelease only",
			running: "0.26.0",
			releases: []release{
				{TagName: "v0.27.0", Prerelease: true},
				{TagName: "v0.28.0-rc.1"},
				{TagName: "v0.29.0", Draft: true},
				{TagName: "v0.26.0"},
			},
			want: Result{State: StateUpToDate},
		},
		{
			name:     "already newest",
			running:  "0.27.0",
			releases: []release{{TagName: "v0.26.0"}, {TagName: "v0.27.0"}},
			want:     Result{State: StateUpToDate},
		},
		{
			name:     "dev build",
			running:  "dev",
			releases: []release{{TagName: "v9.0.0", HTMLURL: page("9")}},
			want:     Result{State: StateUpToDate},
		},
		{
			name:     "malformed running version",
			running:  "not-a-version",
			releases: []release{{TagName: "v9.0.0"}},
			want:     Result{State: StateUpToDate},
		},
		{
			name:     "malformed tags are skipped",
			running:  "0.26.0",
			releases: []release{{TagName: "latest"}, {TagName: "v1.x"}, {TagName: ""}, {TagName: "v0.26.1", HTMLURL: page("261")}},
			want:     Result{State: StateAvailable, LatestVersion: "v0.26.1", URL: page("261")},
		},
		{
			name:    "no releases",
			running: "0.26.0",
			want:    Result{State: StateUpToDate},
		},
		{
			name:     "a page off the repository is dropped",
			running:  "0.26.0",
			releases: []release{{TagName: "v0.27.0", HTMLURL: "https://example.test/cacack/my-family/releases/tag/v0.27.0"}},
			want:     Result{State: StateAvailable, LatestVersion: "v0.27.0"},
		},
		{
			name:     "a script URL is dropped",
			running:  "0.26.0",
			releases: []release{{TagName: "v0.27.0", HTMLURL: "javascript:alert(1)"}},
			want:     Result{State: StateAvailable, LatestVersion: "v0.27.0"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := newest(tt.running, tt.releases); got != tt.want {
				t.Errorf("newest(%q) = %+v, want %+v", tt.running, got, tt.want)
			}
		})
	}
}

// TestStatus_Request checks the one request the check makes: a GET with a
// bare User-Agent and nothing that identifies the install or its version.
func TestStatus_Request(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		_, _ = w.Write([]byte(releasesJSON))
	}))
	defer srv.Close()

	const running = "0.26.0"
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	c := New(running, WithURL(srv.URL+"/repos/cacack/my-family/releases?per_page=100"), WithClock(func() time.Time { return now }))
	res := c.Status(context.Background())

	want := Result{State: StateAvailable, LatestVersion: "v0.27.0", URL: "https://github.com/cacack/my-family/releases/tag/v0.27.0", CheckedAt: now}
	if res != want {
		t.Errorf("Status() = %+v, want %+v", res, want)
	}
	if got == nil {
		t.Fatal("no request was made")
	}
	if got.Method != http.MethodGet || got.URL.Path != "/repos/cacack/my-family/releases" || got.URL.RawQuery != "per_page=100" {
		t.Errorf("request = %s %s", got.Method, got.URL)
	}
	if ua := got.Header.Values("User-Agent"); len(ua) != 1 || ua[0] != "my-family" {
		t.Errorf("User-Agent = %q, want exactly my-family", ua)
	}
	if a := got.Header.Get("Accept"); a != "application/vnd.github+json" {
		t.Errorf("Accept = %q", a)
	}
	for _, h := range []string{"Cookie", "Authorization"} {
		if v := got.Header.Get(h); v != "" {
			t.Errorf("%s header sent: %q", h, v)
		}
	}
	if strings.Contains(got.URL.String(), running) {
		t.Errorf("URL %s carries the running version", got.URL)
	}
	for name, values := range got.Header {
		for _, v := range values {
			if strings.Contains(v, running) {
				t.Errorf("header %s: %q carries the running version", name, v)
			}
		}
	}
}

// TestStatus_OncePerDay checks that the list is fetched at most once a day,
// measured from the last attempt, a failed one included.
func TestStatus_OncePerDay(t *testing.T) {
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fetches.Add(1) == 1 {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(releasesJSON))
	}))
	defer srv.Close()

	start := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	now := start
	c := New("0.27.0", WithURL(srv.URL), WithClock(func() time.Time { return now }))
	ctx := context.Background()

	if res := c.Status(ctx); res.State != StateFailed || !res.CheckedAt.Equal(start) {
		t.Fatalf("first Status() = %+v, want failed at %v", res, start)
	}
	now = start.Add(23 * time.Hour)
	if res := c.Status(ctx); res.State != StateFailed || !res.CheckedAt.Equal(start) {
		t.Errorf("Status() within a day = %+v, want the kept failure", res)
	}
	if n := fetches.Load(); n != 1 {
		t.Errorf("fetches within a day = %d, want 1", n)
	}
	now = start.Add(24 * time.Hour)
	if res := c.Status(ctx); res.State != StateUpToDate || !res.CheckedAt.Equal(now) {
		t.Errorf("Status() a day later = %+v, want up to date at %v", res, now)
	}
	if n := fetches.Load(); n != 2 {
		t.Errorf("fetches after a day = %d, want 2", n)
	}
}

// TestStatus_FailureKeepsGoodResult checks that a failed attempt does not
// replace an update already found, and that it still waits a day to retry.
func TestStatus_FailureKeepsGoodResult(t *testing.T) {
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fetches.Add(1) == 2 {
			http.Error(w, "boom", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(releasesJSON))
	}))
	defer srv.Close()

	start := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	now := start
	c := New("0.26.0", WithURL(srv.URL), WithClock(func() time.Time { return now }))
	ctx := context.Background()
	good := c.Status(ctx)
	if good.State != StateAvailable {
		t.Fatalf("first Status() = %+v, want available", good)
	}
	now = start.Add(24 * time.Hour)
	if res := c.Status(ctx); res != good {
		t.Errorf("Status() after a failure = %+v, want the kept %+v", res, good)
	}
	now = start.Add(47 * time.Hour)
	if res := c.Status(ctx); res != good || fetches.Load() != 2 {
		t.Errorf("Status() within a day of the failure = %+v after %d fetches, want the kept result after 2", res, fetches.Load())
	}
}

// TestStatus_GoodResultExpires checks that failures keep a good result for 7
// days, and then report failed rather than a stale answer.
func TestStatus_GoodResultExpires(t *testing.T) {
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fetches.Add(1) > 1 {
			http.Error(w, "blocked", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(releasesJSON))
	}))
	defer srv.Close()

	start := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	now := start
	c := New("0.27.0", WithURL(srv.URL), WithClock(func() time.Time { return now }))
	ctx := context.Background()
	good := c.Status(ctx)
	if good.State != StateUpToDate {
		t.Fatalf("first Status() = %+v, want up to date", good)
	}
	for day := 1; day <= 6; day++ {
		now = start.Add(time.Duration(day) * 24 * time.Hour)
		if res := c.Status(ctx); res != good {
			t.Fatalf("Status() on day %d of failures = %+v, want the kept %+v", day, res, good)
		}
	}
	now = start.Add(7 * 24 * time.Hour)
	if res := c.Status(ctx); res != (Result{State: StateFailed, CheckedAt: now}) {
		t.Errorf("Status() after 7 days of failures = %+v, want failed at %v", res, now)
	}
}

// TestStatus_WaitingCallerCanGiveUp checks that a caller waiting on another's
// fetch returns when its own context ends, without the result.
func TestStatus_WaitingCallerCanGiveUp(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte(releasesJSON))
	}))
	defer srv.Close()
	defer close(release)

	c := New("0.26.0", WithURL(srv.URL))
	go c.Status(context.Background())
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if res := c.Status(ctx); res != (Result{}) {
		t.Errorf("Status() of a caller that gave up = %+v, want no result yet", res)
	}
}

// TestStatus_ConcurrentCallersShareOneFetch checks that callers that arrive
// together wait for the one fetch.
func TestStatus_ConcurrentCallersShareOneFetch(t *testing.T) {
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		_, _ = w.Write([]byte(releasesJSON))
	}))
	defer srv.Close()

	c := New("0.26.0", WithURL(srv.URL))
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if res := c.Status(context.Background()); res.State != StateAvailable {
				t.Errorf("Status() = %+v, want available", res)
			}
		}()
	}
	wg.Wait()
	if n := fetches.Load(); n != 1 {
		t.Errorf("fetches = %d, want 1", n)
	}
}

func TestStatus_Failures(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{name: "non-200", handler: func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "rate limited", http.StatusForbidden)
		}},
		{name: "not JSON", handler: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("<html>"))
		}},
		{name: "over 1 MiB", handler: func(w http.ResponseWriter, _ *http.Request) {
			// Valid JSON throughout, so only the limit can fail it.
			_, _ = w.Write([]byte("[" + strings.Repeat(" ", maxBody) + "]"))
		}},
		{name: "redirect", handler: func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/moved" {
				t.Error("redirect was followed")
				_, _ = w.Write([]byte(releasesJSON))
				return
			}
			http.Redirect(w, r, "/moved", http.StatusFound)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
			c := New("0.26.0", WithURL(srv.URL), WithClock(func() time.Time { return now }))
			if res := c.Status(context.Background()); res != (Result{State: StateFailed, CheckedAt: now}) {
				t.Errorf("Status() = %+v, want failed at %v", res, now)
			}
		})
	}
}

func TestStatus_Unreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if res := New("0.26.0", WithURL(url)).Status(context.Background()); res.State != StateFailed || res.CheckedAt.IsZero() {
		t.Errorf("Status() = %+v, want failed with a time", res)
	}
}

func TestStatus_BadURL(t *testing.T) {
	if res := New("0.26.0", WithURL("://bad")).Status(context.Background()); res.State != StateFailed {
		t.Errorf("Status() = %+v, want failed", res)
	}
}

// TestStatus_CancelledCallerDoesNotFailTheCheck checks that a caller that
// hangs up does not leave a failure kept for a day.
func TestStatus_CancelledCallerDoesNotFailTheCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(releasesJSON))
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if res := New("0.26.0", WithURL(srv.URL)).Status(ctx); res.State != StateAvailable {
		t.Errorf("Status() = %+v, want available", res)
	}
}

func TestNewClient(t *testing.T) {
	c := NewClient()
	if c.Jar != nil {
		t.Error("client has a cookie jar")
	}
	if c.Timeout != 10*time.Second {
		t.Errorf("Timeout = %v, want 10s", c.Timeout)
	}
	if c.CheckRedirect == nil || c.CheckRedirect(nil, nil) == nil {
		t.Error("client follows redirects")
	}
}

func TestNew_Defaults(t *testing.T) {
	c := New("0.26.0")
	if c.url != DefaultURL || c.client == nil || c.now == nil {
		t.Errorf("New() = url %q, client %v", c.url, c.client)
	}
	client := &http.Client{}
	if got := New("0.26.0", WithClient(client)); got.client != client {
		t.Error("WithClient did not replace the client")
	}
}
