// Package feishu posts notifications to a Feishu (Lark) group through a
// custom bot's incoming webhook.
//
// The app only posts to the address the bot's settings show and never handles
// the bot's other credentials; the signature secret is optional and only used
// when the bot has 签名校验 turned on. Feishu answers a JSON envelope whose
// code is zero on success, so a rejected message reaches the user instead of
// looking like a sent one.
package feishu

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/netproxy"
)

// PostTimeout bounds one webhook post. A slow endpoint must not queue the
// notifications that follow it.
const PostTimeout = 5 * time.Second

const (
	// hookPath is the API path an incoming webhook of a custom bot uses. It is
	// the same on open.feishu.cn and open.larksuite.com.
	hookPath = "/open-apis/bot/v2/hook/"
	// maxBody is the request size Feishu accepts; a bigger body is rejected
	// with code 9499, so the app reports it before the request.
	maxBody = 20 << 10
	// maxResponse keeps a misbehaving endpoint from streaming into memory;
	// Feishu answers with a small JSON envelope.
	maxResponse = 8 << 10
)

// Message is one webhook post: a plain text or one interactive card. The app
// sends cards, which show a colored header and a footer; Text stays for
// callers that only need a line.
type Message struct {
	Text string
	Card *Card
}

// Card is an interactive card in the 1.0 JSON structure. 1.0 is what every
// client renders; the 2.0 structure needs Feishu 7.20 or newer and shows only
// the title on older clients.
type Card struct {
	Config   CardConfig    `json:"config,omitzero"`
	Header   CardHeader    `json:"header"`
	Elements []CardElement `json:"elements,omitempty"`
}

// CardConfig is the card's global behavior.
type CardConfig struct {
	// WidthMode is compact (400px), fill (the chat width) or default.
	WidthMode string `json:"width_mode,omitempty"`
}

// CardHeader is the colored title at the top of a card. Template names the
// color: blue, wathet, turquoise, green, yellow, orange, red, carmine, violet,
// purple, indigo, grey or default.
type CardHeader struct {
	Title    CardText `json:"title"`
	Subtitle CardText `json:"subtitle,omitzero"`
	Template string   `json:"template,omitempty"`
}

// CardText is one text run; Tag is plain_text or lark_md.
type CardText struct {
	Tag     string `json:"tag"`
	Content string `json:"content"`
}

// CardElement is one body element: a div paragraph, an hr divider or a note
// footer. Only the fields of its Tag are written.
type CardElement struct {
	Tag      string     `json:"tag"`
	Text     *CardText  `json:"text,omitempty"`
	Elements []CardText `json:"elements,omitempty"`
}

// NoticeCard builds the card the app sends for one notification: a colored
// header with the event and the conversation, a plain-text body, and a grey
// footer line with the agent, workspace and time. Plain text keeps an agent's
// own Markdown out of the card renderer, which would render it half-cut.
func NoticeCard(title, subtitle, body, footer, template string) Card {
	card := Card{
		Config: CardConfig{WidthMode: "compact"},
		Header: CardHeader{
			Title:    CardText{Tag: "plain_text", Content: title},
			Template: template,
		},
	}
	if subtitle = strings.TrimSpace(subtitle); subtitle != "" {
		card.Header.Subtitle = CardText{Tag: "plain_text", Content: subtitle}
	}
	if body = strings.TrimSpace(body); body != "" {
		card.Elements = append(card.Elements, CardElement{
			Tag:  "div",
			Text: &CardText{Tag: "plain_text", Content: body},
		})
	}
	if footer = strings.TrimSpace(footer); footer != "" {
		if len(card.Elements) > 0 {
			card.Elements = append(card.Elements, CardElement{Tag: "hr"})
		}
		card.Elements = append(card.Elements, CardElement{
			Tag:      "note",
			Elements: []CardText{{Tag: "plain_text", Content: footer}},
		})
	}
	return card
}

// message and envelope are the JSON documents of one post and its answer.
type message struct {
	// Timestamp and Sign are present only for a bot with 签名校验.
	Timestamp string   `json:"timestamp,omitempty"`
	Sign      string   `json:"sign,omitempty"`
	MsgType   string   `json:"msg_type"`
	Content   *content `json:"content,omitempty"`
	Card      *Card    `json:"card,omitempty"`
}

type content struct {
	Text string `json:"text"`
}

