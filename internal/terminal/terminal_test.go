package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequestValidation(t *testing.T) {
	dir := t.TempDir()
	if err := (Request{Dir: dir, Command: "/bin/sh"}).validate(); err != nil {
		t.Fatalf("valid request: %v", err)
	}
	cases := []struct {
		name string
		req  Request
	}{
		{"empty dir", Request{Command: "/bin/sh"}},
		{"relative dir", Request{Dir: "work", Command: "/bin/sh"}},
		{"missing dir", Request{Dir: filepath.Join(dir, "missing"), Command: "/bin/sh"}},
		{"not a dir", Request{Dir: filepath.Join(dir, "file"), Command: "/bin/sh"}},
		{"empty command", Request{Dir: dir}},
		{"relative command", Request{Dir: dir, Command: "pi"}},
		{"invalid env name", Request{Dir: dir, Command: "/bin/sh", Env: []Env{{Name: "BAD-NAME", Value: "1"}}}},
		{"NUL in env", Request{Dir: dir, Command: "/bin/sh", Env: []Env{{Name: "GOOD", Value: "a\x00b"}}}},
		{"NUL in arg", Request{Dir: dir, Command: "/bin/sh", Args: []string{"a\x00b"}}},
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.req.validate(); err == nil {
				t.Fatal("validate succeeded, want an error")
			}
		})
	}
}

func TestScriptQuotesEverything(t *testing.T) {
	req := Request{
		Dir:     "/work/with space's",
		Command: "/opt/bin/pi",
		Args:    []string{"--session", "id with 'quote'"},
		Env: []Env{
			{Name: "PATH", Value: "/opt/node/bin:/usr/bin"},
			{Name: "AGY_LLM_GATEWAY_HEADERS", Value: `{"X-Test":"a b"}`},
		},
	}
	got := script(req)
	for _, want := range []string{
		"#!/bin/sh\n",
		"rm -f \"$0\"\n",
		"unset PI_ACP PI_ACP_SUBAGENT_STATE\n",
		"cd '/work/with space'\\''s' || exit 1\n",
		"export PATH='/opt/node/bin:/usr/bin'\n",
		"export AGY_LLM_GATEWAY_HEADERS='{\"X-Test\":\"a b\"}'\n",
		"exec '/opt/bin/pi' '--session' 'id with '\\''quote'\\'''\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("script missing %q:\n%s", want, got)
		}
	}
}

func TestWriteScriptPrivateAndSelfRemoving(t *testing.T) {
	req := Request{Dir: t.TempDir(), Command: "/bin/echo", Args: []string{"hi"}}
	path, err := writeScript(req)
	if err != nil {
		t.Fatalf("writeScript: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("script mode = %o, want 700", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != script(req) {
		t.Errorf("file content differs from script()")
	}
}

func TestQuote(t *testing.T) {
	cases := map[string]string{
		"":        "''",
		"plain":   "'plain'",
		"a b":     "'a b'",
		"a'b":     "'a'\\''b'",
		"a\nb":    "'a\nb'",
		`"$HOME"`: `'"$HOME"'`,
	}
	for input, want := range cases {
		if got := quote(input); got != want {
			t.Errorf("quote(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestScriptRunsWithShAndRemovesItself(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.txt")
	req := Request{
		Dir:     dir,
		Command: "/bin/sh",
		Args:    []string{"-c", "printf '%s|%s|%s' \"$PWD\" \"$VALUE\" \"${PI_ACP-unset}\""},
		Env:     []Env{{Name: "VALUE", Value: "a b'c"}},
	}
	path, err := writeScript(req)
	if err != nil {
		t.Fatal(err)
	}
	// Run the script the same way the terminal does: a shell starts the file.
	outFile, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	_ = outFile.Close()
	// Point the script's stdout at the capture file through sh redirection so
	// this test can read what the exec'd command printed.
	cmd := exec.Command("/bin/sh", "-c", path+" > "+quote(out))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PI_ACP=1", "PI_ACP_SUBAGENT_STATE=/tmp/state")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run script: %v\n%s", err, output)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	want := dir + "|a b'c|unset"
	if string(data) != want {
		t.Errorf("script output = %q, want %q", data, want)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("script still exists after self-removal: %v", err)
	}
}
