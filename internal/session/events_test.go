package session

import (
	"encoding/json"
	"testing"
)

func TestParseEventPiAcpMeta(t *testing.T) {
	tests := []struct {
		name        string
		meta        string
		startupInfo bool
		notice      *Notice
	}{
		{
			name:        "startup info",
			meta:        `{"piAcp":{"startupInfo":true}}`,
			startupInfo: true,
		},
		{
			name:   "adapter notice",
			meta:   `{"piAcp":{"notice":{"kind":"auto_retry","level":"warning"}}}`,
			notice: &Notice{Kind: "auto_retry", Level: "warning"},
		},
		{
			name:   "extension notify",
			meta:   `{"piAcp":{"notify":{"level":"error"}}}`,
			notice: &Notice{Kind: "extension", Level: "error"},
		},
		{name: "no pi meta"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			update := `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"status"}`
			if tc.meta != "" {
				update += `,"_meta":` + tc.meta
			}
			update += `}`
			ev := parseEvent(nil, json.RawMessage(`{"sessionId":"s","update":`+update+`}`))
			if ev == nil {
				t.Fatal("parseEvent returned nil")
			}
			if ev.Text != "status" {
				t.Errorf("text = %q", ev.Text)
			}
			if ev.StartupInfo != tc.startupInfo {
				t.Errorf("startupInfo = %v, want %v", ev.StartupInfo, tc.startupInfo)
			}
			if tc.notice == nil {
				if ev.Notice != nil {
					t.Errorf("notice = %+v, want nil", ev.Notice)
				}
				return
			}
			if ev.Notice == nil || *ev.Notice != *tc.notice {
				t.Errorf("notice = %+v, want %+v", ev.Notice, tc.notice)
			}
		})
	}
}

func TestParseEventPiAcpStatusMeta(t *testing.T) {
	ev := parseEvent(nil, json.RawMessage(`{"sessionId":"s","update":`+
		`{"sessionUpdate":"session_info_update","_meta":{"piAcp":{"status":`+
		`{"key":" acp-gui-tps ","text":"{\"state\":\"running\",\"tps\":38.2}"}}}}}`))
	if ev == nil || ev.Status == nil {
		t.Fatalf("status meta not parsed: %+v", ev)
	}
	if ev.Status.Key != "acp-gui-tps" || ev.Status.Text != `{"state":"running","tps":38.2}` {
		t.Errorf("status = %+v", ev.Status)
	}

	cleared := parseEvent(nil, json.RawMessage(`{"sessionId":"s","update":`+
		`{"sessionUpdate":"session_info_update","_meta":{"piAcp":{"status":`+
		`{"key":"acp-gui-tps","text":null}}}}}`))
	if cleared == nil || cleared.Status == nil || cleared.Status.Key != "acp-gui-tps" || cleared.Status.Text != "" {
		t.Fatalf("cleared status = %+v", cleared)
	}

	if other := parseEvent(nil, json.RawMessage(`{"sessionId":"s","update":`+
		`{"sessionUpdate":"session_info_update","_meta":{"piAcp":{}}}}`)); other == nil || other.Status != nil {
		t.Fatalf("absent status = %+v", other)
	}
}

func TestParseEventReplayMeta(t *testing.T) {
	update := `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"hi"},` +
		`"_meta":{"piAcp":{"replay":{"key":"replay-3","timestamp":1700000000000}}}}`
	ev := parseEvent(nil, json.RawMessage(`{"sessionId":"s","update":`+update+`}`))
	if ev == nil || ev.Replay == nil {
		t.Fatalf("replay meta not parsed: %+v", ev)
	}
	if ev.Replay.Key != "replay-3" {
		t.Errorf("key = %q", ev.Replay.Key)
	}
	if got, want := ev.Replay.Timestamp.UnixMilli(), int64(1700000000000); got != want {
		t.Errorf("timestamp = %d, want %d", got, want)
	}
}

func TestParseEventKeepsImageContentBlocks(t *testing.T) {
	update := `{"sessionUpdate":"user_message_chunk","content":{"type":"image","mimeType":"image/png","data":"aGVsbG8="}}`
	ev := parseEvent(nil, json.RawMessage(`{"sessionId":"s","update":`+update+`}`))
	if ev == nil {
		t.Fatal("parseEvent returned nil")
	}
	if ev.Text != "" {
		t.Errorf("text = %q", ev.Text)
	}
	if len(ev.Content) != 1 || ev.Content[0].Type != "image" || ev.Content[0].Data != "aGVsbG8=" {
		t.Fatalf("content = %+v", ev.Content)
	}
}

