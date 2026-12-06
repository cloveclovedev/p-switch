// Package healthchecks sends the pings of the checks of Healthchecks.io.
package healthchecks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/mkuri/p-switch/internal/core/config"
)

// pingLimit limits one ping, so that a server that does not answer keeps the
// next job waiting for at most this time.
const pingLimit = 10 * time.Second

// bodyReadLimit limits the part of an answer that a ping reads before it
// closes the connection.
const bodyReadLimit = 64 << 10

// hiddenKey replaces the ping key in the text of an error.
const hiddenKey = "<ping key>"

// Client pings the checks of one project of Healthchecks.io by their slugs.
type Client struct {
	// base is the ping address without a trailing slash.
	base  string
	key   string
	limit time.Duration
	http  *http.Client
}

// New reads the ping key from the file of cfg.PingKeyFile and returns a client
// for cfg.PingURL. Every error names the file. The text of an error never
// holds the ping key.
func New(cfg config.Healthchecks) (*Client, error) {
	key, err := readPingKey(cfg.PingKeyFile)
	if err != nil {
		return nil, err
	}
	return &Client{
		base:  strings.TrimRight(cfg.PingURL, "/"),
		key:   key,
		limit: pingLimit,
		http:  &http.Client{},
	}, nil
}

// readPingKey returns the content of the file at path without the white space
// around it. A ping key has no white space, and a space would make every ping
// fail with 404. Every error names path.
func readPingKey(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read the ping key file: %w", err)
	}
	key := strings.TrimSpace(string(data))
	if key == "" {
		return "", fmt.Errorf("ping key file %s is empty", path)
	}
	if strings.ContainsFunc(key, unicode.IsSpace) {
		// The error leaves out the key, because it is a secret.
		return "", fmt.Errorf("ping key file %s holds white space inside the key", path)
	}
	return key, nil
}

// Success sends a success ping to the check slug.
func (c *Client) Success(ctx context.Context, slug string) error {
	return c.ping(ctx, slug, "")
}

// Fail sends a failure ping to the check slug, with body as the text that
// Healthchecks.io keeps with the ping.
func (c *Client) Fail(ctx context.Context, slug, body string) error {
	return c.ping(ctx, slug+"/fail", body)
}

// ping sends one POST to path below the ping key, with no retry. An error, or
// a status other than 2xx, is an error. The error names path, but not the
// address, which holds the ping key.
func (c *Client) ping(ctx context.Context, path, body string) error {
	ctx, cancel := context.WithTimeout(ctx, c.limit)
	defer cancel()
	address := c.base + "/" + url.PathEscape(c.key) + "/" + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(body))
	if err != nil {
		return fmt.Errorf("ping Healthchecks.io %s: %s", path, c.hide(unwrapURL(err)))
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("ping Healthchecks.io %s: %s", path, c.hide(unwrapURL(err)))
	}
	defer resp.Body.Close()
	// Reading the rest of the answer lets the client reuse the connection.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, bodyReadLimit))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("ping Healthchecks.io %s: status %s", path, resp.Status)
	}
	return nil
}

// unwrapURL returns the cause of an error of net/http or net/url, without the
// address that the error repeats.
func unwrapURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

// hide returns the text of err with each form of the ping key replaced, also
// when a cause repeats a part of the address.
func (c *Client) hide(err error) string {
	text := err.Error()
	for _, form := range []string{c.key, url.PathEscape(c.key)} {
		text = strings.ReplaceAll(text, form, hiddenKey)
	}
	return text
}
