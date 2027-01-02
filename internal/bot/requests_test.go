package bot

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/skua/biocom/internal/config"
	"github.com/skua/biocom/internal/elephant"
)

func TestRequestTexts(t *testing.T) {
	r := &elephant.Request{ID: 7, Server: "otherworld", Action: "start", AskerID: "20", State: "approved", Decider: "boss"}
	if got := requestText(r) + " " + requestAnswer(r); got != "BIOCOM: <@20> ASKS TO START `otherworld`. APPROVED BY boss." {
		t.Error(got)
	}
	r.State, r.Reason = "denied", "no` @everyone [x](http://x)"
	if got := requestAnswer(r); got != "DENIED BY boss. REASON: `no' @everyone [x](http://x)`" {
		t.Error(got)
	}
	r.Game = "Arma"
	if got := requestText(r); got != "BIOCOM: <@20> ASKS TO START ARMA SERVER `otherworld`." {
		t.Error(got)
	}
	r.State = "expired"
	if got := requestAnswer(r); got != "NOBODY ANSWERED IN TIME." {
		t.Error(got)
	}
}

func TestPingOnly(t *testing.T) {
	// Discord pings everything it finds if "parse" is missing, so it has to be an empty list.
	b, _ := json.Marshal(pingOnly([]string{"1"}, nil))
	if !strings.Contains(string(b), `"parse":[]`) || !strings.Contains(string(b), `"roles":["1"]`) {
		t.Error(string(b))
	}
}

func TestFormReason(t *testing.T) {
	var i discordgo.Interaction
	err := json.Unmarshal([]byte(`{"type":5,"data":{"custom_id":"request:deny:7","components":[{"type":1,"components":[{"type":4,"custom_id":"reason","value":"people are on"}]}]}}`), &i)
	if err != nil || formReason(i.ModalSubmitData()) != "people are on" {
		t.Error(err, i.Data)
	}
}