func TestParseEventKeepsTextAndImageOrder(t *testing.T) {
	update := `{"sessionUpdate":"user_message_chunk","content":[` +
		`{"type":"text","text":"look"},` +
		`{"type":"image","mimeType":"image/png","data":"aGVsbG8="},` +
		`{"type":"text","text":" please"}]}`
	ev := parseEvent(nil, json.RawMessage(`{"sessionId":"s","update":`+update+`}`))
	if ev == nil {
		t.Fatal("parseEvent returned nil")
	}
	if ev.Text != "look please" {
		t.Errorf("text = %q", ev.Text)
	}
	if len(ev.Content) != 3 || ev.Content[1].Type != "image" {
		t.Fatalf("content = %+v", ev.Content)
	}
}

func TestParseEventSubagentUpdate(t *testing.T) {
	update := `{"sessionUpdate":"subagent_update","sessionId":"child-1",` +
		`"title":"Researcher","description":"Inspects files","cwd":"/tmp/work",` +
		`"capabilities":{"cancel":{}},"state":{"state":"idle","stopReason":"end_turn"}}`
	ev := parseEvent(nil, json.RawMessage(`{"sessionId":"parent","update":`+update+`}`))
	if ev == nil || ev.Subagent == nil {
		t.Fatalf("subagent update not parsed: %+v", ev)
	}
	sub := ev.Subagent
	if sub.SessionID != "child-1" || sub.Title == nil || *sub.Title != "Researcher" {
		t.Errorf("subagent identity = %+v", sub)
	}
	if sub.Description == nil || *sub.Description != "Inspects files" || !sub.CWDKnown || sub.CWD != "/tmp/work" {
		t.Errorf("subagent metadata = %+v", sub)
	}
	if !sub.StateKnown || sub.State != "idle" || sub.StopReason != "end_turn" {
		t.Errorf("subagent state = %+v", sub)
	}
	if !sub.CancelKnown || !sub.CanCancel {
		t.Errorf("subagent cancel capability = %+v", sub)
	}
}

func TestParseEventLegacySubagentUpdates(t *testing.T) {
	spawned := parseEvent(nil, json.RawMessage(`{"sessionId":"parent","update":`+
		`{"sessionUpdate":"subagent_spawned","subagentSessionId":"child-1","name":"Worker","task":"Run tests"}}`))
	if spawned == nil || spawned.Subagent == nil || spawned.Subagent.SessionID != "child-1" ||
		spawned.Subagent.Title == nil || *spawned.Subagent.Title != "Worker" || spawned.Subagent.State != "running" {
		t.Fatalf("legacy spawn not normalized: %+v", spawned)
	}
	finished := parseEvent(nil, json.RawMessage(`{"sessionId":"parent","update":`+
		`{"sessionUpdate":"subagent_state_update","subagentSessionId":"child-1","state":"completed"}}`))
	if finished == nil || finished.Subagent == nil || !finished.Subagent.StateKnown || finished.Subagent.State != "completed" {
		t.Fatalf("legacy state not normalized: %+v", finished)
	}
}

func TestParseEventChunkMessageID(t *testing.T) {
	thought := parseEvent(nil, json.RawMessage(`{"sessionId":"s","update":`+
		`{"sessionUpdate":"agent_thought_chunk","messageId":"msg-1:reasoning:0",`+
		`"content":{"type":"text","text":"plan"}}}`))
	if thought == nil || thought.MessageID != "msg-1:reasoning:0" || thought.Text != "plan" {
		t.Fatalf("thought chunk = %+v", thought)
	}
	text := parseEvent(nil, json.RawMessage(`{"sessionId":"s","update":`+
		`{"sessionUpdate":"agent_message_chunk","messageId":"msg-1",`+
		`"content":{"type":"text","text":"answer"}}}`))
	if text == nil || text.MessageID != "msg-1" || text.Text != "answer" {
		t.Fatalf("text chunk = %+v", text)
	}
}

func TestParseEventOpenCodeChildSession(t *testing.T) {
	update := `{"sessionUpdate":"tool_call","toolCallId":"ses_child:call_1",` +
		`"title":"read README.md","kind":"read","status":"pending",` +
		`"_meta":{"opencode/child-session":{"id":"ses_child","parentID":"ses_parent",` +
		`"depth":1,"title":"Explore repository"}}}`
	ev := parseEvent(nil, json.RawMessage(`{"sessionId":"ses_parent","update":`+update+`}`))
	if ev == nil || ev.ToolCall == nil || ev.ChildSession == nil {
		t.Fatalf("child tool call not parsed: %+v", ev)
	}
	if ev.SessionID != "ses_parent" || ev.ChildSession.ID != "ses_child" ||
		ev.ChildSession.ParentID != "ses_parent" || ev.ChildSession.Depth != 1 ||
		ev.ChildSession.Title != "Explore repository" {
		t.Errorf("child session = %+v (envelope %q)", ev.ChildSession, ev.SessionID)
	}

	parent := parseEvent(nil, json.RawMessage(`{"sessionId":"ses_parent","update":`+
		`{"sessionUpdate":"tool_call","toolCallId":"call_2","title":"shell","kind":"execute"}}`))
	if parent == nil || parent.ChildSession != nil {
		t.Errorf("parent tool call got a child session: %+v", parent)
	}
}

