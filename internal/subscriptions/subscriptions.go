// Package subscriptions queries the usage shown by an OpenCode Go or Command
// Code subscription.
//
// The vendors expose these usage endpoints to their own clients, not as a
// documented public API. A key is sent only to that vendor in an Authorization
// header; it never appears in a URL, a query or an error message. Nothing is
// persisted here: settings holds the keys, this package only reads them.
package subscriptions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/netproxy"
)

// Provider IDs stored with a key and used to route a refresh.
const (
	ProviderOpenCodeGo  = "opencode-go"
	ProviderCommandCode = "command-code"
)

// DefaultTimeout bounds a whole refresh when the caller's context has no
// deadline of its own.
const DefaultTimeout = 20 * time.Second

const (
	defaultOpenCodeGoUsageURL = "https://opencode.ai/zen/go/v1/usage"
	defaultCommandCodeBaseURL = "https://api.commandcode.ai"
	maxResponseBytes          = 1 << 20
)

// ErrMissingKey is returned when a refresh is requested without a key.
var ErrMissingKey = errors.New("subscriptions: API key is required")

// ValidateKey trims the key and reports whether it can be sent in a header.
// It returns the trimmed key on success.
func ValidateKey(key string) (string, error) {
	return normalizeKey(key)
}

// Window is one OpenCode Go rate-limit window.
type Window struct {
	Status   string
	Percent  float64
	ResetsAt time.Time
}

// OpenCodeGoUsage is the response of /zen/go/v1/usage.
type OpenCodeGoUsage struct {
	Rolling Window
	Weekly  Window
	Monthly Window
}

// WindowLimit is one Command Code rolling spend limit. Used and Cap are in
// the account's credits (US dollars).
type WindowLimit struct {
	Used     float64
	Cap      float64
	Exceeded bool
	ResetAt  time.Time
}

// CommandCodeUsage combines the whoami, billing and usage responses.
type CommandCodeUsage struct {
	UserName  string
	UserEmail string

	PlanID     string
	PlanName   string
	Status     string
	HasSub     bool
	PeriodFrom time.Time
	PeriodEnd  time.Time
	CancelEnd  bool

	MonthlyRemaining   float64
	PurchasedRemaining float64
	FreeRemaining      float64
	TotalRemaining     float64
	TotalPool          float64
	Used               float64
	UsagePercent       float64
	HasCredits         bool
	WindowLimited      bool
	FiveHour           WindowLimit
	Weekly             WindowLimit

	Requests     int
	TokensIn     int64
	TokensOut    int64
	TotalCost    float64
	PeriodBasis  string
	SummaryStart time.Time
}

// Snapshot is one provider's current usage. Only the matching provider field
// is filled.
type Snapshot struct {
	Provider    string
	FetchedAt   time.Time
	OpenCodeGo  *OpenCodeGoUsage
	CommandCode *CommandCodeUsage
}

// Client queries the two providers. A zero value uses the production
// endpoints and the standard proxy-aware transport.
type Client struct {
	HTTP               *http.Client
	OpenCodeGoUsageURL string
	CommandCodeBaseURL string
	Now                func() time.Time
}

// Fetch uses the default client.
func Fetch(ctx context.Context, provider, key string) (Snapshot, error) {
	return (*Client)(nil).Fetch(ctx, provider, key)
}

func (c *Client) client() *http.Client {
	if c != nil && c.HTTP != nil {
		return c.HTTP
	}
	return defaultHTTPClient()
}

