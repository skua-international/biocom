package cluster

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

const pods = `{"items":[
 {"metadata":{"name":"web-1","namespace":"elephant"},"spec":{"containers":[{"name":"proxy","image":"docker.io/library/nginx:1.29"},{"name":"app","image":"ghcr.io/x/server:0123456789012345678901234567890123456789"}]},
  "status":{"phase":"Running","containerStatuses":[{"name":"proxy","ready":true,"state":{"running":{"startedAt":"2020-01-01T00:00:00Z"}}},{"name":"app","ready":false,"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}},
 {"metadata":{"name":"mc-old","namespace":"stack-otherworld","deletionTimestamp":"2027-01-01T00:00:00Z"},"spec":{"containers":[{"name":"mc","image":"itzg/mc:java21"}]},"status":{"phase":"Running"}},
 {"metadata":{"name":"mc-new","namespace":"stack-otherworld"},"spec":{"containers":[{"name":"mc","image":"itzg/mc:java21"}]},"status":{"phase":"Pending"}},
 {"metadata":{"name":"a","namespace":"stack-two"},"spec":{"containers":[{"name":"game","image":"g"}]},"status":{"phase":"Pending"}},
 {"metadata":{"name":"b","namespace":"stack-two"},"spec":{"containers":[{"name":"db","image":"d"}]},"status":{"phase":"Pending"}},
 {"metadata":{"name":"p-1","namespace":"skua-magpie","labels":{"armaserver":"persistence"}},"spec":{"containers":[{"name":"launcher","image":"r/l:1"}]},"status":{"phase":"Running"}},
 {"metadata":{"name":"done","namespace":"kube-system"},"spec":{"containers":[{"name":"helm","image":"h"}]},"status":{"phase":"Succeeded"}}]}`

func fake(t *testing.T, log string) *Client {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Authorization") != "Bearer secret":
			w.WriteHeader(401)
		case r.URL.Path == "/api/v1/pods":
			fmt.Fprint(w, pods)
		case r.URL.Path == "/api/v1/namespaces/stack-otherworld/pods/mc-new/log" && r.URL.Query().Get("container") == "mc":
			if r.URL.Query().Get("tailLines") == "100" {
				fmt.Fprint(w, "tail\n")
				return
			}
			fmt.Fprint(w, log)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(s.Close)
	dir := t.TempDir() + "/"
	os.WriteFile(dir+"token", []byte("secret\n"), 0o600)
	return &Client{s.URL, dir, s.Client()}
}

func TestList(t *testing.T) {
	got, err := fake(t, "").List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var s []string
	for _, c := range got {
		s = append(s, fmt.Sprintf("%s %s %s %v", c.Name, c.Image, regexp.MustCompile(`Up \d+d`).ReplaceAllString(c.Status, "Up"), c.Ready))
	}
	want := `otherworld mc:java21 Starting false
otherworld mc:java21 Stopping false
persistence l:1 Starting false
two/db d Starting false
two/game g Starting false
elephant/app server:0123456 CrashLoopBackOff false
elephant/proxy nginx:1.29 Up true`
	if g := strings.Join(s, "\n"); g != want {
		t.Fatal(g)
	}
}

func TestLogs(t *testing.T) {
	var b strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&b, "\x1b[32mjoin %d\x1b[0m\r\nother\n", i)
	}
	b.WriteString("join last, without an end")
	c := fake(t, b.String())
	if got, err := c.Logs(t.Context(), "otherworld", nil); err != nil || got != "tail" {
		t.Fatal(got, err)
	}
	got, err := c.Logs(t.Context(), "otherworld", regexp.MustCompile("^join"))
	lines := strings.Split(got, "\n")
	if err != nil || len(lines) != maxLines || lines[0] != "join 801" || lines[maxLines-1] != "join last, without an end" {
		t.Fatal(len(lines), lines[0], err)
	}
	for _, n := range []string{"nope", "", "../x", "kube-system/helm"} {
		if _, err := c.Logs(t.Context(), n, nil); err != ErrNotFound {
			t.Fatal(n, err)
		}
	}
}
