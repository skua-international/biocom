// Package magpie hands missions and mod lists to magpie, which runs the Arma servers.
package magpie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Client signs in with the token Kubernetes mounts into the bot's pod, so it has no password of its own.
type Client struct {
	Identity  string // address of magpie's sign-in service
	Registry  string // address of the service that holds missions and mod lists
	TokenFile string
}

type mission struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Created string `json:"createdAtUnixMs"`
}

// UploadMission stores a mission, in place of the one with the same name if there is one. Servers load it on their
// next start.
func (c *Client) UploadMission(ctx context.Context, name, by string, pbo []byte) (replaced bool, err error) {
	token, err := c.signIn(ctx)
	if err != nil {
		return false, err
	}
	var list struct{ Missions []mission }
	if err := c.call(ctx, token, "MissionService/ListMissions", struct{}{}, &list); err != nil {
		return false, err
	}
	in := struct {
		Name     string            `json:"name"`
		Content  []byte            `json:"pboContent"`
		ID       string            `json:"id,omitempty"`
		Metadata map[string]string `json:"metadata"`
	}{Name: name, Content: pbo, Metadata: map[string]string{"uploaded-by": by}}
	// A second mission with the same name would be ignored by the servers. If there are two already, take the newest.
	var newest int64 = -1
	for _, m := range list.Missions {
		created, _ := strconv.ParseInt(m.Created, 10, 64)
		if strings.EqualFold(m.Name, name) && created > newest {
			in.ID, newest = m.ID, created
		}
	}
	return in.ID != "", c.call(ctx, token, "MissionService/UploadMission", in, nil)
}

// AddPreset adds a Launcher preset as a mod list. magpie downloads its mods, but no server uses them until someone
// picks the list for that server.
func (c *Client) AddPreset(ctx context.Context, name, by, html string) error {
	token, err := c.signIn(ctx)
	if err != nil {
		return err
	}
	return c.call(ctx, token, "ModSourceService/AddModSource", map[string]any{"htmlContent": html,
		"metadata": map[string]string{"name": name, "uploaded-by": by}}, nil)
}

func (c *Client) signIn(ctx context.Context) (string, error) {
	own, err := os.ReadFile(c.TokenFile) // Kubernetes replaces it regularly
	if err != nil {
		return "", err
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := post(ctx, c.Identity+"/auth/service-account", "", map[string]string{"token": strings.TrimSpace(string(own))}, &out); err != nil {
		return "", fmt.Errorf("signing in to magpie: %w", err)
	}
	return out.AccessToken, nil
}

func (c *Client) call(ctx context.Context, token, method string, in, out any) error {
	if err := post(ctx, c.Registry+"/registry.v1."+method, token, in, out); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	return nil
}

func post(ctx context.Context, url, token string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
