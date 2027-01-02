// Package elephant starts and stops game servers through elephant.skua.international.
//
// The bot only says who asked. The website looks up that person's roles and decides, by the same rules as for someone
// who is signed in there, and writes down who did it.
package elephant

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

// Client proves that it is the bot with the token Kubernetes mounts into its pod.
type Client struct {
	URL       string
	TokenFile string
}

// Server is a game server, as far as the bot cares.
type Server struct {
	Name       string
	Game       string // Minecraft, Arma, TeamSpeak, or "" if the website does not say
	Running    bool
	CanManage  bool
	CanOperate bool                       // start, stop and restart. More people can have that than CanManage
	CanAsk     bool                       // an admin, for the same
	Arma       bool                       `json:"-"` // run by magpie, and can be updated
	Players    *struct{ Online, Max int } // nil if it is not known
}

// Refused is the website's answer when it will not do something, in words meant for the person who asked.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return r.Reason }

// Servers lists those that this person may start and stop, or ask for.
func (c *Client) Servers(ctx context.Context, user string) ([]Server, error) {
	var out struct {
		Stacks []Server
		Arma   []struct {
			Server
			State string // as magpie calls it
		}
	}
	if err := c.call(ctx, user, http.MethodGet, "/api/stacks", nil, &out); err != nil {
		return nil, err
	}
	for _, a := range out.Arma {
		a.Server.Arma, a.Server.Game, a.Server.Running = true, "Arma", a.State != "Stopped"
		out.Stacks = append(out.Stacks, a.Server)
	}
	mine := slices.DeleteFunc(out.Stacks, func(s Server) bool { return !s.CanManage && !s.CanOperate && !s.CanAsk })
	slices.SortFunc(mine, func(a, b Server) int { return cmp.Or(strings.Compare(a.Game, b.Game), strings.Compare(a.Name, b.Name)) })
	return mine, nil
}

// Request is what someone asked an admin for.
type Request struct {
	ID              int64
	Server, Action  string
	Game            string
	AskerID         string
	Place, Message  string // the channel where it was asked, and the bot's message with the buttons
	State           string // open, approved, denied or expired
	Decider, Reason string
}

// Do is "start", "stop", "restart" or, for Arma, "update". Someone who may only ask for it gets a request, for an admin to answer.
// game is what kind of server it is.
func (c *Client) Do(ctx context.Context, user, action, server, place string) (asked *Request, game string, err error) {
	var out struct {
		Done    bool
		Game    string
		Request *Request
	}
	err = c.call(ctx, user, http.MethodPost, "/api/stacks/"+url.PathEscape(server)+"/ask", map[string]string{"action": action, "place": place}, &out)
	if err == nil && !out.Done && out.Request == nil {
		err = errors.New("elephant did not say what it did")
	}
	return out.Request, out.Game, err
}

// Progress is how far a server is: stopped, stopping, updating, starting, running or failing.
func (c *Client) Progress(ctx context.Context, server string) (string, error) {
	var out struct{ State string }
	err := c.call(ctx, "", http.MethodGet, "/api/progress/"+url.PathEscape(server), nil, &out)
	return out.State, err
}

// Posted notes which message has the buttons.
func (c *Client) Posted(ctx context.Context, id int64, message string) error {
	return c.call(ctx, "", http.MethodPost, fmt.Sprintf("/api/requests/%d/message", id), map[string]string{"message": message}, nil)
}

// Decide answers a request. late: it was closed already, and the request says how.
func (c *Client) Decide(ctx context.Context, user, id string, approve bool, reason string) (r *Request, late bool, err error) {
	var out struct {
		Request *Request
		Late    bool
	}
	err = c.call(ctx, user, http.MethodPost, "/api/requests/"+url.PathEscape(id)+"/decide", map[string]any{"approve": approve, "reason": reason}, &out)
	if err == nil && out.Request == nil {
		err = errors.New("elephant did not say what it did")
	}
	return out.Request, out.Late, err
}

// Expired gives each request that nobody answered once.
func (c *Client) Expired(ctx context.Context) ([]*Request, error) {
	var out struct{ Requests []*Request }
	err := c.call(ctx, "", http.MethodPost, "/api/requests/expired", nil, &out)
	return out.Requests, err
}

func (c *Client) call(ctx context.Context, user, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	token, err := os.ReadFile(c.TokenFile) // Kubernetes replaces it regularly
	if err != nil {
		return err
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Chat-User", user)
	req.Header.Set("X-Elephant", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	d := json.NewDecoder(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error string }
		d.Decode(&e)
		// 401 is about the bot itself, and nothing the person can do something about.
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusUnauthorized && e.Error != "" {
			return &Refused{e.Error}
		}
		return errors.Join(fmt.Errorf("elephant answered %s", resp.Status), errors.New(e.Error))
	}
	if out == nil {
		return nil
	}
	return d.Decode(out)
}
