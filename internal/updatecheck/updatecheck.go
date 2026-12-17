// Package updatecheck asks each builtin CLI's version source for its latest
// published version: the npm registry for packaged CLIs, or the agent's own
// plain-text update manifest for CLIs that are not on npm (Antigravity).
//
// It only reports that a newer version exists. The app never downloads,
// installs or runs an update, and it never uses the sources to discover
// agents: the package names and manifest URLs come from the hand-maintained
// builtin table.
package updatecheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"
)

// DefaultRegistry is the npm registry the update check reads. A Checker can
// point elsewhere in tests.
const DefaultRegistry = "https://registry.npmjs.org"

// requestTimeout bounds one package lookup. Lookups run concurrently, so a
// whole check normally takes about this long when the network is slow.
const requestTimeout = 5 * time.Second

// manifestBodyLimit caps an agent's plain-text update manifest. The
// Antigravity auto-updater answers in one short line.
const manifestBodyLimit = 64 << 10

// ErrNoVersion reports an update manifest that answered without a version.
// Callers can treat it as "the source changed", which is worth showing to the
// user for undocumented endpoints.
var ErrNoVersion = errors.New("updatecheck: no version in update manifest")

// Target is one installed CLI and where its latest version comes from. An npm
// package wins; otherwise LatestVersionURL names the agent's own plain-text
// update manifest (Antigravity).
type Target struct {
	ID      string
	Package string
	// LatestVersionURL is a plain-text endpoint that names the latest version,
	// for CLIs that are not published on npm. It is only used when Package is
	// empty.
	LatestVersionURL string
	Current          string
}

// Result is the answer for one target. A non-nil Err means the check could
// not tell, which is not a reason to show an update.
type Result struct {
	Current string
	Latest  string
	Update  bool
	Err     error
}

// Checker reads npm package metadata and agent-owned plain-text manifests.
// The zero value uses DefaultRegistry and a client with a 5 second timeout.
type Checker struct {
	RegistryURL string
	Client      *http.Client
}

// Check runs one checker with the default registry.
func Check(ctx context.Context, targets []Target) map[string]Result {
	return Checker{}.Check(ctx, targets)
}

// Check looks up every target concurrently. The returned map is keyed by
// target ID. A target without a source, a missing version or an HTTP/JSON
// failure yields a Result with Err set instead of failing the whole batch.
// A manifest response without a version wraps ErrNoVersion so callers can
// tell a changed endpoint from a network failure.
func (c Checker) Check(ctx context.Context, targets []Target) map[string]Result {
	results := make(map[string]Result, len(targets))
	if len(targets) == 0 {
		return results
	}
	client := c.Client
	if client == nil {
		client = &http.Client{
			Timeout:   requestTimeout,
			Transport: netproxy.Transport(),
		}
	}
	registry := strings.TrimSpace(c.RegistryURL)
	if registry == "" {
		registry = DefaultRegistry
	}

	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, target := range targets {
		target := target
		if target.ID == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			latest, err := lookup(ctx, client, registry, target)
			result := Result{Current: target.Current, Latest: latest, Err: err}
			if err == nil && CompareVersions(target.Current, latest) < 0 {
				result.Update = true
			}
			mu.Lock()
			results[target.ID] = result
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results
}

// lookup asks the target's source for its latest version: the npm package
// when one is set, otherwise the agent's own plain-text manifest.
func lookup(ctx context.Context, client *http.Client, registry string, target Target) (string, error) {
	if pkg := strings.TrimSpace(target.Package); pkg != "" {
		return latestVersion(ctx, client, registry, pkg)
	}
	if endpoint := strings.TrimSpace(target.LatestVersionURL); endpoint != "" {
		return latestFromManifest(ctx, client, endpoint)
	}
	return "", errors.New("updatecheck: no update source")
}

// manifestVersion matches the version named by a plain-text manifest, for
// example "Antigravity CLI auto updater is running! Stable Version: 1.5.24."
var manifestVersion = regexp.MustCompile(`(?i)(?:stable\s+)?version\s*[:=]\s*v?([0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]*)?)`)

// latestFromManifest reads one plain-text update manifest. It is a best-effort
// source: a response without a recognizable version returns ErrNoVersion so
// the UI can tell the user the endpoint changed instead of pretending the CLI
// is current.
func latestFromManifest(ctx context.Context, client *http.Client, endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("updatecheck: bad manifest URL %q", endpoint)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("updatecheck: %s: %w", u.Host, err)
	}
	req.Header.Set("User-Agent", "acp-gui")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("updatecheck: %s: %w", u.Host, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("updatecheck: %s: %s", u.Host, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, manifestBodyLimit))
	if err != nil {
		return "", fmt.Errorf("updatecheck: %s: %w", u.Host, err)
	}
	match := manifestVersion.FindStringSubmatch(string(body))
	if len(match) < 2 {
		return "", fmt.Errorf("%w: %s", ErrNoVersion, u.Host)
	}
	version := strings.Trim(match[1], ".")
	if _, ok := parseVersion(version); !ok {
		return "", fmt.Errorf("%w: %s", ErrNoVersion, u.Host)
	}
	return version, nil
}

