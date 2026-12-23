package subscriptions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFetchOpenCodeGoUsesBearerAndParsesWindows(t *testing.T) {
	var gotAuth, gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		_, _ = w.Write([]byte(`{"usage":{
			"rolling":{"status":"ok","percent":1,"resetsAt":"2026-12-23T06:11:14.000Z"},
			"weekly":{"status":"rate-limited","percent":101,"resetsAt":"2026-12-28T00:00:00Z"},
			"monthly":{"status":"ok","percent":63,"resetsAt":"2027-01-11T05:06:36.000Z"}}}`))
	}))
	defer server.Close()

	fixedNow := time.Date(2026, 12, 23, 1, 2, 3, 0, time.UTC)
	client := &Client{
		HTTP:               server.Client(),
		OpenCodeGoUsageURL: server.URL + "/zen/go/v1/usage",
		Now:                func() time.Time { return fixedNow },
	}
	snapshot, err := client.Fetch(context.Background(), ProviderOpenCodeGo, "  sk-test-key  ")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if gotAuth != "Bearer sk-test-key" || gotPath != "/zen/go/v1/usage" {
		t.Fatalf("request auth=%q path=%q", gotAuth, gotPath)
	}
	if snapshot.Provider != ProviderOpenCodeGo || !snapshot.FetchedAt.Equal(fixedNow) || snapshot.OpenCodeGo == nil {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	usage := snapshot.OpenCodeGo
	if usage.Rolling.Percent != 1 || usage.Rolling.Status != "ok" || !usage.Rolling.ResetsAt.Equal(time.Date(2026, 12, 23, 6, 11, 14, 0, time.UTC)) {
		t.Errorf("rolling = %+v", usage.Rolling)
	}
	if usage.Weekly.Percent != 100 || usage.Weekly.Status != "rate-limited" {
		t.Errorf("weekly = %+v", usage.Weekly)
	}
	if usage.Monthly.Percent != 63 || !usage.Monthly.ResetsAt.Equal(time.Date(2027, 1, 11, 5, 6, 36, 0, time.UTC)) {
		t.Errorf("monthly = %+v", usage.Monthly)
	}
}