// envelope is the answer of both API generations: code/msg on the current one,
// StatusCode/StatusMessage on the older one, whose fields Feishu keeps as
// redundant compatibility fields.
type envelope struct {
	Code          int    `json:"code"`
	Msg           string `json:"msg"`
	StatusCode    int    `json:"StatusCode"`
	StatusMessage string `json:"StatusMessage"`
}

// ValidateWebhook reports whether address can be saved as a webhook: the
// https address of a Feishu custom-bot incoming webhook. It catches a pasted
// group link or a missing scheme before the app treats the setting as usable.
func ValidateWebhook(address string) error {
	parsed, err := parse(address)
	if err != nil {
		return err
	}
	if parsed.Scheme != "https" {
		return errors.New("feishu: the webhook address must start with https://")
	}
	token := strings.TrimPrefix(parsed.Path, hookPath)
	if token == parsed.Path || strings.Trim(token, "/") == "" {
		return fmt.Errorf("feishu: %s is not a Feishu custom-bot webhook (%s…)", address, hookPath)
	}
	return nil
}

// parse accepts an absolute http(s) address. Send stays usable with a test
// server, while ValidateWebhook adds the https and webhook-path rules.
func parse(address string) (*url.URL, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return nil, errors.New("feishu: the webhook address is empty")
	}
	parsed, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("feishu: invalid webhook address: %w", err)
	}
	if parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, fmt.Errorf("feishu: %q is not an absolute http(s) address", address)
	}
	return parsed, nil
}

// Sign is the signature one post carries: the base64 of
// HMAC-SHA256(key=timestamp+"\n"+secret, message=""), which is the algorithm
// of a custom bot's 签名校验. Feishu accepts a timestamp within an hour.
func Sign(secret string, timestamp int64) string {
	signer := hmac.New(sha256.New, []byte(strconv.FormatInt(timestamp, 10)+"\n"+secret))
	return base64.StdEncoding.EncodeToString(signer.Sum(nil))
}

// Send posts msg to the webhook at address. A non-empty secret signs the
// request, as a bot with 签名校验 requires; a bot without it ignores the two
// signature fields. A nil client uses a client with PostTimeout.
func Send(ctx context.Context, client *http.Client, address, secret string, msg Message) error {
	address = strings.TrimSpace(address)
	if _, err := parse(address); err != nil {
		return err
	}
	body := message{MsgType: "text", Content: &content{Text: strings.TrimSpace(msg.Text)}}
	switch {
	case msg.Card != nil:
		body.MsgType, body.Content, body.Card = "interactive", nil, msg.Card
	case body.Content.Text == "":
		return errors.New("feishu: the message is empty")
	}
	if secret = strings.TrimSpace(secret); secret != "" {
		timestamp := time.Now().Unix()
		body.Timestamp = strconv.FormatInt(timestamp, 10)
		body.Sign = Sign(secret, timestamp)
	}
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("feishu: encode message: %w", err)
	}
	if len(data) > maxBody {
		return fmt.Errorf("feishu: the message is %d bytes; a webhook accepts at most %d", len(data), maxBody)
	}
	if client == nil {
		// A webhook address never redirects; following one would post the
		// message (and the signature) to wherever it points.
		client = &http.Client{
			Timeout:   PostTimeout,
			Transport: netproxy.Transport(),
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("feishu: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "acp-gui")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("feishu: post message: %w", err)
	}
	defer resp.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return fmt.Errorf("feishu: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("feishu: %s answered %s: %s", address, resp.Status, detail(reply))
	}
	var answer envelope
	if err := json.Unmarshal(reply, &answer); err != nil {
		return fmt.Errorf("feishu: unexpected response: %s", detail(reply))
	}
	if answer.Code != 0 || answer.StatusCode != 0 {
		code, reason := answer.Code, answer.Msg
		if code == 0 {
			code, reason = answer.StatusCode, answer.StatusMessage
		}
		if reason = strings.TrimSpace(reason); reason == "" {
			reason = "the webhook rejected the message"
		}
		return fmt.Errorf("feishu: %s (code %d)", reason, code)
	}
	return nil
}

// detail flattens a response body for an error message.
func detail(reply []byte) string {
	text := strings.Join(strings.Fields(string(reply)), " ")
	if len(text) > 200 {
		text = text[:200] + "…"
	}
	if text == "" {
		return "(empty response)"
	}
	return text
}
