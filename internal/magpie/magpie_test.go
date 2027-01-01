package magpie

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUploads(t *testing.T) {
	var got map[string]any
	full := false
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		json.NewDecoder(r.Body).Decode(&got)
		if r.URL.Path == "/auth/service-account" {
			if got["token"] != "pod-token" {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"access_token":"abc","expires_in":3600}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer abc" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/registry.v1.MissionService/ListMissions":
			fmt.Fprint(w, `{"missions":[{"id":"1","name":"Op.Altis.pbo","createdAtUnixMs":"100"},{"id":"2","name":"op.Altis.pbo","createdAtUnixMs":"200"},{"id":"3","name":"Other.Altis.pbo","createdAtUnixMs":"300"}]}`)
		case "/registry.v1.MissionService/UploadMission", "/registry.v1.ModSourceService/AddModSource":
			if full {
				w.WriteHeader(500)
				fmt.Fprint(w, "disk full")
				return
			}
			fmt.Fprint(w, `{}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	file := filepath.Join(t.TempDir(), "token")
	os.WriteFile(file, []byte("pod-token\n"), 0o600)
	c := &Client{s.URL, s.URL, file}

	if replaced, err := c.UploadMission(t.Context(), "New.Altis.pbo", "grim", []byte("hi")); err != nil || replaced {
		t.Fatal(replaced, err)
	}
	if _, has := got["id"]; has || got["pboContent"] != "aGk=" || got["metadata"].(map[string]any)["uploaded-by"] != "grim" {
		t.Fatal(got)
	}
	if replaced, err := c.UploadMission(t.Context(), "Op.Altis.pbo", "grim", nil); err != nil || !replaced || got["id"] != "2" {
		t.Fatal(replaced, err, got)
	}
	if err := c.AddPreset(t.Context(), "Ops", "grim", "<html>"); err != nil || got["htmlContent"] != "<html>" {
		t.Fatal(err, got)
	}
	full = true
	if _, err := c.UploadMission(t.Context(), "New.Altis.pbo", "grim", nil); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatal(err)
	}
	os.WriteFile(file, []byte("old"), 0o600)
	if err := c.AddPreset(t.Context(), "Ops", "grim", "x"); err == nil {
		t.Fatal("signed in with a bad token")
	}
}
