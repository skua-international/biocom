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
			fmt.Fprint(w, `{"stacks":[{"name":"b","running":true,"canManage":true,"players":{"online":2,"max":20}},{"name":"x","canManage":false},{"name":"a","canManage":true}],"arma":[{"name":"ops","state":"Pending","canOperate":true},{"name":"zz","state":"Stopped"}]}`)
		case r.URL.Path == "/api/stacks/ask/ask":
			fmt.Fprint(w, `{"done":false,"request":{"id":7,"askerId":"20","state":"open"}}`)
		case r.URL.Path == "/api/stacks/odd/ask":
			fmt.Fprint(w, `{}`)
		case r.URL.Path == "/api/requests/7/decide":
			fmt.Fprint(w, `{"late":true,"request":{"id":7,"state":"denied","decider":"boss","reason":"no"}}`)
		default:
			fmt.Fprint(w, `{"done":true}`)
		}
	}))
	defer s.Close()
	file := filepath.Join(t.TempDir(), "token")
	os.WriteFile(file, []byte("pod-token\n"), 0o600)
	c := &Client{s.URL, file}

	l, err := c.Servers(t.Context(), "1")
	if err != nil || len(l) != 3 || l[2].Name != "ops" || !l[2].Arma || !l[2].Running || l[0].Arma || l[0].Name != "a" || l[2].Game != "Arma" || l[0].Players != nil || l[1].Players.Online != 2 {
		t.Fatal(l, err)
	}
	if r, _, err := c.Do(t.Context(), "1", "start", "a/b", "77"); err != nil || r != nil || got != `POST /api/stacks/a%2Fb/ask {"action":"start","place":"77"}` {
		t.Error(r, err, got)
	}
	if r, _, err := c.Do(t.Context(), "1", "start", "ask", "77"); err != nil || r == nil || r.ID != 7 || r.AskerID != "20" {
		t.Error(r, err)
	}
	if _, _, err := c.Do(t.Context(), "1", "start", "odd", "77"); err == nil {
		t.Error("an answer that says nothing was taken for a yes")
	}
	r, late, err := c.Decide(t.Context(), "1", "7", false, "no")
	if err != nil || !late || r.State != "denied" || got != `POST /api/requests/7/decide {"approve":false,"reason":"no"}` {
		t.Error(r, late, err, got)
	}
	var no *Refused
	if _, _, err := c.Do(t.Context(), "9", "stop", "a", ""); !errors.As(err, &no) || no.Reason != "you do not manage this stack" {
		t.Error(err)
	}
	os.WriteFile(file, []byte("wrong"), 0o600)
	if _, _, err := c.Do(t.Context(), "1", "stop", "a", ""); err == nil || errors.As(err, &no) {
		t.Error("the bot's own trouble must not be blamed on the person:", err)
	}
}
