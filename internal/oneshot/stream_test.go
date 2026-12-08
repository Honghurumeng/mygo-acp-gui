package oneshot

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type chunkReader struct {
	io.Reader
	size int
}

func (r chunkReader) Read(p []byte) (int, error) {
	if len(p) > r.size {
		p = p[:r.size]
	}
	return r.Reader.Read(p)
}

func TestReadEventsChunkedLongLinesAndTail(t *testing.T) {
	longText := strings.Repeat("long answer 世界 ", 16<<10)
	message, err := json.Marshal(map[string]any{
		"type": "message_end",
		"message": map[string]any{
			"role": "assistant", "content": longText,
			"provider": "fake", "model": "final",
			"timestamp": 1700000001234,
			"usage":     map[string]int{"input": 10, "output": 6, "reasoning": 4},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Both the newline-terminated draft and the final tail are long. Their
	// different text and usage make an unconsumed tail observable.
	draft := `{"type":"message_end","message":{"role":"assistant","content":"` +
		strings.Repeat("draft ", 32<<10) + `","model":"draft","usage":{"totalTokens":1}}}`
	input := "{\"type\":\"session\",\"timestamp\":1700000000000}\n" +
		draft + "\nnoise\n{broken JSON\n" + string(message)
	want := Result{
		Text: longText, Provider: "fake", Model: "final", DurationMs: 1234,
		Tokens: Tokens{Total: 16, Input: 10, Output: 6, Thought: 4},
	}
	for _, size := range []int{1, 7, 32 << 10, 64 << 10} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			got := readEvents(chunkReader{Reader: strings.NewReader(input), size: size})
			if got.Text != want.Text {
				t.Fatalf("text was truncated: got %d bytes, want %d", len(got.Text), len(want.Text))
			}
			got.Text = ""
			metadata := want
			metadata.Text = ""
			if got != metadata {
				t.Fatalf("metadata = %+v, want %+v", got, metadata)
			}
		})
	}
}

func TestRunResultDrainsLargeFastJSONLAndTail(t *testing.T) {
	streamFile := filepath.Join(t.TempDir(), "stdout.jsonl")
	f, err := os.Create(streamFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	// Several MiB of fast events must not race Wait, collect the whole stream,
	// or hide the last message behind an earlier draft's answer and usage.
	update := `{"type":"message_update","message":{"role":"assistant","content":"` +
		strings.Repeat("delta", 128) + "\"}}\n"
	for range 8192 {
		if _, err := io.WriteString(f, update); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := io.WriteString(f, `{"type":"message_end","message":{"role":"assistant","content":"draft","usage":{"totalTokens":1}}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	want := Result{
		Text:     strings.TrimSpace(strings.Repeat("final-答案 ", 32<<10)),
		Provider: "fake", Model: "final-model", DurationMs: 3210,
		Tokens: Tokens{Total: 4242, Input: 4000, Output: 200, Thought: 100, CachedRead: 35, CachedWrite: 7},
		Cost:   0.03125, StopReason: "stop",
	}
	last, err := json.Marshal(map[string]any{
		"type": "message_end",
		"message": map[string]any{
			"role": "assistant", "content": "  " + want.Text + "  ",
			"provider": want.Provider, "model": want.Model,
			"durationMs": want.DurationMs, "stopReason": want.StopReason,
			"usage": map[string]any{
				"totalTokens": 4242, "input": 4000, "output": 200, "reasoning": 100,
				"cacheRead": 35, "cacheWrite": 7, "cost": map[string]float64{"total": want.Cost},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Deliberately omit the final newline. The last answer is also much larger
	// than bufio.Scanner's default line limit and the OS pipe buffer.
	if _, err := f.Write(last); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	path := writePI(t, `cat > /dev/null
cat "$JSONL_FILE"`)
	got, err := RunResult(context.Background(), Request{
		Path: path, Prompt: "hi", Timeout: 15 * time.Second,
		Env: append(os.Environ(), "JSONL_FILE="+streamFile),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != want.Text {
		t.Fatalf("final text was truncated: got %d bytes, want %d", len(got.Text), len(want.Text))
	}
	got.Text, want.Text = "", ""
	if got != want {
		t.Fatalf("final metadata = %+v, want %+v", got, want)
	}
}