func TestParseChildUpdate(t *testing.T) {
	status := parseChildUpdate(nil, json.RawMessage(`{"rootSessionId":"root","childSessionId":"child",`+
		`"parentSessionId":"root","depth":1,"title":"Researcher","type":"status","status":"running"}`))
	if status == nil || status.Subagent == nil || status.ChildSession == nil {
		t.Fatalf("status update not parsed: %+v", status)
	}
	if status.SessionID != "root" || status.Subagent.SessionID != "child" ||
		status.Subagent.State != "running" || !status.Subagent.StateKnown || !status.Subagent.Live {
		t.Errorf("status = %+v (envelope %q)", status.Subagent, status.SessionID)
	}
	if status.Subagent.Title == nil || *status.Subagent.Title != "Researcher" {
		t.Errorf("status title = %+v", status.Subagent.Title)
	}
	if status.ChildSession.ID != "child" || status.ChildSession.ParentID != "root" ||
		status.ChildSession.Depth != 1 || !status.ChildSession.Live {
		t.Errorf("child session = %+v", status.ChildSession)
	}

	failed := parseChildUpdate(nil, json.RawMessage(`{"rootSessionId":"root","childSessionId":"child",`+
		`"parentSessionId":"root","type":"status","status":"failed",`+
		`"error":{"type":"provider","message":"model unavailable"}}`))
	if failed == nil || failed.Subagent == nil || failed.Subagent.State != "failed" ||
		failed.Subagent.Error != "model unavailable" {
		t.Fatalf("failed status = %+v", failed)
	}
	unstructured := parseChildUpdate(nil, json.RawMessage(`{"rootSessionId":"root","childSessionId":"child",`+
		`"parentSessionId":"root","type":"status","status":"failed","error":"boom"}`))
	if unstructured == nil || unstructured.Subagent == nil || unstructured.Subagent.Error != "boom" {
		t.Fatalf("unstructured failure = %+v", unstructured)
	}

	update := parseChildUpdate(nil, json.RawMessage(`{"rootSessionId":"root","childSessionId":"child",`+
		`"parentSessionId":"root","depth":1,"title":"Researcher","type":"update",`+
		`"update":{"sessionUpdate":"agent_message_chunk","messageId":"m1",`+
		`"content":{"type":"text","text":"hello"}}}`))
	if update == nil || update.SessionID != "child" || update.Text != "hello" ||
		update.Kind != UpdateMessageChunk {
		t.Fatalf("child chunk = %+v", update)
	}
	if update.ChildSession == nil || update.ChildSession.ID != "child" ||
		update.ChildSession.ParentID != "root" || !update.ChildSession.Live {
		t.Errorf("child chunk identity = %+v", update.ChildSession)
	}

	for _, tc := range []struct{ in, want string }{
		{"created", "starting"},
		{"running", "running"},
		{"completed", "completed"},
		{"interrupted", "cancelled"},
		{"failed", "failed"},
	} {
		if got := childUpdateState(tc.in); got != tc.want {
			t.Errorf("childUpdateState(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestChildUpdateNotificationDelivers(t *testing.T) {
	var got []Event
	s := &Session{eventsActive: true, cfg: Config{OnUpdate: func(ev Event) {
		got = append(got, ev)
	}}}
	s.handleNotification(ChildUpdateMethod, json.RawMessage(`{"rootSessionId":"root",`+
		`"childSessionId":"child","parentSessionId":"root","title":"Researcher",`+
		`"type":"status","status":"running"}`))
	s.handleNotification(ChildUpdateMethod, json.RawMessage(`{"rootSessionId":"root",`+
		`"childSessionId":"child","parentSessionId":"root","type":"update",`+
		`"update":{"sessionUpdate":"agent_message_chunk","messageId":"m1",`+
		`"content":{"type":"text","text":"hello"}}}`))
	if len(got) != 2 {
		t.Fatalf("delivered %d events, want 2: %+v", len(got), got)
	}
	if got[0].Subagent == nil || got[0].Subagent.SessionID != "child" ||
		got[0].Subagent.State != "running" || !got[0].Subagent.Live {
		t.Errorf("status event = %+v", got[0].Subagent)
	}
	if got[1].ChildSession == nil || got[1].ChildSession.ID != "child" ||
		!got[1].ChildSession.Live || got[1].Text != "hello" || got[1].SessionID != "child" {
		t.Errorf("child chunk event = %+v", got[1])
	}
}

func TestParseEventSessionMessage(t *testing.T) {
	update := `{"sessionUpdate":"session_message","messageId":"child-message",` +
		`"senderSessionId":"parent","recipientSessionId":"child-1",` +
		`"senderMessageId":"parent-message","content":[{"type":"text","text":"Inspect files"}]}`
	ev := parseEvent(nil, json.RawMessage(`{"sessionId":"child-1","update":`+update+`}`))
	if ev == nil || ev.SessionMessage == nil {
		t.Fatalf("session message not parsed: %+v", ev)
	}
	message := ev.SessionMessage
	if message.MessageID != "child-message" || message.SenderSessionID != "parent" ||
		message.RecipientSessionID != "child-1" || message.SenderMessageID != "parent-message" {
		t.Errorf("session message identity = %+v", message)
	}
	if ev.Text != "Inspect files" || len(ev.Content) != 1 {
		t.Errorf("session message content = %q / %+v", ev.Text, ev.Content)
	}
}

func TestParseEventPlanMeta(t *testing.T) {
	update := `{"sessionUpdate":"plan","entries":[` +
		`{"content":"plain","status":"pending","priority":"high"},` +
		`{"content":"[Explore] find auth","status":"in_progress","priority":"medium",` +
		`"_meta":{"piAcp":{"section":"plan"}}},` +
		`{"content":"[Explore] find auth (failed)","status":"completed","priority":"medium",` +
		`"_meta":{"piAcp":{"section":"agents","subagent":{"id":"gui-1","description":"find auth",` +
		`"task":"Inspect the auth flow.","result":"found 3 files","error":"boom","durationMs":2300,` +
		`"provider":"anthropic","model":"claude-sonnet-4-5","thinking":"high",` +
		`"tokens":12345,"inputTokens":3000,"outputTokens":345,"cacheReadTokens":9000,` +
		`"cacheWriteTokens":400,"parentTurn":3}}}},` +
		`{"content":"other","status":"completed","priority":"low","_meta":{"vendor":{}}},` +
		`{"content":"spaced","status":"completed","priority":"low","_meta":{"piAcp":{"section":" agents "}}}` +
		`]}`
	ev := parseEvent(nil, json.RawMessage(`{"sessionId":"s","update":`+update+`}`))
	if ev == nil || len(ev.Plan) != 5 {
		t.Fatalf("plan not parsed: %+v", ev)
	}

	if entry := ev.Plan[0]; entry.Section != "" || entry.Agent != nil {
		t.Errorf("plain entry = %+v, want no section or agent", entry)
	}
	if entry := ev.Plan[1]; entry.Section != PlanSectionPlan || entry.Agent != nil {
		t.Errorf("plan entry = %+v, want section %q", entry, PlanSectionPlan)
	}
	agentEntry := ev.Plan[2]
	if agentEntry.Section != PlanSectionAgents || !agentEntry.IsAgent() {
		t.Errorf("agent entry section = %q, want %q", agentEntry.Section, PlanSectionAgents)
	}
	if agentEntry.Agent == nil {
		t.Fatal("agent preview not parsed")
	}
	if agentEntry.Agent.ID != "gui-1" || agentEntry.Agent.Description != "find auth" ||
		agentEntry.Agent.Task != "Inspect the auth flow." || agentEntry.Agent.Result != "found 3 files" ||
		agentEntry.Agent.Error != "boom" || agentEntry.Agent.DurationMS != 2300 ||
		agentEntry.Agent.Provider != "anthropic" || agentEntry.Agent.Model != "claude-sonnet-4-5" ||
		agentEntry.Agent.Thinking != "high" || agentEntry.Agent.Tokens != 12345 ||
		agentEntry.Agent.InputTokens != 3000 || agentEntry.Agent.OutputTokens != 345 ||
		agentEntry.Agent.CacheReadTokens != 9000 || agentEntry.Agent.CacheWriteTokens != 400 ||
		agentEntry.Agent.ParentTurn != 3 {
		t.Errorf("agent detail = %+v", agentEntry.Agent)
	}
	if entry := ev.Plan[3]; entry.Section != "" || entry.Agent != nil {
		t.Errorf("unknown meta = %+v, want no section or agent", entry)
	}
	if entry := ev.Plan[4]; entry.Section != PlanSectionAgents {
		t.Errorf("section = %q, want trimmed %q", entry.Section, PlanSectionAgents)
	}
}
