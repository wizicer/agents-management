package shelf

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestEditLineRaw(t *testing.T) {
	cases := []struct {
		name    string
		initial string
		keys    string
		want    string
		ok      bool
	}{
		{"left insert", "abcd", "\x1b[D\x1b[DX\r", "abXcd", true},
		{"right insert", "abcd", "\x01\x1b[CZ\r", "aZbcd", true},
		{"start and end", "report", "\x01new_\x05_v2\r", "new_report_v2", true},
		{"middle backspace", "abcd", "\x1b[D\x7f\r", "abd", true},
		{"forward delete", "abcd", "\x01\x1b[C\x1b[3~\r", "acd", true},
		{"home end", "abc", "\x1b[H1\x1b[F2\r", "1abc2", true},
		{"alternate home end", "abc", "\x1b[1~1\x1b[4~2\r", "1abc2", true},
		{"ss3 arrows", "abc", "\x1bOD\x1bOCX\r", "abcX", true},
		{"unicode", "项目报告", "\x1b[D\x7f简\r", "项目简告", true},
		{"bounds", "a", "\x01\x1b[D\x7f\x05\x1b[C\x1b[3~\r", "a", true},
		{"ignore up down", "abc", "\x1b[A\x1b[B\r", "abc", true},
		{"escape", "abc", "\x1b", "", false},
		{"ctrl c", "abc", "\x03", "", false},
		{"ctrl d", "abc", "\x04", "", false},
		{"eof", "abc", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			got, ok := editLineRaw(bufio.NewReader(strings.NewReader(tc.keys)), &output, tc.initial)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("got %q/%v, want %q/%v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