func (c *Client) now() time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func defaultHTTPClient() *http.Client {
	return &http.Client{
		Transport: netproxy.Transport(),
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (c *Client) openCodeGoURL() string {
	if c != nil && strings.TrimSpace(c.OpenCodeGoUsageURL) != "" {
		return strings.TrimSpace(c.OpenCodeGoUsageURL)
	}
	return defaultOpenCodeGoUsageURL
}

func (c *Client) commandCodeBaseURL() string {
	if c != nil && strings.TrimSpace(c.CommandCodeBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(c.CommandCodeBaseURL), "/")
	}
	return defaultCommandCodeBaseURL
}

// Fetch queries one provider. The key must be non-empty and contain no
// whitespace or control characters.
func (c *Client) Fetch(ctx context.Context, provider, key string) (Snapshot, error) {
	key, err := normalizeKey(key)
	if err != nil {
		return Snapshot{}, err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultTimeout)
		defer cancel()
	}
	switch provider {
	case ProviderOpenCodeGo:
		usage, err := c.fetchOpenCodeGo(ctx, key)
		if err != nil {
			return Snapshot{}, err
		}
		return Snapshot{Provider: provider, FetchedAt: c.now(), OpenCodeGo: usage}, nil
	case ProviderCommandCode:
		usage, err := c.fetchCommandCode(ctx, key)
		if err != nil {
			return Snapshot{}, err
		}
		return Snapshot{Provider: provider, FetchedAt: c.now(), CommandCode: usage}, nil
	default:
		return Snapshot{}, fmt.Errorf("subscriptions: unknown provider %q", provider)
	}
}

func normalizeKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", ErrMissingKey
	}
	for _, r := range key {
		if r <= 0x20 || r == 0x7f || r == '\u00a0' {
			return "", fmt.Errorf("subscriptions: %w", errInvalidKey)
		}
	}
	return key, nil
}

var errInvalidKey = errors.New("API key contains whitespace or control characters")

// InvalidKey reports whether err says the supplied key cannot be sent.
func InvalidKey(err error) bool {
	return errors.Is(err, errInvalidKey)
}

func (c *Client) fetchOpenCodeGo(ctx context.Context, key string) (*OpenCodeGoUsage, error) {
	endpoint, err := url.Parse(c.openCodeGoURL())
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return nil, errors.New("subscriptions: invalid OpenCode Go usage URL")
	}
	body, status, err := c.get(ctx, endpoint.String(), key, "opencode")
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, apiError("OpenCode Go", status, body)
	}
	var response struct {
		Usage *struct {
			Rolling *apiWindow `json:"rolling"`
			Weekly  *apiWindow `json:"weekly"`
			Monthly *apiWindow `json:"monthly"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.Usage == nil ||
		response.Usage.Rolling == nil || response.Usage.Weekly == nil || response.Usage.Monthly == nil {
		return nil, errors.New("OpenCode Go returned an unexpected usage response")
	}
	return &OpenCodeGoUsage{
		Rolling: response.Usage.Rolling.window(),
		Weekly:  response.Usage.Weekly.window(),
		Monthly: response.Usage.Monthly.window(),
	}, nil
}

type apiWindow struct {
	Status   string   `json:"status"`
	Percent  float64  `json:"percent"`
	ResetsAt flexTime `json:"resetsAt"`
}

func (w *apiWindow) window() Window {
	percent := w.Percent
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	return Window{Status: strings.TrimSpace(w.Status), Percent: percent, ResetsAt: w.ResetsAt.Time()}
}

func (c *Client) fetchCommandCode(ctx context.Context, key string) (*CommandCodeUsage, error) {
	base := c.commandCodeBaseURL()
	// whoami names the organization the billing endpoints belong to. A
	// personal account has no org and the other endpoints work without one.
	body, status, err := c.get(ctx, base+"/alpha/whoami?limits=1", key, "command-code")
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, apiError("Command Code", status, body)
	}
	var whoami struct {
		Success *bool `json:"success"`
		User    *struct {
			Name     string `json:"name"`
			Email    string `json:"email"`
			UserName string `json:"userName"`
		} `json:"user"`
		Org *struct {
			ID string `json:"id"`
		} `json:"org"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &whoami); err != nil {
		return nil, errors.New("Command Code returned an unexpected whoami response")
	}
	if whoami.Success != nil && !*whoami.Success {
		return nil, errors.New("Command Code: " + errorMessage(body, "request failed"))
	}
	orgID := ""
	if whoami.Org != nil {
		orgID = strings.TrimSpace(whoami.Org.ID)
	}
	usage := &CommandCodeUsage{}
	if whoami.User != nil {
		usage.UserName = strings.TrimSpace(whoami.User.Name)
		if usage.UserName == "" {
			usage.UserName = strings.TrimSpace(whoami.User.UserName)
		}
		usage.UserEmail = strings.TrimSpace(whoami.User.Email)
	}

	query := ""
	if orgID != "" {
		query = "?orgId=" + url.QueryEscape(orgID)
	}
	creditsBody, status, err := c.get(ctx, base+"/alpha/billing/credits"+query, key, "command-code")
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, apiError("Command Code", status, creditsBody)
	}
	if err := parseCommandCodeCredits(creditsBody, usage); err != nil {
		return nil, err
	}

	subBody, status, err := c.get(ctx, base+"/alpha/billing/subscriptions"+query, key, "command-code")
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, apiError("Command Code", status, subBody)
	}
	if err := parseCommandCodeSubscription(subBody, usage); err != nil {
		return nil, err
	}

	summaryQuery := query
	separator := "?"
	if summaryQuery != "" {
		separator = "&"
	}
	if !usage.PeriodFrom.IsZero() {
		summaryQuery += separator + "since=" + url.QueryEscape(usage.PeriodFrom.UTC().Format(time.RFC3339))
	}
	summaryBody, status, err := c.get(ctx, base+"/alpha/usage/summary"+summaryQuery, key, "command-code")
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, apiError("Command Code", status, summaryBody)
	}
	if err := parseCommandCodeSummary(summaryBody, usage); err != nil {
		return nil, err
	}
	return usage, nil
}

