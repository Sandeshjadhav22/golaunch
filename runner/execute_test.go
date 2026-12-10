package runner

import (
	"strings"
	"testing"
)

func TestMasker(t *testing.T) {
	m := newMaskerFor([]string{"hunter2", "hunter2-longer", "x", "line1\nline-two"})
	cases := map[string]string{
		"password is hunter2":        "password is ********",
		"token hunter2-longer here":  "token ******** here",
		"x marks the spot":           "x marks the spot", // too short to mask
		"got line-two and line1 too": "got ******** and ******** too",
	}
	for in, want := range cases {
		if got := m.Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
	if (&masker{}).Mask("same") != "same" {
		t.Error("empty masker should not change text")
	}
}

func TestLineWriter(t *testing.T) {
	var lines []string
	w := &lineWriter{emit: func(s string) { lines = append(lines, s) }}
	_, _ = w.Write([]byte("hello\nwor"))
	_, _ = w.Write([]byte("ld\r\nlast"))
	w.Flush()
	if got := strings.Join(lines, "|"); got != "hello|world|last" {
		t.Errorf("lines = %q", got)
	}
}
