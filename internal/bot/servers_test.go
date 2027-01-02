package bot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/skua/biocom/internal/elephant"
)

func TestServerQuestions(t *testing.T) {
	var all []elephant.Server
	json.Unmarshal([]byte(`[{"name":"medieval","canManage":true},{"name":"otherworld","canManage":true,"running":true,"players":{"online":3,"max":20}},{"name":"teamspeak","canManage":true,"running":true},
		{"name":"open","canOperate":true},{"name":"open-on","canOperate":true,"running":true}]`), &all)
	for _, c := range []struct {
		action, name, want string
		ok                 bool
	}{
		{"stop", "otherworld", "STOP `otherworld`? PEOPLE ONLINE: 3.", true},
		{"restart", "teamspeak", "RESTART `teamspeak`? PEOPLE ONLINE: UNKNOWN.", true},
		{"stop", "medieval", "STOPPED ALREADY", false},
		{"stop", "open-on", "STOP `open-on`?", true},
		{"stop", "`@everyone" + strings.Repeat("x", 3000), "NO SERVER `@everyone", false},
	} {
		got, ok := confirmServer(all, c.action, c.name)
		if ok != c.ok || !strings.Contains(got, c.want) || len(got) > 300 {
			t.Errorf("%s %.20s: %v %q", c.action, c.name, ok, got)
		}
	}
	names := func(action, typed string) (out []string) {
		for _, c := range serverChoices(all, action, typed) {
			out = append(out, c.Name)
		}
		return
	}
	if got := strings.Join(names("start", ""), ","); got != "medieval,open" {
		t.Error(got)
	}
	if got := strings.Join(names("stop", "OTHER"), ","); got != "otherworld (3 online)" {
		t.Error(got)
	}
	if got := names("update", ""); got != nil {
		t.Error(got)
	}
	all = append(all, elephant.Server{Name: "ops", Arma: true, Game: "Arma"}, elephant.Server{Name: "training", Arma: true, Running: true, Game: "Arma"})
	if got := strings.Join(names("update", ""), ","); got != "Arma: ops,Arma: training" {
		t.Error(got)
	}
	if got := strings.Join(names("start", "arma"), ","); got != "Arma: ops" {
		t.Error(got)
	}
	all = all[:len(all)-2]
	if got := strings.Join(names("restart", ""), ","); got != "otherworld (3 online),teamspeak,open-on" {
		t.Error(got)
	}
}