func parseCommandCodeCredits(body []byte, usage *CommandCodeUsage) error {
	var response struct {
		Credits *struct {
			MonthlyCredits   float64 `json:"monthlyCredits"`
			PurchasedCredits float64 `json:"purchasedCredits"`
			FreeCredits      float64 `json:"freeCredits"`
		} `json:"credits"`
		WindowLimits *struct {
			Limited  bool      `json:"limited"`
			FiveHour *apiLimit `json:"fiveHour"`
			Weekly   *apiLimit `json:"weekly"`
		} `json:"windowLimits"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.Credits == nil {
		return errors.New("Command Code returned an unexpected credits response")
	}
	usage.HasCredits = true
	usage.MonthlyRemaining = nonNegative(response.Credits.MonthlyCredits)
	usage.PurchasedRemaining = nonNegative(response.Credits.PurchasedCredits)
	usage.FreeRemaining = nonNegative(response.Credits.FreeCredits)
	if response.WindowLimits != nil {
		usage.WindowLimited = response.WindowLimits.Limited
		if response.WindowLimits.FiveHour != nil {
			usage.FiveHour = response.WindowLimits.FiveHour.limit()
		}
		if response.WindowLimits.Weekly != nil {
			usage.Weekly = response.WindowLimits.Weekly.limit()
		}
	}
	return nil
}

type apiLimit struct {
	Used     float64  `json:"used"`
	Cap      float64  `json:"cap"`
	Exceeded bool     `json:"exceeded"`
	ResetAt  flexTime `json:"resetAt"`
}

func (l *apiLimit) limit() WindowLimit {
	return WindowLimit{
		Used:     nonNegative(l.Used),
		Cap:      nonNegative(l.Cap),
		Exceeded: l.Exceeded,
		ResetAt:  l.ResetAt.Time(),
	}
}

func parseCommandCodeSubscription(body []byte, usage *CommandCodeUsage) error {
	var response struct {
		Success *bool `json:"success"`
		Data    *struct {
			PlanID             string   `json:"planId"`
			Status             string   `json:"status"`
			CurrentPeriodStart flexTime `json:"currentPeriodStart"`
			CurrentPeriodEnd   flexTime `json:"currentPeriodEnd"`
			CancelAtPeriodEnd  bool     `json:"cancelAtPeriodEnd"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return errors.New("Command Code returned an unexpected subscription response")
	}
	if response.Success != nil && !*response.Success {
		return errors.New("Command Code: " + errorMessage(body, "subscription request failed"))
	}
	if response.Data == nil {
		return nil
	}
	usage.HasSub = true
	usage.PlanID = strings.TrimSpace(response.Data.PlanID)
	usage.PlanName = planName(usage.PlanID)
	usage.Status = strings.TrimSpace(response.Data.Status)
	usage.PeriodFrom = response.Data.CurrentPeriodStart.Time()
	usage.PeriodEnd = response.Data.CurrentPeriodEnd.Time()
	usage.CancelEnd = response.Data.CancelAtPeriodEnd
	usage.recalculate()
	return nil
}

