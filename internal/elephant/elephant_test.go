package elephant

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestClient(t *testing.T) {
	var got string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.EscapedPath() + " " + string(b)
		if r.Header.Get("Authorization") != "Bearer pod-token" || r.Header.Get("X-Elephant") == "" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"sign in again"}`)
			return
		}
		switch {
		case r.Header.Get("X-Chat-User") == "9":
			w.WriteHeader(403)
			fmt.Fprint(w, `{"error":"you do not manage this stack"}`)
		case r.Method == "GET":
			fmt.Fprint(w, `{"stacks":[{"name":"b","running":true,"canManage":true,"players":{"online":2,"max":20}},{"name":"x","canManage":false},{"name":"a","canManage":true}]}`)
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	defer s.Close()
	file := filepath.Join(t.TempDir(), "token")
	os.WriteFile(file, []byte("pod-token\n"), 0o600)
	c := &Client{s.URL, file}

	l, err := c.Servers(t.Context(), "1")
	if err != nil || len(l) != 2 || l[0].Name != "a" || l[0].Players != nil || l[1].Players.Online != 2 {
		t.Fatal(l, err)
	}
	for action, want := range map[string]string{
		"start":   `POST /api/stacks/a%2Fb/running {"running":true}`,
		"stop":    `POST /api/stacks/a%2Fb/running {"running":false}`,
		"restart": `POST /api/stacks/a%2Fb/restart `,
	} {
		if err := c.Do(t.Context(), "1", action, "a/b"); err != nil || got != want {
			t.Errorf("%s: %q %v", action, got, err)
		}
	}
	if err := c.Do(t.Context(), "1", "delete", "a"); err == nil {
		t.Error("unknown action accepted")
	}
	var no *Refused
	if err := c.Do(t.Context(), "9", "stop", "a"); !errors.As(err, &no) || no.Reason != "you do not manage this stack" {
		t.Error(err)
	}
	os.WriteFile(file, []byte("wrong"), 0o600)
	if err := c.Do(t.Context(), "1", "stop", "a"); err == nil || errors.As(err, &no) {
		t.Error("the bot's own trouble must not be blamed on the person:", err)
	}
}
