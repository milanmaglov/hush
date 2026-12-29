package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	// For container images that come without root certificates.
	_ "golang.org/x/crypto/x509roots/fallback"
)

const (
	pingBase = "https://api.hushmonitor.dev/api/ping/"

	attempts       = 5
	attemptTimeout = 10 * time.Second
)

// The wait before the second attempt. It doubles before each one after that.
var firstWait = time.Second

var pingKey = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// monitor is the Hush Monitor monitor the job reports to.
type monitor struct {
	url    string
	client *http.Client
}

// newMonitor takes a ping key or the whole ping URL, which is what the dashboard copies.
func newMonitor(target string) (*monitor, error) {
	target = strings.TrimRight(strings.TrimSpace(target), "/")
	if target == "" {
		return nil, errors.New("there is no ping key, pass it before -- or set HUSH_PING_KEY")
	}
	if !strings.Contains(target, "://") {
		target = pingBase + target
	}
	parsed, err := url.Parse(target)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") ||
		!pingKey.MatchString(path.Base(parsed.Path)) {
		return nil, errors.New("the ping key isn't valid, copy the ping URL from the dashboard")
	}
	return &monitor{url: target, client: &http.Client{Timeout: attemptTimeout}}, nil
}

// ping sends a signal such as "/start" or "/0", and tries again when that can help. Closing
// enough stops further attempts, but lets the current one end. Cancelling ctx stops both.
func (m *monitor) ping(ctx context.Context, enough <-chan struct{}, signal string, body []byte) error {
	wait := firstWait
	for attempt := 1; ; attempt++ {
		again, err := m.send(ctx, signal, body)
		if err == nil || !again || attempt == attempts {
			return err
		}
		select {
		case <-time.After(wait):
			wait *= 2
		case <-enough:
			return err
		case <-ctx.Done():
			return err
		}
	}
}

// send makes one attempt. again tells whether another one could succeed.
func (m *monitor) send(ctx context.Context, signal string, body []byte) (again bool, err error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url+signal, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	request.Header.Set("User-Agent", "hush/"+version)
	request.Header.Set("Content-Type", "text/plain; charset=utf-8")
	response, err := m.client.Do(request)
	if err != nil {
		// Without the URL that url.Error adds: whoever reads the log could ping with it.
		var withURL *url.Error
		if errors.As(err, &withURL) {
			err = withURL.Err
		}
		return true, err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))

	switch code := response.StatusCode; {
	case code < 300:
		return false, nil
	case code == http.StatusNotFound:
		return false, errors.New("no monitor has this ping key")
	default:
		return code >= 500 || code == http.StatusTooManyRequests, fmt.Errorf("it answered with %s", response.Status)
	}
}