func parseCommandCodeSummary(body []byte, usage *CommandCodeUsage) error {
	var response struct {
		TotalCount     int      `json:"totalCount"`
		TotalCost      float64  `json:"totalCost"`
		TotalTokensIn  *int64   `json:"totalTokensIn"`
		TotalTokensOut *int64   `json:"totalTokensOut"`
		PeriodBasis    string   `json:"periodBasis"`
		PeriodStart    flexTime `json:"periodStart"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return errors.New("Command Code returned an unexpected usage summary response")
	}
	usage.Requests = response.TotalCount
	usage.TotalCost = nonNegative(response.TotalCost)
	if response.TotalTokensIn != nil {
		usage.TokensIn = nonNegativeInt64(*response.TotalTokensIn)
	}
	if response.TotalTokensOut != nil {
		usage.TokensOut = nonNegativeInt64(*response.TotalTokensOut)
	}
	usage.PeriodBasis = strings.TrimSpace(response.PeriodBasis)
	usage.SummaryStart = response.PeriodStart.Time()
	if !usage.HasSub {
		usage.PeriodFrom = usage.SummaryStart
	}
	usage.recalculate()
	return nil
}

// recalculate mirrors the Command Code CLI: an active plan's monthly
// allocation plus purchased and free credits is the pool, remaining credits
// come from the billing endpoint and the difference is what was used.
func (u *CommandCodeUsage) recalculate() {
	remaining := nonNegative(u.MonthlyRemaining) + nonNegative(u.PurchasedRemaining) + nonNegative(u.FreeRemaining)
	u.TotalRemaining = remaining
	total := remaining
	monthlyTotal, known := planMonthlyCredits(u.PlanID)
	if known && isActiveSubscriptionStatus(u.Status) {
		monthly := nonNegative(u.MonthlyRemaining)
		if monthlyTotal < monthly {
			monthlyTotal = monthly
		}
		total = monthlyTotal + nonNegative(u.PurchasedRemaining) + nonNegative(u.FreeRemaining)
	} else if u.TotalCost > 0 {
		// Without an active known plan the billing summary is the only
		// source of what was spent this period.
		total = u.TotalCost + remaining
	}
	used := total - remaining
	if used < 0 {
		used = 0
	}
	u.TotalPool = total
	u.Used = used
	if total > 0 {
		percent := used / total * 100
		if percent < 0 {
			percent = 0
		}
		if percent > 100 {
			percent = 100
		}
		u.UsagePercent = percent
	} else {
		u.UsagePercent = 0
	}
}

func isActiveSubscriptionStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active", "trialing", "past_due":
		return true
	}
	return false
}

// planInfo lists the plans the Command Code CLI recognizes. The order is
// longest ID first so individual-go-v1 wins over individual-go.
var planInfo = []struct {
	ID             string
	Name           string
	MonthlyCredits float64
}{
	{"individual-provider", "Provider", 15},
	{"individual-go-v1", "Go", 10},
	{"individual-ultra", "Ultra", 300},
	{"individual-goat", "GOAT", 70},
	{"individual-max", "Max", 150},
	{"individual-pro-v1", "Pro", 80},
	{"individual-pro", "Pro", 30},
	{"individual-go", "Go", 10},
	{"teams-pro", "Teams Pro", 40},
}

func init() {
	sort.SliceStable(planInfo, func(i, j int) bool { return len(planInfo[i].ID) > len(planInfo[j].ID) })
}

func lookupPlan(planID string) (string, float64, bool) {
	normalized := strings.ToLower(strings.TrimSpace(planID))
	normalized = strings.ReplaceAll(normalized, "_", "-")
	if normalized == "" {
		return "", 0, false
	}
	for _, plan := range planInfo {
		if strings.HasPrefix(normalized, plan.ID) {
			return plan.Name, plan.MonthlyCredits, true
		}
	}
	return "", 0, false
}

func planName(planID string) string {
	if name, _, ok := lookupPlan(planID); ok {
		return name
	}
	return strings.TrimSpace(planID)
}

func planMonthlyCredits(planID string) (float64, bool) {
	_, credits, ok := lookupPlan(planID)
	return credits, ok
}

// get performs one authenticated GET and returns the body for every status,
// leaving the status check to the caller so it can extract the API message.
func (c *Client) get(ctx context.Context, endpoint, key, provider string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, errors.New("subscriptions: invalid request URL")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", "ACP GUI")
	resp, err := c.client().Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, 0, context.DeadlineExceeded
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, 0, context.Canceled
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, 0, fmt.Errorf("%s request failed: %s", providerLabel(provider), redact(err.Error(), key))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, 0, context.DeadlineExceeded
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, 0, context.Canceled
		}
		return nil, 0, fmt.Errorf("%s response could not be read: %s", providerLabel(provider), redact(err.Error(), key))
	}
	if len(body) > maxResponseBytes {
		return nil, 0, fmt.Errorf("%s response is too large", providerLabel(provider))
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, resp.StatusCode, fmt.Errorf("%s redirects are not followed", providerLabel(provider))
	}
	return body, resp.StatusCode, nil
}

func providerLabel(provider string) string {
	switch provider {
	case "opencode":
		return "OpenCode Go"
	case "command-code":
		return "Command Code"
	default:
		return "Subscription"
	}
}

func apiError(provider string, status int, body []byte) error {
	message := errorMessage(body, http.StatusText(status))
	if message == "" {
		message = http.StatusText(status)
	}
	return fmt.Errorf("%s: HTTP %d: %s", provider, status, message)
}

// errorMessage extracts the human message from either vendor's error shape
// without ever echoing the request key.
func errorMessage(body []byte, fallback string) string {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err == nil {
		if raw, ok := payload["error"]; ok {
			if message := messageFromRaw(raw); message != "" {
				return message
			}
		}
		if raw, ok := payload["message"]; ok {
			if message := messageFromRaw(raw); message != "" {
				return message
			}
		}
	}
	text := strings.TrimSpace(string(body))
	if text == "" || strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		return fallback
	}
	return clipMessage(text)
}

func messageFromRaw(raw json.RawMessage) string {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return clipMessage(text)
	}
	var object struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	if err := json.Unmarshal(raw, &object); err == nil {
		if message := clipMessage(object.Message); message != "" {
			return message
		}
		return clipMessage(object.Code)
	}
	return ""
}

func clipMessage(message string) string {
	message = strings.Join(strings.Fields(message), " ")
	runes := []rune(message)
	if len(runes) > 240 {
		return string(runes[:240]) + "…"
	}
	return message
}

func redact(text, key string) string {
	if key != "" {
		text = strings.ReplaceAll(text, key, "***")
	}
	return text
}

func nonNegative(value float64) float64 {
	if value < 0 {
		return 0
	}
	return value
}

func nonNegativeInt64(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}

// flexTime accepts RFC3339 strings and Unix seconds or milliseconds, because
// the two vendors disagree on the representation of reset times.
type flexTime struct {
	t time.Time
}

func (f *flexTime) UnmarshalJSON(data []byte) error {
	text := strings.TrimSpace(string(data))
	if text == "" || text == "null" || text == `""` {
		f.t = time.Time{}
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			f.t = time.Time{}
			return nil
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
			if parsed, err := time.Parse(layout, s); err == nil {
				f.t = parsed
				return nil
			}
		}
		return fmt.Errorf("subscriptions: invalid time %q", s)
	}
	var number float64
	if err := json.Unmarshal(data, &number); err != nil {
		return fmt.Errorf("subscriptions: invalid time %s", text)
	}
	f.t = unixTime(number)
	return nil
}

func (f flexTime) Time() time.Time { return f.t }

func unixTime(value float64) time.Time {
	if value <= 0 {
		return time.Time{}
	}
	switch {
	case value >= 1e12:
		return time.UnixMilli(int64(value))
	case value >= 1e9:
		return time.Unix(int64(value), 0)
	default:
		return time.Time{}
	}
}
