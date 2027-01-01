package source

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"govjob-tracker/internal/config"
)

const maxBody = 50 << 20

type Client struct {
	UserAgent string
	Retries   int
	Browser   bool // --browser: render JavaScript sites
	Driver    string
	Binary    string
}

// Get downloads s.URL, retrying network errors, 429 and 5xx with backoff.
func (c *Client) Get(ctx context.Context, s config.Source) ([]byte, int, error) {
	if s.Render && c.Browser {
		return c.render(ctx, s)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if s.CAFile != "" {
		pool, err := x509.SystemCertPool()
		if err != nil {
			return nil, 0, err
		}
		pem, err := os.ReadFile(s.CAFile)
		if err != nil {
			return nil, 0, err
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, 0, errors.New("ca_file holds no PEM certificate")
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: pool}
	}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Timeout: s.Timeout, Transport: tr}

	var lastErr error
	status := 0
	for attempt := 0; attempt <= c.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, status, ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("User-Agent", c.UserAgent)
		req.Header.Set("Accept", "text/html,application/json;q=0.9,*/*;q=0.8")
		req.Header.Set("Accept-Language", "en-IN,en;q=0.9")
		resp, err := hc.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		resp.Body.Close()
		status = resp.StatusCode
		switch {
		case len(body) > maxBody:
			return nil, status, errors.New("response larger than 50 MB")
		case err != nil:
			lastErr = err
		case status == http.StatusOK:
			return body, status, nil
		case status == http.StatusTooManyRequests || status >= 500:
			lastErr = fmt.Errorf("HTTP %d", status)
		default:
			return body, status, fmt.Errorf("HTTP %d", status)
		}
	}
	return nil, status, lastErr
}
