// Package cluster reads what runs on Kubernetes, with the bot's own account. It can only list pods and read their logs.
package cluster

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const accountDir = "/var/run/secrets/kubernetes.io/serviceaccount/"

// How many matching log lines are kept. A Discord message has room for far fewer.
const maxLines = 200

var colours = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

type Client struct {
	url  string
	dir  string
	http *http.Client
}

// Container is one running (or starting, or failing) container.
type Container struct {
	Name   string // a server's own name, or namespace/container for everything else
	Server bool
	Image  string // without where it comes from
	Status string // "Up 3h", or what is wrong
	Ready  bool

	namespace, pod, container string
}

// New connects to the cluster the bot runs in.
func New() (*Client, error) {
	ca, err := os.ReadFile(accountDir + "ca.crt")
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("bad cluster certificate")
	}
	return &Client{"https://kubernetes.default.svc", accountDir, &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}}, nil
}

func (c *Client) get(ctx context.Context, path string) (io.ReadCloser, error) {
	token, err := os.ReadFile(c.dir + "token") // replaced every hour
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("the cluster answered %s", resp.Status)
	}
	return resp.Body, nil
}

type pod struct {
	Metadata struct {
		Name, Namespace   string
		DeletionTimestamp string
		Labels            map[string]string
	}
	Spec struct {
		Containers []struct{ Name, Image string }
	}
	Status struct {
		Phase             string
		ContainerStatuses []struct {
			Name  string
			Ready bool
			State struct {
				Running *struct{ StartedAt time.Time }
				Waiting *struct{ Reason string }
			}
		}
	}
}

// List returns everything that runs or should be running: servers first, then the rest, each by name.
func (c *Client) List(ctx context.Context) ([]Container, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body, err := c.get(ctx, "/api/v1/pods")
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var list struct{ Items []pod }
	if err := json.NewDecoder(body).Decode(&list); err != nil {
		return nil, err
	}
	services := map[string]map[string]bool{} // of each stack
	for _, p := range list.Items {
		ns := p.Metadata.Namespace
		if services[ns] == nil {
			services[ns] = map[string]bool{}
		}
		for _, k := range p.Spec.Containers {
			services[ns][k.Name] = true
		}
	}
	var out []Container
	for _, p := range list.Items {
		if p.Status.Phase == "Succeeded" || p.Status.Phase == "Failed" {
			continue
		}
		for _, k := range p.Spec.Containers {
			one := Container{Image: shortImage(k.Image), Status: "Starting", namespace: p.Metadata.Namespace, pod: p.Metadata.Name, container: k.Name}
			one.Name, one.Server = name(p, k.Name, len(services[p.Metadata.Namespace]))
			for _, s := range p.Status.ContainerStatuses {
				if s.Name != k.Name {
					continue
				}
				one.Ready = s.Ready
				switch {
				case s.State.Running != nil && s.Ready:
					one.Status = "Up " + age(time.Since(s.State.Running.StartedAt))
				case s.State.Waiting != nil && s.State.Waiting.Reason != "" && s.State.Waiting.Reason != "ContainerCreating" && s.State.Waiting.Reason != "PodInitializing":
					one.Status = s.State.Waiting.Reason
				}
			}
			if p.Metadata.DeletionTimestamp != "" {
				one.Status, one.Ready = "Stopping", false
			}
			out = append(out, one)
		}
	}
	slices.SortStableFunc(out, func(a, b Container) int {
		if a.Server != b.Server {
			if a.Server {
				return -1
			}
			return 1
		}
		if n := strings.Compare(a.Name, b.Name); n != 0 {
			return n
		}
		// While something restarts there are two. The one that is ready comes first, then the one that is not leaving.
		rank := func(c Container) int {
			switch {
			case c.Ready:
				return 0
			case c.Status != "Stopping":
				return 1
			}
			return 2
		}
		return rank(a) - rank(b)
	})
	return out, nil
}

// name is the same as on the website's Logs page, without its "(Arma)".
func name(p pod, container string, services int) (string, bool) {
	if arma := p.Metadata.Labels["armaserver"]; arma != "" {
		return arma, true
	}
	if stack, ok := strings.CutPrefix(p.Metadata.Namespace, "stack-"); ok {
		if services == 1 {
			return stack, true
		}
		return stack + "/" + container, true
	}
	return p.Metadata.Namespace + "/" + container, false
}

func shortImage(s string) string {
	s, _, _ = strings.Cut(s, "@")
	s = s[strings.LastIndex(s, "/")+1:]
	if n, tag, ok := strings.Cut(s, ":"); ok && len(tag) > 20 {
		s = n + ":" + tag[:7] // a commit
	}
	return s
}

func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "less than a minute"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

var ErrNotFound = errors.New("nothing with that name is running")

// Logs returns the newest lines of a container's log: the last 100, or the last ones that match.
func (c *Client) Logs(ctx context.Context, name string, match *regexp.Regexp) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	all, err := c.List(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(all, func(k Container) bool { return k.Name == name })
	if i < 0 {
		return "", ErrNotFound
	}
	q := url.Values{"container": {all[i].container}}
	if match == nil {
		q.Set("tailLines", strconv.Itoa(100))
	}
	body, err := c.get(ctx, "/api/v1/namespaces/"+url.PathEscape(all[i].namespace)+"/pods/"+url.PathEscape(all[i].pod)+"/log?"+q.Encode())
	if err != nil {
		return "", err
	}
	defer body.Close()
	var lines []string
	sc := bufio.NewReaderSize(body, 64<<10)
	for {
		line, err := sc.ReadString('\n')
		if line = colours.ReplaceAllString(strings.TrimRight(line, "\r\n"), ""); line != "" && (match == nil || match.MatchString(line)) {
			lines = append(lines, line)
			if len(lines) > 2*maxLines {
				lines = slices.Clone(lines[len(lines)-maxLines:])
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return strings.Join(lines[max(0, len(lines)-maxLines):], "\n"), nil
}
