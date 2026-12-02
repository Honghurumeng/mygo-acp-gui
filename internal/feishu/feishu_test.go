package feishu

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestValidateWebhook(t *testing.T) {
	valid := []string{
		"https://open.feishu.cn/open-apis/bot/v2/hook/00000000-1111-2222-3333-444444444444",
		"https://open.larksuite.com/open-apis/bot/v2/hook/abc?x=1",
	}
	for _, address := range valid {
		if err := ValidateWebhook(address); err != nil {
			t.Errorf("ValidateWebhook(%q) = %v", address, err)
		}
	}
	invalid := []struct {
		address string
		want    string
	}{
		{"", "empty"},
		{"open.feishu.cn/open-apis/bot/v2/hook/abc", "absolute"},
		{"http://open.feishu.cn/open-apis/bot/v2/hook/abc", "https://"},
		{"https://open.feishu.cn/open-apis/bot/v2/hook/", "custom-bot webhook"},
		{"https://example.com/chat/abc", "custom-bot webhook"},
	}
	for _, tc := range invalid {
		err := ValidateWebhook(tc.address)
		if err == nil {
			t.Errorf("ValidateWebhook(%q) = nil, want %q", tc.address, tc.want)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ValidateWebhook(%q) = %q, want %q", tc.address, err, tc.want)
		}
	}
}

func TestSignMatchesTheDocumentedAlgorithm(t *testing.T) {
	// The key is "timestamp\nsecret", the message is empty; the value was
	// computed with the Python sample of the custom-bot guide.
	if got := Sign("demo", 1599360473); got != "l1N0gAcBjdwBvGm1xMjOF0XSyaLRpR7tuO5dHfhAYc8=" {
		t.Fatalf("Sign = %q", got)
	}
}

func TestSendTextPostsOneTextMessage(t *testing.T) {
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("content type = %q", ct)
		}
		body, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"StatusCode":0,"StatusMessage":"success","code":0,"msg":"success","data":{}}`))
	}))
	defer server.Close()

	if err := Send(context.Background(), nil, server.URL+"/hook/abc", "", Message{Text: "ACP GUI · Task complete\nhello"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	var got struct {
		MsgType string `json:"msg_type"`
		Content struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if got.MsgType != "text" || got.Content.Text != "ACP GUI · Task complete\nhello" {
		t.Errorf("posted body = %q", body)
	}
}

func TestSendCardPostsAnInteractiveMessage(t *testing.T) {
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{}}`))
	}))
	defer server.Close()

	card := NoticeCard("Task complete", "chat", "the answer", "pi · repo · 15:04", "green")
	if err := Send(context.Background(), nil, server.URL+"/hook/abc", "", Message{Card: &card}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	var got struct {
		MsgType string `json:"msg_type"`
		Card    struct {
			Config struct {
				WidthMode string `json:"width_mode"`
			} `json:"config"`
			Header struct {
				Title struct {
					Tag     string `json:"tag"`
					Content string `json:"content"`
				} `json:"title"`
				Subtitle struct {
					Content string `json:"content"`
				} `json:"subtitle"`
				Template string `json:"template"`
			} `json:"header"`
			Elements []struct {
				Tag  string `json:"tag"`
				Text struct {
					Tag     string `json:"tag"`
					Content string `json:"content"`
				} `json:"text"`
				Elements []struct {
					Content string `json:"content"`
				} `json:"elements"`
			} `json:"elements"`
		} `json:"card"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if got.MsgType != "interactive" {
		t.Errorf("msg_type = %q, want interactive", got.MsgType)
	}
	if got.Card.Config.WidthMode != "compact" {
		t.Errorf("width_mode = %q", got.Card.Config.WidthMode)
	}
	if got.Card.Header.Title.Content != "Task complete" || got.Card.Header.Title.Tag != "plain_text" {
		t.Errorf("header title = %+v", got.Card.Header.Title)
	}
	if got.Card.Header.Subtitle.Content != "chat" || got.Card.Header.Template != "green" {
		t.Errorf("header = %+v", got.Card.Header)
	}
	if len(got.Card.Elements) != 3 {
		t.Fatalf("elements = %+v, want body, divider and footer", got.Card.Elements)
	}
	if got.Card.Elements[0].Tag != "div" || got.Card.Elements[0].Text.Content != "the answer" {
		t.Errorf("body element = %+v", got.Card.Elements[0])
	}
	if got.Card.Elements[1].Tag != "hr" || got.Card.Elements[2].Tag != "note" {
		t.Errorf("footer elements = %+v", got.Card.Elements[1:])
	}
	if len(got.Card.Elements[2].Elements) != 1 || got.Card.Elements[2].Elements[0].Content != "pi · repo · 15:04" {
		t.Errorf("footer = %+v", got.Card.Elements[2])
	}
}

func TestSendSignsTheRequest(t *testing.T) {
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{}}`))
	}))
	defer server.Close()

	card := NoticeCard("Test", "", "hello", "", "blue")
	if err := Send(context.Background(), nil, server.URL+"/hook/abc", "s3cret", Message{Card: &card}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	var got struct {
		Timestamp string `json:"timestamp"`
		Sign      string `json:"sign"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	timestamp, err := strconv.ParseInt(got.Timestamp, 10, 64)
	if err != nil {
		t.Fatalf("timestamp %q: %v", got.Timestamp, err)
	}
	if want := Sign("s3cret", timestamp); got.Sign != want {
		t.Errorf("sign = %q, want %q", got.Sign, want)
	}
}

// A bot without 签名校验 also accepts the extra fields; a bot with it rejects
// a post that lacks them, which is why the secret is part of the settings.
func TestSendWithoutSecretOmitsTheSignature(t *testing.T) {
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{}}`))
	}))
	defer server.Close()

	if err := Send(context.Background(), nil, server.URL+"/hook/abc", "", Message{Text: "hi"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if strings.Contains(string(body), `"sign"`) || strings.Contains(string(body), `"timestamp"`) {
		t.Errorf("unsigned body = %q", body)
	}
}

func TestSendReportsRejection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":19021,"msg":"sign match fail or timestamp is not within one hour from current time","data":{}}`))
	}))
	defer server.Close()

	err := Send(context.Background(), nil, server.URL+"/hook/abc", "wrong", Message{Text: "hi"})
	if err == nil {
		t.Fatal("Send accepted a rejected message")
	}
	if !strings.Contains(err.Error(), "sign match fail") || !strings.Contains(err.Error(), "19021") {
		t.Errorf("error = %q, want the reason and code", err)
	}
}

func TestSendReportsHTTPFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusBadGateway)
	}))
	defer server.Close()

	err := Send(context.Background(), nil, server.URL+"/hook/abc", "", Message{Text: "hi"})
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("error = %v, want the HTTP status", err)
	}
}

func TestSendRejectsBadInput(t *testing.T) {
	if err := Send(context.Background(), nil, "", "", Message{Text: "hi"}); err == nil {
		t.Error("empty address accepted")
	}
	if err := Send(context.Background(), nil, "https://open.feishu.cn/open-apis/bot/v2/hook/abc", "", Message{}); err == nil {
		t.Error("empty message accepted")
	}
	if err := Send(context.Background(), nil, "not a url", "", Message{Text: "hi"}); err == nil {
		t.Error("relative address accepted")
	}
}

// A card body that would exceed the webhook limit is reported before the
// request instead of coming back as Feishu's 9499.
func TestSendRejectsAnOversizedMessage(t *testing.T) {
	card := NoticeCard("Task complete", "chat", strings.Repeat("x", 21<<10), "", "green")
	err := Send(context.Background(), nil, "https://open.feishu.cn/open-apis/bot/v2/hook/abc", "", Message{Card: &card})
	if err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("error = %v, want the size limit", err)
	}
}

// A redirect would post the message and its signature to another host, so the
// client answers the 3xx as a failure instead.
func TestSendDoesNotFollowRedirects(t *testing.T) {
	var reached int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached++
		_, _ = w.Write([]byte(`{"code":0,"msg":"success"}`))
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()

	err := Send(context.Background(), nil, redirect.URL+"/hook/abc", "s3cret", Message{Text: "hi"})
	if err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatalf("error = %v, want the redirect status", err)
	}
	if reached != 0 {
		t.Fatalf("redirect target received %d requests, want none", reached)
	}
}
