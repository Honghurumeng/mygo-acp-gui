package acp

import (
	"encoding/json"
	"testing"
)

func TestListSessionsParamsMarshalsExplicitNullCwd(t *testing.T) {
	data, err := json.Marshal(ListSessionsParams{})
	if err != nil {
		t.Fatal(err)
	}
	// Omitted cwd makes pi-acp fall back to the process workspace. The GUI
	// needs an explicit null to import every workspace.
	if string(data) != `{"cwd":null}` {
		t.Fatalf("empty filter = %s, want {\"cwd\":null}", data)
	}

	cwd := "/work"
	data, err = json.Marshal(ListSessionsParams{Cwd: &cwd, Cursor: "50"})
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"cwd":"/work","cursor":"50"}` {
		t.Fatalf("scoped filter = %s", data)
	}
}

func TestSessionSummaryDetectsOpenCodeChild(t *testing.T) {
	var result ListSessionsResult
	raw := `{"sessions":[
		{"sessionId":"ses_parent","title":"Parent"},
		{"sessionId":"ses_child","title":"Child","_meta":{"opencode/child-session":{
			"id":"ses_child","parentID":"ses_parent","title":"Child"}}}
	]}`
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Sessions) != 2 {
		t.Fatalf("summaries = %+v", result.Sessions)
	}
	if result.Sessions[0].IsOpenCodeChild() {
		t.Error("top-level session was treated as a child")
	}
	if !result.Sessions[1].IsOpenCodeChild() {
		t.Error("OpenCode child session was not recognized")
	}
}
