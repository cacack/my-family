// Package updatecheck tells the owner when a newer release of my-family is
// out (#2113). It asks GitHub's API for the public release list, at most once
// a day, and compares the newest stable release with the running version. The
// request carries no cookies, credentials, version or anything from the tree:
// GitHub learns only the server's IP address and when it asked.
package updatecheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

// DefaultURL is the public release list of the my-family repository.
const DefaultURL = "https://api.github.com/repos/cacack/my-family/releases?per_page=100"

// releasePages is where every release page of the repository lives. A release
// URL from the list is passed on only when it is one of them.
const releasePages = "https://github.com/cacack/my-family/releases/"

const (
	// userAgent is the User-Agent GitHub's API requires. It names the app and
	// nothing else, so the running version never leaves the server.
	userAgent = "my-family"
	// interval is the least time between two attempts, failed ones included.
	interval = 24 * time.Hour
	// keepGood is how long a good result outlives failed attempts. Past it,
	// the check reports failed, so a server cut off from GitHub does not
	// claim to be up to date for weeks.
	keepGood = 7 * 24 * time.Hour
	// timeout bounds one attempt.
	timeout = 10 * time.Second
	// maxBody is the largest release list read; a larger one is a failure.
	maxBody = 1 << 20
)

// State is the outcome of the last update check.
type State string

const (
	// StateUpToDate means no newer stable release was found.
	StateUpToDate State = "up_to_date"
	// StateAvailable means a newer stable release is out.
	StateAvailable State = "available"
	// StateFailed means the last attempt failed and no attempt in the past 7
	// days got and read the list.
	StateFailed State = "failed"
)

// Result is what the last check found.
type Result struct {
	State State
	// LatestVersion is the newer release's tag, set when State is available.
	LatestVersion string
	// URL is the newer release's page on GitHub, set when State is available
	// and the list gave a page of the repository.
	URL string
	// CheckedAt is when the result was found: the last successful attempt,
	// or for StateFailed the last attempt.
	CheckedAt time.Time
}

// release is the part of a GitHub release the check reads.
type release struct {
	TagName    string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// Checker fetches the release list lazily, when Status is asked and the last
// attempt is a day old, and keeps the result in between. It is safe for
// concurrent use; concurrent callers share one fetch.
type Checker struct {
	running string
	client  *http.Client
	now     func() time.Time
	url     string

	mu    sync.Mutex
	tried time.Time     // zero until the first attempt
	last  Result        // zero until the first attempt ends
	done  chan struct{} // closed when the attempt in flight ends; nil when none is
}

// Option configures a Checker.
type Option func(*Checker)

// WithClient replaces the hardened default client (see NewClient). Tests use
// it to supply a transport.
func WithClient(client *http.Client) Option {
	return func(c *Checker) { c.client = client }
}

// WithClock replaces time.Now.
func WithClock(now func() time.Time) Option {
	return func(c *Checker) { c.now = now }
}

// WithURL replaces DefaultURL.
func WithURL(url string) Option {
	return func(c *Checker) { c.url = url }
}

// New returns a Checker for the running version, as goreleaser stamps it
// (with or without a leading v; "dev" never has an update).
func New(running string, opts ...Option) *Checker {
	c := &Checker{running: running, client: NewClient(), now: time.Now, url: DefaultURL}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// NewClient returns the client a Checker uses by default: no cookie jar, a
// 10s timeout and no redirects followed.
func NewClient() *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("updatecheck: redirect refused")
		},
	}
}

// Status returns the last result, first fetching the release list when no
// attempt was made in the past 24 hours. The fetch runs outside the lock:
// callers that arrive meanwhile wait for it, or give up when their context
// ends. A failed attempt keeps an earlier good result for up to 7 days, so one
// bad day does not hide a known update, nor a cut-off server claim forever to
// be up to date.
func (c *Checker) Status(ctx context.Context) Result {
	c.mu.Lock()
	if done := c.done; done != nil {
		c.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
		}
		return c.result()
	}
	now := c.now()
	if !c.tried.IsZero() && now.Sub(c.tried) < interval {
		defer c.mu.Unlock()
		return c.last
	}
	c.tried = now
	done := make(chan struct{})
	c.done = done
	c.mu.Unlock()

	// The result is kept for a day, so a caller that hangs up must not
	// cut the attempt short; the client's timeout still bounds it.
	releases, err := c.fetch(context.WithoutCancel(ctx))

	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case err == nil:
		c.last = newest(c.running, releases)
		c.last.CheckedAt = now
	case (c.last.State == StateUpToDate || c.last.State == StateAvailable) && now.Sub(c.last.CheckedAt) < keepGood:
		slog.Warn("update check failed; keeping the last result", "error", err)
	default:
		slog.Warn("update check failed", "error", err)
		c.last = Result{State: StateFailed, CheckedAt: now}
	}
	c.done = nil
	close(done)
	return c.last
}

// result returns the kept result.
func (c *Checker) result() Result {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// fetch gets and decodes the release list.
func (c *Checker) fetch(ctx context.Context) ([]release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("updatecheck: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBody {
		return nil, errors.New("updatecheck: release list too large")
	}
	var releases []release
	if err := json.Unmarshal(body, &releases); err != nil {
		return nil, err
	}
	return releases, nil
}

// newest compares the newest stable release with the running version. Drafts,
// prereleases and tags that are not semantic versions are skipped. A running
// version that is not one either, such as "dev", is never behind.
func newest(running string, releases []release) Result {
	current := withV(running)
	var best release
	bestVersion := ""
	for _, r := range releases {
		v := withV(r.TagName)
		if r.Draft || r.Prerelease || !semver.IsValid(v) || semver.Prerelease(v) != "" {
			continue
		}
		if bestVersion == "" || semver.Compare(v, bestVersion) > 0 {
			best, bestVersion = r, v
		}
	}
	if !semver.IsValid(current) || bestVersion == "" || semver.Compare(bestVersion, current) <= 0 {
		return Result{State: StateUpToDate}
	}
	url := best.HTMLURL
	if !strings.HasPrefix(url, releasePages) {
		url = ""
	}
	return Result{State: StateAvailable, LatestVersion: best.TagName, URL: url}
}

// withV adds the leading v that goreleaser's version leaves off and semver
// requires.
func withV(version string) string {
	if strings.HasPrefix(version, "v") {
		return version
	}
	return "v" + version
}