func TestOnlyAsks(t *testing.T) {
	all := []elephant.Server{{Name: "a", CanAsk: true}, {Name: "b", CanAsk: true, CanOperate: true}, {Name: "c", CanManage: true}}
	if !onlyAsks(all, "a") || onlyAsks(all, "b") || onlyAsks(all, "c") || onlyAsks(all, "d") {
		t.Error("wrong")
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The whole way: asked, posted, answered, told.
func TestRequestRoundTrip(t *testing.T) {
	answer := `{"done":false,"request":{"id":7,"server":"otherworld","action":"start","askerId":"20","place":"77","state":"open"}}`
	var site []string
	var polled atomic.Int32
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		site = append(site, r.Header.Get("X-Chat-User")+" "+r.URL.Path+" "+string(b))
		switch {
		case strings.HasSuffix(r.URL.Path, "/decide") && r.Header.Get("X-Chat-User") != "10":
			w.WriteHeader(403)
			io.WriteString(w, `{"error":"only a server admin can decide"}`)
		case strings.HasSuffix(r.URL.Path, "/decide"):
			io.WriteString(w, `{"late":false,"request":{"id":7,"server":"otherworld","action":"start","askerId":"20","place":"77","state":"denied","decider":"boss","reason":"late"}}`)
		case strings.HasPrefix(r.URL.Path, "/api/progress/"):
			io.WriteString(w, `{"state":"`+[]string{"stopping", "stopped"}[min(polled.Add(1)-1, 1)]+`"}`)
		default:
			io.WriteString(w, answer)
		}
	}))
	defer web.Close()
	token := filepath.Join(t.TempDir(), "token")
	os.WriteFile(token, []byte("x"), 0o600)

	var chat []string
	var mu sync.Mutex
	s, _ := discordgo.New("Bot x")
	s.Client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		_, path, _ := strings.Cut(r.URL.Path, "/v"+discordgo.APIVersion)
		mu.Lock()
		chat = append(chat, r.Method+" "+path+" "+string(b))
		mu.Unlock()
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"555"}`)), Request: r}, nil
	})}
	b := &Bot{logger: slog.New(slog.DiscardHandler), cfg: &config.Config{GuildID: "1", RequestChannel: "88", RequestRole: "99"}, elephant: &elephant.Client{URL: web.URL, TokenFile: token}}
	has := func(what string, list []string, parts ...string) {
		t.Helper()
		if !slices.ContainsFunc(list, func(l string) bool {
			return !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(l, p) })
		}) {
			t.Errorf("%s: %q not in\n%s", what, parts, strings.Join(list, "\n"))
		}
	}
	in := func(who, data string, kind int) *discordgo.InteractionCreate {
		var i discordgo.Interaction
		if err := json.Unmarshal([]byte(`{"id":"1","application_id":"2","token":"t","type":`+strconv.Itoa(kind)+`,"guild_id":"1","channel_id":"77","member":{"user":{"id":"`+who+`"}},"data":`+data+`}`), &i); err != nil {
			t.Fatal(err)
		}
		return &discordgo.InteractionCreate{Interaction: &i}
	}

	i := in("20", `{"custom_id":"x","component_type":2}`, 3)
	if got := b.runServer(t.Context(), s, i, "start", "otherworld"); !strings.Contains(got, "ASKED THE ADMINS") {
		t.Fatal(got)
	}
	has("posted", chat, "POST /channels/88/messages", "@\\u0026", `"parse":[]`, `"roles":["99"]`, "request:approve:7", "request:deny:7")
	has("noted", site, "/api/requests/7/message", "555")
	answer = strings.Replace(answer, `"state"`, `"message":"555","state"`, 1)
	n := len(chat)
	if got := b.runServer(t.Context(), s, i, "start", "otherworld"); !strings.Contains(got, "ALREADY") || len(chat) != n {
		t.Fatal("posted twice", got)
	}

	// Someone who is no admin presses: they are told, and the message stays.
	chat = nil
	b.handleRequestButton(t.Context(), s, in("20", `{"custom_id":"request:approve:7","component_type":2}`, 3))
	has("refused", chat, "POST /webhooks/2/t ", "ONLY A SERVER ADMIN", `"flags":64`)
	if len(chat) != 2 || strings.Contains(strings.Join(chat, ""), "PATCH") {
		t.Fatal(chat)
	}

	// Denying asks why first.
	chat = nil
	b.handleRequestButton(t.Context(), s, in("10", `{"custom_id":"request:deny:7","component_type":2}`, 3))
	has("form", chat, "request:deny:7", "Why not?", `"type":9`)
	chat = nil
	b.handleRequestForm(t.Context(), s, in("10", `{"custom_id":"request:deny:7","components":[{"type":1,"components":[{"type":4,"custom_id":"reason","value":"late"}]}]}`, 5))
	has("sent on", site, "10 /api/requests/7/decide", `"approve":false`, `"reason":"late"`)
	has("closed", chat, "PATCH", "DENIED BY boss. REASON: `late`", `"components":[]`)
	has("told", chat, "POST /channels/77/messages", "YOUR REQUEST TO START `otherworld`: DENIED", `"users":["20"]`)

	// Someone who needs no approval: the admins see it, without a ping, and both messages say when it is done.
	followEvery = time.Millisecond
	b.ctx, answer, chat = t.Context(), `{"done":true,"game":"Minecraft"}`, nil
	if got := b.runServer(t.Context(), s, in("10", `{"custom_id":"x","component_type":2}`, 3), "stop", "otherworld"); !strings.Contains(got, "IS SHUTTING DOWN") {
		t.Fatal(got)
	}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		mu.Lock()
		n := len(chat)
		mu.Unlock()
		if n >= 3 {
			break
		}
	}
	mu.Lock()
	defer mu.Unlock()
	has("noted in the channel", chat, "POST /channels/88/messages", "10\\u003e STOPPED MINECRAFT SERVER `otherworld`.", `"parse":[]`)
	has("reply changed", chat, "PATCH /webhooks/2/t/messages/@original", "`otherworld` IS OFF.")
	has("note changed", chat, "PATCH /channels/88/messages/555", "STOPPED MINECRAFT SERVER `otherworld`. `otherworld` IS OFF.")
	if len(chat) != 3 || strings.Contains(strings.Join(chat, ""), `"roles":["`) || polled.Load() < 2 {
		t.Error(polled.Load(), strings.Join(chat, "\n"))
	}
}

func TestOutcome(t *testing.T) {
	for _, c := range [][3]string{
		{"start", "starting", ""}, {"start", "running", "IS UP"}, {"start", "failing", "DOES NOT START"}, {"start", "stopping", "STOPPED AGAIN"},
		{"restart", "starting", ""}, {"restart", "running", "IS UP"},
		{"stop", "stopping", ""}, {"stop", "stopped", "IS OFF"}, {"stop", "starting", "STARTED AGAIN"}, {"stop", "failing", "STARTED AGAIN"},
	} {
		if got, ok := outcome(c[0], "x", c[1]); ok != (c[2] != "") || !strings.Contains(got, c[2]) {
			t.Error(c, got, ok)
		}
	}
}
