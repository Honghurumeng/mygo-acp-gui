package acp

import (
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

func TestLineReader(t *testing.T) {
	u2028 := string(rune(0x2028))
	input := "one\n" + "two\r\n" + "\n" + "three" + u2028 + "four\n" + "tail"
	lr := newLineReader(iotest.OneByteReader(strings.NewReader(input)))

	want := []string{"one", "two", "", "three" + u2028 + "four", "tail"}
	for i, expected := range want {
		got, err := lr.next()
		if err != nil {
			t.Fatalf("line %d: unexpected error: %v", i, err)
		}
		if string(got) != expected {
			t.Errorf("line %d = %q, want %q", i, got, expected)
		}
	}

	if line, err := lr.next(); !errors.Is(err, io.EOF) || line != nil {
		t.Errorf("after last line: got %q, %v; want nil, EOF", line, err)
	}
}

func TestLineReaderAtLimit(t *testing.T) {
	// bufio's chunk is 64 KiB, so a small limit only ever exercises the
	// single-chunk path; use a limit past the buffer to cover accumulation.
	const limit = 128 << 10
	content := strings.Repeat("a", limit)
	lr := newLineReader(strings.NewReader(content + "\n"))
	lr.max = limit

	line, err := lr.next()
	if err != nil {
		t.Fatalf("line at the limit: unexpected error: %v", err)
	}
	if len(line) != limit {
		t.Fatalf("len(line) = %d, want %d", len(line), limit)
	}
	if _, err := lr.next(); !errors.Is(err, io.EOF) {
		t.Fatalf("after last line: got %v, want EOF", err)
	}
}

func TestLineReaderTooLong(t *testing.T) {
	const limit = 128 << 10
	content := strings.Repeat("a", limit+1)
	lr := newLineReader(strings.NewReader(content + "\n"))
	lr.max = limit

	line, err := lr.next()
	if line != nil {
		t.Fatalf("line = %d bytes, want nil on a too-long line", len(line))
	}
	if !errors.Is(err, errLineTooLong) {
		t.Fatalf("err = %v, want errLineTooLong", err)
	}
	if msg := err.Error(); !strings.Contains(msg, strconv.Itoa(limit)) {
		t.Errorf("error %q does not report the limit %d", msg, limit)
	}
}

func TestLineReaderTooLongWithoutNewline(t *testing.T) {
	// A single unterminated line must fail as soon as it passes the limit,
	// without waiting for EOF.
	const limit = 8
	lr := newLineReader(strings.NewReader(strings.Repeat("a", 64<<10)))
	lr.max = limit

	line, err := lr.next()
	if line != nil {
		t.Fatalf("line = %d bytes, want nil on a too-long line", len(line))
	}
	if !errors.Is(err, errLineTooLong) {
		t.Fatalf("err = %v, want errLineTooLong", err)
	}
}

func TestLineReaderFinalLineAtLimitWithoutNewline(t *testing.T) {
	const limit = 16
	content := strings.Repeat("b", limit)
	lr := newLineReader(strings.NewReader(content))
	lr.max = limit

	line, err := lr.next()
	if err != nil {
		t.Fatalf("final line at the limit: unexpected error: %v", err)
	}
	if string(line) != content {
		t.Errorf("line = %q, want %q", line, content)
	}
	if _, err := lr.next(); !errors.Is(err, io.EOF) {
		t.Fatalf("after last line: got %v, want EOF", err)
	}
}

func TestLineReaderDoesNotSplitU2028(t *testing.T) {
	const content = `{"text":"a` + "\u2028" + `b"}`
	lr := newLineReader(strings.NewReader(content + "\n"))
	line, err := lr.next()
	if err != nil {
		t.Fatal(err)
	}
	if string(line) != content {
		t.Errorf("line = %q, want the whole JSON line", line)
	}
}
