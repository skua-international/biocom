// Package elephant starts and stops game servers through elephant.skua.international.
//
// The bot only says who asked. The website looks up that person's roles and decides, by the same rules as for someone
// who is signed in there, and writes down who did it.
package elephant

import (
	"bytes"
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
	Name      string
	Running   bool
	CanManage bool
	CanStart  bool                       // true for more people than CanManage: a server can be open for everyone to start
	Players   *struct{ Online, Max int } // nil if it is not known
}

// Refused is the website's answer when it will not do something, in words meant for the person who asked.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return r.Reason }

// Servers lists those that this person may do something with.
func (c *Client) Servers(ctx context.Context, user string) ([]Server, error) {
	var out struct{ Stacks []Server }
	if err := c.call(ctx, user, http.MethodGet, "/api/stacks", nil, &out); err != nil {
		return nil, err
	}
	mine := slices.DeleteFunc(out.Stacks, func(s Server) bool { return !s.CanManage && !s.CanStart })
	slices.SortFunc(mine, func(a, b Server) int { return strings.Compare(a.Name, b.Name) })
	return mine, nil
}

// Do is "start", "stop" or "restart".
func (c *Client) Do(ctx context.Context, user, action, server string) error {
	path := "/api/stacks/" + url.PathEscape(server)
	switch action {
	case "start", "stop":
		return c.call(ctx, user, http.MethodPost, path+"/running", map[string]bool{"running": action == "start"}, nil)
	case "restart":
		return c.call(ctx, user, http.MethodPost, path+"/restart", nil, nil)
	}
	return fmt.Errorf("unknown action %q", action)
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