// latestVersion reads dist-tag latest for one package.
func latestVersion(ctx context.Context, client *http.Client, registry, pkg string) (string, error) {
	pkg = strings.TrimSpace(pkg)
	if pkg == "" {
		return "", errors.New("updatecheck: empty package name")
	}
	endpoint := strings.TrimRight(registry, "/") + "/" + url.PathEscape(pkg) + "/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("updatecheck: %s: %w", pkg, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "acp-gui")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("updatecheck: %s: %w", pkg, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("updatecheck: %s: %s", pkg, resp.Status)
	}

	var body struct {
		Version string `json:"version"`
	}
	// /latest is a small document; the limit keeps a wrong registry or a
	// captive portal from feeding the decoder an unbounded body.
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("updatecheck: %s: decode: %w", pkg, err)
	}
	version := strings.TrimSpace(body.Version)
	if version == "" {
		return "", fmt.Errorf("updatecheck: %s: empty version", pkg)
	}
	return version, nil
}

// ValidVersion reports whether text is a semantic version that
// CompareVersions can parse and compare.
func ValidVersion(text string) bool {
	_, ok := parseVersion(text)
	return ok
}

// CompareVersions compares two semantic versions, returning -1 when a is
// older, 0 when they are equal and 1 when a is newer. A leading v, a missing
// patch component and build metadata are accepted. Pre-release identifiers
// follow semver: numeric identifiers compare numerically, numeric sorts
// before text, and a pre-release sorts before the matching release. If either
// value is not a version, CompareVersions returns 0, so an unknown local
// version never produces an update notice.
func CompareVersions(a, b string) int {
	av, ok := parseVersion(a)
	if !ok {
		return 0
	}
	bv, ok := parseVersion(b)
	if !ok {
		return 0
	}
	if cmp := compareCore(av.core, bv.core); cmp != 0 {
		return cmp
	}
	return comparePrerelease(av.pre, bv.pre)
}

type version struct {
	core []int
	pre  []string
}

func parseVersion(text string) (version, bool) {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(strings.TrimPrefix(text, "v"), "V")
	if text == "" {
		return version{}, false
	}
	if i := strings.IndexByte(text, '+'); i >= 0 {
		text = text[:i]
	}
	var pre []string
	if i := strings.IndexByte(text, '-'); i >= 0 {
		preText := text[i+1:]
		text = text[:i]
		if preText == "" {
			return version{}, false
		}
		pre = strings.Split(preText, ".")
		for _, id := range pre {
			if id == "" {
				return version{}, false
			}
		}
	}
	parts := strings.Split(text, ".")
	if len(parts) == 0 {
		return version{}, false
	}
	core := make([]int, len(parts))
	for i, part := range parts {
		if part == "" {
			return version{}, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return version{}, false
		}
		core[i] = n
	}
	return version{core: core, pre: pre}, true
}

func compareCore(a, b []int) int {
	n := len(a)
	if len(b) > n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		av, bv := 0, 0
		if i < len(a) {
			av = a[i]
		}
		if i < len(b) {
			bv = b[i]
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}
	return 0
}

func comparePrerelease(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1 // 1.0.0 is newer than 1.0.0-rc.1
	case len(b) == 0:
		return -1
	}
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] == b[i] {
			continue
		}
		aNum, aOK := numericIdentifier(a[i])
		bNum, bOK := numericIdentifier(b[i])
		switch {
		case aOK && bOK:
			if len(aNum) < len(bNum) {
				return -1
			}
			if len(aNum) > len(bNum) {
				return 1
			}
			if aNum < bNum {
				return -1
			}
			if aNum > bNum {
				return 1
			}
			continue
		case aOK:
			return -1
		case bOK:
			return 1
		default:
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return 0
}

// numericIdentifier trims leading zeroes and reports whether id consists of
// digits only. Comparing the remaining digit strings by length keeps large
// build numbers from overflowing an int.
func numericIdentifier(id string) (string, bool) {
	if id == "" {
		return "", false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	trimmed := strings.TrimLeft(id, "0")
	if trimmed == "" {
		trimmed = "0"
	}
	return trimmed, true
}
