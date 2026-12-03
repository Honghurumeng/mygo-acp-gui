package ui

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanSessionTitleStripsAttachmentPaths(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{
			raw:  "/var/folders/8v/xyz/T/pi-clipboard-a6dca4df.png 右上角这几个按钮是做什么的",
			want: "右上角这几个按钮是做什么的",
		},
		{
			raw:  "/var/folders/a/one.png /private/var/folders/b/two.jpg 把背景改成蓝色天空",
			want: "把背景改成蓝色天空",
		},
		{
			raw:  "/var/folders/8v/xyz/T/pi-clipboard-a6dca4df",
			want: imageSessionTitle,
		},
		{raw: "  修复会话名称  ", want: "修复会话名称"},
		{raw: "https://a.bc x", want: "https://a.bc x"},
		{raw: "/name My", want: "/name My"},
		{raw: "", want: ""},
	}
	for _, tc := range cases {
		if got := cleanSessionTitle(tc.raw); got != tc.want {
			t.Errorf("cleanSessionTitle(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestCleanSessionTitleLimitsLength(t *testing.T) {
	long := strings.Repeat("很长的会话标题", 20)
	got := cleanSessionTitle(long)
	if !utf8.ValidString(got) {
		t.Fatalf("title broke UTF-8: %q", got)
	}
	if n := utf8.RuneCountInString(got); n != maxSessionTitleRunes {
		t.Errorf("title has %d runes, want %d: %q", n, maxSessionTitleRunes, got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Errorf("long title has no ellipsis: %q", got)
	}
	if again := cleanSessionTitle(got); again != got {
		t.Errorf("limit is not idempotent: %q -> %q", got, again)
	}
	if short := cleanSessionTitle("修复会话名称"); short != "修复会话名称" {
		t.Errorf("short title = %q", short)
	}
}

// A path longer than the title budget must still be stripped before the cut,
// or the prompt text after it would be lost and the title become [Image].
func TestCleanSessionTitleStripsLongAttachmentPathFirst(t *testing.T) {
	path := "/var/folders/" + strings.Repeat("very-long-directory-name/", 10) + "pi-clipboard.png"
	if got := cleanSessionTitle(path + " 把背景改成蓝色天空"); got != "把背景改成蓝色天空" {
		t.Errorf("title = %q, want the text after the path", got)
	}
}

func TestStripLeadingAttachmentPathsReportsPaths(t *testing.T) {
	text, had := stripLeadingAttachmentPaths("hello world")
	if text != "hello world" || had {
		t.Errorf("plain text = %q, %v", text, had)
	}
	text, had = stripLeadingAttachmentPaths("/var/folders/a.png hello")
	if text != "hello" || !had {
		t.Errorf("path + text = %q, %v", text, had)
	}
}
