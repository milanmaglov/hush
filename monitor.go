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

	_ "golang.org/x/crypto/x509roots/fallback"
)

const (
	pingBase = "https://api.hushmonitor.dev/api/ping/"

	attempts       = 5
	attemptTimeout = 10 * time.Second
	maxRedirects   = 10
)

var firstWait = time.Second

var pingKey = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

type monitor struct {
	url    *url.URL
	client *http.Client
}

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
	return &monitor{url: parsed, client: &http.Client{Timeout: attemptTimeout, CheckRedirect: repeatPost}}, nil
}

func repeatPost(next *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return errors.New("it redirects too many times")
	}
	first := via[0]
	body, err := first.GetBody()
	if err != nil {
		return err
	}
	next.Method, next.Body, next.GetBody, next.ContentLength = first.Method, body, first.GetBody, first.ContentLength
	next.Header.Set("Content-Type", first.Header.Get("Content-Type"))
	return nil
}

func (m *monitor) ping(ctx context.Context, enough <-chan struct{}, signal string, body []byte) (delay time.Duration, err error) {
	began, wait := time.Now(), firstWait
	for attempt := 1; ; attempt++ {
		again, err := m.send(ctx, signal, body)
		if err == nil || !again || attempt == attempts {
			return delay, err
		}
		select {
		case <-time.After(wait):
			wait *= 2
			delay = time.Since(began)
		case <-enough:
			return delay, err
		case <-ctx.Done():
			return delay, err
		}
	}
}

func (m *monitor) send(ctx context.Context, signal string, body []byte) (again bool, err error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url.JoinPath(signal).String(), bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	request.Header.Set("User-Agent", "hush/"+version)
	request.Header.Set("Content-Type", "text/plain; charset=utf-8")
	response, err := m.client.Do(request)
	if err != nil {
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
