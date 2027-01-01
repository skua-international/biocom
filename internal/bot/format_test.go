package bot

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/skua/biocom/internal/cluster"
)

func TestFormat(t *testing.T) {
	got := formatContainers([]cluster.Container{{Name: "otherworld", Server: true, Image: "mc:1", Status: "Up 3h", Ready: true},
		{Name: "auth/server", Ready: true}, {Name: "web/a", Ready: true}, {Name: "web/b", Status: "CrashLoopBackOff"}})
	want := "• `otherworld` — `mc:1` — `Up 3h`\n\nSERVICES\n• `auth` — 1/1 up\n• `web` — 1/2 up — `b` `CrashLoopBackOff`"
	if got != want {
		t.Fatal(got)
	}
	// Discord refuses messages over 2000 characters, and a cut letter.
	long := strings.Repeat("é```x\n", 2000) + "the end"
	for _, filter := range []string{"", strings.Repeat("f", 300)} {
		m := formatLogs("otherworld", filter, long)
		if n := utf8.RuneCountInString(m); n > 2000 || !utf8.ValidString(m) || !strings.HasSuffix(m, "the end\n```") || strings.Count(m, "```") != 2 {
			t.Fatal(n, m)
		}
	}
}