func TestFetchOpenCodeGoSurfacesExpiredKeyWithoutLeakingKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"type":"authentication_error","code":"api_key_expired","message":"This API key has expired. Create a new API key in OpenCode Console."}}`))
	}))
	defer server.Close()
	client := &Client{HTTP: server.Client(), OpenCodeGoUsageURL: server.URL + "/usage"}
	const key = "sk-secret-key-value"
	_, err := client.Fetch(context.Background(), ProviderOpenCodeGo, key)
	if err == nil {
		t.Fatal("expired key returned no error")
	}
	text := err.Error()
	if !strings.Contains(text, "HTTP 401") || !strings.Contains(text, "This API key has expired") {
		t.Fatalf("error = %q", text)
	}
	if strings.Contains(text, key) {
		t.Fatalf("error leaked the key: %q", text)
	}
}

func TestFetchCommandCodeCombinesWhoamiCreditsSubscriptionAndSummary(t *testing.T) {
	var seenAuth []string
	var summaryQuery string
	var creditsOrg string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/alpha/whoami":
			if r.URL.Query().Get("limits") != "1" {
				t.Errorf("whoami query = %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"success":true,"user":{"id":"u1","name":"Reed Qu","email":"reed@example.com","userName":"reed"},"org":{"id":"org-123","login":"team"}}`))
		case "/alpha/billing/credits":
			creditsOrg = r.URL.Query().Get("orgId")
			_, _ = w.Write([]byte(`{"credits":{"monthlyCredits":65.9450084818,"purchasedCredits":0,"freeCredits":0},"windowLimits":{"limited":false,"fiveHour":{"used":1.5,"cap":14,"exceeded":false,"resetAt":1798288986213},"weekly":{"used":4.0549915182,"cap":35,"exceeded":false,"resetAt":1798288986213}}}`))
		case "/alpha/billing/subscriptions":
			if r.URL.Query().Get("orgId") != "org-123" {
				t.Errorf("subscriptions orgId = %q", r.URL.Query().Get("orgId"))
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":"sub_1","status":"active","planId":"individual-goat","currentPeriodStart":"2026-12-19T12:36:08.000Z","currentPeriodEnd":"2027-01-19T12:36:08.000Z","cancelAtPeriodEnd":true}}`))
		case "/alpha/usage/summary":
			summaryQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"totalCount":2296,"totalCost":4.054991518199998,"totalTokensIn":393336976,"totalTokensOut":3354265,"periodBasis":"billing-period","periodStart":"2026-12-19T12:36:08.000Z"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	fixedNow := time.Date(2026, 12, 23, 1, 2, 3, 0, time.UTC)
	client := &Client{
		HTTP:               server.Client(),
		CommandCodeBaseURL: server.URL + "/",
		Now:                func() time.Time { return fixedNow },
	}
	snapshot, err := client.Fetch(context.Background(), ProviderCommandCode, "user-secret")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(seenAuth) != 4 {
		t.Fatalf("requests = %d, want 4", len(seenAuth))
	}
	for _, auth := range seenAuth {
		if auth != "Bearer user-secret" {
			t.Fatalf("authorization = %q", auth)
		}
	}
	if creditsOrg != "org-123" {
		t.Fatalf("credits orgId = %q", creditsOrg)
	}
	if !strings.Contains(summaryQuery, "orgId=org-123") || !strings.Contains(summaryQuery, "since=2026-12-19T12%3A36%3A08Z") {
		t.Fatalf("summary query = %q", summaryQuery)
	}
	if snapshot.Provider != ProviderCommandCode || snapshot.CommandCode == nil || !snapshot.FetchedAt.Equal(fixedNow) {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	usage := snapshot.CommandCode
	if usage.UserName != "Reed Qu" || usage.UserEmail != "reed@example.com" {
		t.Errorf("user = %q <%s>", usage.UserName, usage.UserEmail)
	}
	if usage.PlanID != "individual-goat" || usage.PlanName != "GOAT" || usage.Status != "active" || !usage.HasSub || !usage.CancelEnd {
		t.Errorf("subscription = %+v", usage)
	}
	if !usage.PeriodEnd.Equal(time.Date(2027, 1, 19, 12, 36, 8, 0, time.UTC)) {
		t.Errorf("period end = %s", usage.PeriodEnd)
	}
	if usage.TotalRemaining != 65.9450084818 || usage.TotalPool != 70 || usage.Used < 4.054 || usage.Used > 4.056 {
		t.Errorf("credits used=%v pool=%v remaining=%v", usage.Used, usage.TotalPool, usage.TotalRemaining)
	}
	if usage.UsagePercent < 5.7 || usage.UsagePercent > 5.9 {
		t.Errorf("usage percent = %v", usage.UsagePercent)
	}
	if usage.FiveHour.Cap != 14 || usage.Weekly.Cap != 35 || usage.Weekly.Used != 4.0549915182 {
		t.Errorf("window limits: five=%+v weekly=%+v", usage.FiveHour, usage.Weekly)
	}
	if !usage.FiveHour.ResetAt.Equal(time.UnixMilli(1798288986213)) {
		t.Errorf("reset at = %s", usage.FiveHour.ResetAt)
	}
	if usage.Requests != 2296 || usage.TokensIn != 393336976 || usage.TokensOut != 3354265 || usage.PeriodBasis != "billing-period" {
		t.Errorf("summary = %+v", usage)
	}
}

func TestFetchCommandCodeHandlesUnknownPlanAndNullSubscription(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alpha/whoami":
			_, _ = w.Write([]byte(`{"success":true,"user":{"userName":"solo"},"org":null}`))
		case "/alpha/billing/credits":
			if r.URL.Query().Get("orgId") != "" {
				t.Errorf("personal account sent orgId = %q", r.URL.Query().Get("orgId"))
			}
			_, _ = w.Write([]byte(`{"credits":{"monthlyCredits":5,"purchasedCredits":2,"freeCredits":1}}`))
		case "/alpha/billing/subscriptions":
			_, _ = w.Write([]byte(`{"success":true,"data":null}`))
		case "/alpha/usage/summary":
			_, _ = w.Write([]byte(`{"totalCount":3,"totalCost":4,"periodBasis":"billing-period","periodStart":"2026-12-01T00:00:00Z"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := &Client{HTTP: server.Client(), CommandCodeBaseURL: server.URL}
	snapshot, err := client.Fetch(context.Background(), ProviderCommandCode, "user-key")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	usage := snapshot.CommandCode
	if usage == nil || usage.HasSub || usage.PlanName != "" {
		t.Fatalf("usage = %+v", usage)
	}
	if usage.TotalRemaining != 8 || usage.TotalPool != 12 || usage.Used != 4 || usage.UsagePercent < 33.33 || usage.UsagePercent > 33.34 {
		t.Fatalf("unknown plan credits = %+v", usage)
	}
	if usage.Requests != 3 {
		t.Errorf("requests = %d", usage.Requests)
	}
}

func TestFetchRejectsEmptyOrWhitespaceKeysAndUnknownProviders(t *testing.T) {
	client := &Client{OpenCodeGoUsageURL: "http://127.0.0.1:1/usage", CommandCodeBaseURL: "http://127.0.0.1:1"}
	if _, err := client.Fetch(context.Background(), ProviderOpenCodeGo, "  "); !errors.Is(err, ErrMissingKey) {
		t.Fatalf("empty key error = %v", err)
	}
	for _, key := range []string{"bad key", "bad\nkey", "bad\tkey"} {
		if _, err := client.Fetch(context.Background(), ProviderOpenCodeGo, key); !InvalidKey(err) {
			t.Fatalf("key %q error = %v, want invalid key", key, err)
		}
	}
	if _, err := client.Fetch(context.Background(), "unknown", "key"); err == nil {
		t.Fatal("unknown provider accepted")
	}
}

func TestFlexTimeParsesStringsSecondsAndMilliseconds(t *testing.T) {
	var parsed struct {
		Iso  flexTime `json:"iso"`
		Ms   flexTime `json:"ms"`
		Sec  flexTime `json:"sec"`
		Zero flexTime `json:"zero"`
		Null flexTime `json:"null"`
	}
	data := `{"iso":"2027-01-11T05:06:36.000Z","ms":1798288986213,"sec":1798288986,"zero":0,"null":null}`
	if err := json.Unmarshal([]byte(data), &parsed); err != nil {
		t.Fatal(err)
	}
	if !parsed.Iso.Time().Equal(time.Date(2027, 1, 11, 5, 6, 36, 0, time.UTC)) {
		t.Errorf("iso = %s", parsed.Iso.Time())
	}
	if !parsed.Ms.Time().Equal(time.UnixMilli(1798288986213)) || !parsed.Sec.Time().Equal(time.Unix(1798288986, 0)) {
		t.Errorf("ms=%s sec=%s", parsed.Ms.Time(), parsed.Sec.Time())
	}
	if !parsed.Zero.Time().IsZero() || !parsed.Null.Time().IsZero() {
		t.Errorf("zero=%s null=%s", parsed.Zero.Time(), parsed.Null.Time())
	}
}
