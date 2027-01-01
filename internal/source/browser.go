package source

// Headless rendering over the W3C WebDriver protocol, so one code path covers
// Firefox/LibreWolf (geckodriver) and Chromium/Brave/Chrome (chromedriver).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"govjob-tracker/internal/config"
)

var renderLock sync.Mutex // one browser at a time

func firstFound(names ...string) string {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func (c *Client) render(ctx context.Context, s config.Source) ([]byte, int, error) {
	renderLock.Lock()
	defer renderLock.Unlock()

	driver := c.Driver
	if driver == "" {
		driver = firstFound("geckodriver", "chromedriver")
	}
	if driver == "" {
		return nil, 0, errors.New("install geckodriver (Firefox/LibreWolf) or chromedriver (Chromium)")
	}
	gecko := strings.Contains(driver, "gecko")
	binary := c.Binary
	if binary == "" && gecko {
		// geckodriver rejects wrapper scripts, so try the real binaries first.
		binary = firstFound("/usr/lib/librewolf/librewolf", "/usr/lib64/librewolf/librewolf",
			"/usr/share/librewolf/librewolf", "librewolf", "/usr/lib/firefox/firefox", "firefox")
	} else if binary == "" {
		binary = firstFound("chromium", "chromium-browser", "google-chrome-stable", "brave")
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, err
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()

	ctx, cancel := context.WithTimeout(ctx, s.Timeout+45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, driver, fmt.Sprintf("--port=%d", port))
	if err := cmd.Start(); err != nil {
		return nil, 0, fmt.Errorf("start %s: %w", driver, err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)

	call := func(ctx context.Context, method, path string, in any) (json.RawMessage, error) {
		var body io.Reader
		if in != nil {
			b, err := json.Marshal(in)
			if err != nil {
				return nil, err
			}
			body = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, method, base+path, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		var out struct{ Value json.RawMessage }
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("webdriver: %.300s", out.Value)
		}
		return out.Value, nil
	}

	for ready := false; !ready; {
		if _, err := call(ctx, "GET", "/status", nil); err == nil {
			ready = true
		} else if ctx.Err() != nil {
			return nil, 0, fmt.Errorf("driver did not start: %w", err)
		} else {
			time.Sleep(200 * time.Millisecond)
		}
	}

	key, args := "goog:chromeOptions", []string{"--headless=new"}
	if gecko {
		key, args = "moz:firefoxOptions", []string{"-headless"}
	}
	opts := map[string]any{"args": args}
	if binary != "" {
		opts["binary"] = binary
	}
	val, err := call(ctx, "POST", "/session", map[string]any{
		"capabilities": map[string]any{"alwaysMatch": map[string]any{key: opts}},
	})
	if err != nil {
		return nil, 0, err
	}
	var session struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(val, &session); err != nil {
		return nil, 0, err
	}
	sp := "/session/" + session.SessionID
	defer func() {
		done, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, _ = call(done, "DELETE", sp, nil)
	}()

	if _, err := call(ctx, "POST", sp+"/url", map[string]string{"url": s.URL}); err != nil {
		return nil, 0, err
	}
	select { // let XHR-loaded lists appear
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	case <-time.After(8 * time.Second):
	}
	val, err = call(ctx, "GET", sp+"/source", nil)
	if err != nil {
		return nil, 0, err
	}
	var page string
	if err := json.Unmarshal(val, &page); err != nil {
		return nil, 0, err
	}
	return []byte(page), http.StatusOK, nil
}
