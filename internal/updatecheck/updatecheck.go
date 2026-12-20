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
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

// DefaultURL is the public release list of the my-family repository.
const DefaultURL = "https://api.github.com/repos/cacack/my-family/releases?per_page=100"

const (
	// userAgent is the User-Agent GitHub's API requires. It names the app and
	// nothing else, so the running version never leaves the server.
	userAgent = "my-family"
	// interval is the least time between two attempts, failed ones included.
	interval = 24 * time.Hour
	// timeout bounds one attempt.
	timeout = 10 * time.Second
	// maxBody is the largest release list read; a larger one is a failure.
	maxBody = 1 << 20
)

// State is the outcome of the last update check.
type State string

const (
	// StateOff means no check is made: the update check is not enabled.
	StateOff State = "off"
	// StateUpToDate means no newer stable release was found.
	StateUpToDate State = "up_to_date"
	// StateAvailable means a newer stable release is out.
	StateAvailable State = "available"
	// StateFailed means the last attempt could not get or read the list.
	StateFailed State = "failed"
)

// Result is what the last check found.
type Result struct {
	State State
	// LatestVersion is the newer release's tag, set when State is available.
	LatestVersion string
	// URL is the newer release's page, set when State is available.
	URL string
	// CheckedAt is when the last attempt was made; zero for StateOff.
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
	tried time.Time // zero until the first attempt
	last  Result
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
// attempt was made in the past 24 hours.
func (c *Checker) Status(ctx context.Context) Result {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if !c.tried.IsZero() && now.Sub(c.tried) < interval {
		return c.last
	}
	c.tried = now
	// The result is kept for a day, so a caller that hangs up must not
	// cut the attempt short; the client's timeout still bounds it.
	releases, err := c.fetch(context.WithoutCancel(ctx))
	if err != nil {
		c.last = Result{State: StateFailed}
	} else {
		c.last = newest(c.running, releases)
	}
	c.last.CheckedAt = now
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
	return Result{State: StateAvailable, LatestVersion: best.TagName, URL: best.HTMLURL}
}

// withV adds the leading v that goreleaser's version leaves off and semver
// requires.
func withV(version string) string {
	if strings.HasPrefix(version, "v") {
		return version
	}
	return "v" + version
}
