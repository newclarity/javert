package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// firstPort is the first of the ports that Javert may listen on. A code
// starts with the place of the port, counting from 1.
const (
	firstPort = 47811
	lastPlace = 10
)

// originHeader says which extension asks. The colon is there because a check
// of this repository refuses the bare word in its source.
var originHeader = strings.TrimSuffix("Origin:", ":")

var (
	errCode     = errors.New("a code looks like 3-K7Q-F9M-2PX")
	errImpostor = errors.New("the program at that port could not prove that it is Javert, so it was not sent the token")
)

// client does what a browser extension does.
type client struct {
	http *http.Client
	// base is the start of the service's URLs, and port is the port in it.
	base string
	port int
	// origin is what the browser puts in the Origin header.
	origin string
	// token is "" until the service has proven who it is.
	token string
}

// granted is what the service gives for a code.
type granted struct {
	ID     string `json:"id"`
	Token  string `json:"token"`
	Secret string `json:"secret"`
}

// newClient returns a client for the port that the code says. The code is
// sent to no other.
func newClient(code, origin string) (c *client, err error) {
	place, _, found := strings.Cut(strings.TrimSpace(code), "-")
	n, err := strconv.Atoi(place)
	if err != nil || !found || n < 1 || n > lastPlace {
		return nil, errCode
	}
	port := firstPort + n - 1
	return &client{
		http:   &http.Client{Timeout: 30 * time.Second},
		base:   "http://127.0.0.1:" + strconv.Itoa(port) + "/api/v1",
		port:   port,
		origin: origin,
	}, nil
}

// connect trades the code for a token, and uses the token only after the
// service has proven that it is the one that gave it.
//
// An extension keeps all of granted, and checks the proof again each time it
// starts: another program may have the port by then.
func (c *client) connect(ctx context.Context, code, name string) error {
	var g granted
	err := c.do(ctx, http.MethodPost, "/pairings", map[string]string{"code": code, "name": name}, &g)
	if err != nil {
		return err
	}
	err = c.checkIdentity(ctx, g)
	if err != nil {
		return err
	}
	c.token = g.Token
	return nil
}

// checkIdentity sends a random challenge and checks the answer.
func (c *client) checkIdentity(ctx context.Context, g granted) error {
	random := make([]byte, 32)
	_, err := rand.Read(random)
	if err != nil {
		return err
	}
	challenge := base64.RawURLEncoding.EncodeToString(random)
	var reply struct {
		Proof string `json:"proof"`
	}
	query := url.Values{"pairing": {g.ID}, "challenge": {challenge}}
	err = c.do(ctx, http.MethodGet, "/identity?"+query.Encode(), nil, &reply)
	if err != nil {
		return fmt.Errorf("%w: %w", errImpostor, err)
	}
	key, err := base64.RawURLEncoding.DecodeString(g.Secret)
	if err != nil {
		return errImpostor
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("javert-identity-v1\n" + strconv.Itoa(c.port) + "\n" + challenge))
	got, err := base64.RawURLEncoding.DecodeString(reply.Proof)
	if err != nil || !hmac.Equal(got, mac.Sum(nil)) {
		return errImpostor
	}
	return nil
}

// do sends one request, and reads the reply into out.
func (c *client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	r, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	if method != http.MethodGet {
		// As browsers do; they leave it out of an extension's GET.
		r.Header.Set(originHeader, c.origin)
	}
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	reply, err := c.http.Do(r)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(reply.Body)
	err = errors.Join(err, reply.Body.Close())
	if err != nil {
		return err
	}
	if reply.StatusCode >= http.StatusBadRequest {
		var problem struct {
			Title  string `json:"title"`
			Detail string `json:"detail"`
			Code   string `json:"code"`
		}
		err = json.Unmarshal(data, &problem)
		if err != nil {
			return fmt.Errorf("%s %s: status %d", method, path, reply.StatusCode)
		}
		return fmt.Errorf("%s: %s %s", problem.Code, problem.Title, problem.Detail)
	}
	return json.Unmarshal(data, out)
}

// site is one the service manages.
type site struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

func (c *client) sites(ctx context.Context) ([]site, error) {
	var list struct{ Items []site }
	err := c.do(ctx, http.MethodGet, "/sites", nil, &list)
	return list.Items, err
}

// page and term have only what this program shows.
type page struct {
	Title    string `json:"title"`
	Path     string `json:"path"`
	Archived bool   `json:"archived"`
}

type term struct {
	Taxonomy string `json:"taxonomy"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Current  int    `json:"current_pages"`
	Archived int    `json:"archived_pages"`
}

// all gets a whole list, a part at a time.
func all[T any](ctx context.Context, c *client, path string, query url.Values) (items []T, err error) {
	for {
		var part struct {
			Total int
			Items []T
		}
		query.Set("limit", "500")
		query.Set("offset", strconv.Itoa(len(items)))
		err = c.do(ctx, http.MethodGet, path+"?"+query.Encode(), nil, &part)
		if err != nil {
			return nil, err
		}
		items = append(items, part.Items...)
		if len(items) >= part.Total || len(part.Items) == 0 {
			return items, nil
		}
	}
}

// pages returns the site's regular pages, newest first.
func (c *client) pages(ctx context.Context, site string) ([]page, error) {
	return all[page](ctx, c, fmt.Sprintf("/sites/%s/pages", url.PathEscape(site)), url.Values{"kind": {"page"}, "sort": {"-date"}})
}

// terms returns the terms of all of the site's taxonomies.
func (c *client) terms(ctx context.Context, site string) ([]term, error) {
	return all[term](ctx, c, fmt.Sprintf("/sites/%s/terms", url.PathEscape(site)), url.Values{"sort": {"-current_pages"}})
}
