// Package capbridge hosts a temporary Cap page on loopback.
// The original widget runs the PoW and browser checks; Go only relays the two
// public Cap endpoints. Account credentials never enter this package.
package capbridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed web/* web/vendor/*
var files embed.FS

var page = template.Must(template.ParseFS(files, "web/index.html"))
var scopePattern = regexp.MustCompile(`^/[A-Za-z0-9_-]{1,128}/scope/(claim|register):[A-Za-z0-9_.-]{1,100}/$`)

var ErrCanceled = errors.New("verification canceled")

const lifetime = 5 * time.Minute

type Options struct {
	// Origin is the site's Cap service; Endpoint must be a scope of it.
	Origin   string
	Endpoint string
	Title    string
	// Open uses the person's normal browser, without remote debugging.
	Open func(string) error
	Say  func(string)
}

type result struct {
	token string
	err   error
}

type bridge struct {
	ctx                  context.Context
	endpoint, title      string
	path, origin, nonce  string
	client               *http.Client
	done                 chan result
	op                   sync.Mutex
	mu                   sync.Mutex
	finished, challenged bool
	token                string
}

func randomKey() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// Solve opens one short-lived page. A successful redeem is held in memory
// until the page acknowledges delivery; a browser cannot supply its own token.
func Solve(ctx context.Context, o Options) (string, error) {
	if scope, ok := strings.CutPrefix(o.Endpoint, o.Origin); o.Origin == "" || !ok || !scopePattern.MatchString(scope) {
		return "", errors.New("unsupported Cap endpoint")
	}
	ctx, cancel := context.WithTimeout(ctx, lifetime)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	b := newBridge(ctx, o, "http://"+ln.Addr().String())
	srv := &http.Server{
		Handler: b, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second,
		IdleTimeout: 15 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	defer func() {
		cancel()
		stop, release := context.WithTimeout(context.Background(), 2*time.Second)
		defer release()
		if srv.Shutdown(stop) != nil {
			_ = srv.Close()
		}
	}()
	serving := make(chan error, 1)
	go func() { serving <- srv.Serve(ln) }()
	address := b.origin + b.path
	if o.Say != nil {
		o.Say("请在本机浏览器完成 Cap 验证（5 分钟内有效）：" + address)
	}
	if o.Open != nil {
		if err := o.Open(address); err != nil && o.Say != nil {
			o.Say("浏览器未能自动打开，请手动打开上面的本机地址")
		}
	}
	for {
		select {
		case r := <-b.done:
			return r.token, r.err
		case <-ctx.Done():
			return "", ctx.Err()
		case err := <-serving:
			return "", fmt.Errorf("Cap local server: %w", err)
		}
	}
}

func newBridge(ctx context.Context, o Options, origin string) *bridge {
	return &bridge{
		ctx: ctx, endpoint: o.Endpoint, title: o.Title, origin: origin,
		path: "/" + randomKey() + "/", nonce: randomKey(), done: make(chan result, 1),
		client: &http.Client{
			Timeout:       20 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (b *bridge) finish(r result) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.finished {
		return false
	}
	b.finished, b.token = true, ""
	b.done <- r
	return true
}

func (b *bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	// Cap's sandboxed srcdoc instrumentation uses this nonce; its WASM
	// worker needs unsafe-eval. All network resources are served locally.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'nonce-"+b.nonce+"' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; connect-src 'self'; worker-src blob:; frame-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	if r.Host != strings.TrimPrefix(b.origin, "http://") ||
		(r.Header.Get("Origin") != "" && r.Header.Get("Origin") != b.origin) ||
		r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !strings.HasPrefix(r.URL.Path, b.path) || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, b.path)
	if r.Method == http.MethodGet {
		if name == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_ = page.Execute(w, struct{ Title, Nonce string }{b.title, b.nonce})
			return
		}
		mime := map[string]string{
			"app.js": "text/javascript", "style.css": "text/css",
			"vendor/cap.min.js": "text/javascript", "vendor/pako.min.js": "text/javascript",
			"vendor/cap.wasm": "application/wasm",
		}[name]
		if mime != "" {
			data, err := files.ReadFile("web/" + name)
			if err == nil {
				w.Header().Set("Content-Type", mime)
				_, _ = w.Write(data)
				return
			}
		}
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Origin") != b.origin {
		http.Error(w, "origin required", http.StatusForbidden)
		return
	}
	if b.ctx.Err() != nil {
		http.Error(w, "verification expired", http.StatusGone)
		return
	}
	if name == "cancel" {
		b.finish(result{err: ErrCanceled})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if name != "challenge" && name != "redeem" && name != "complete" {
		http.NotFound(w, r)
		return
	}
	if !b.op.TryLock() {
		http.Error(w, "verification in progress", http.StatusConflict)
		return
	}
	defer b.op.Unlock()
	b.mu.Lock()
	finished, token := b.finished, b.token
	b.mu.Unlock()
	if finished {
		http.Error(w, "verification finished", http.StatusGone)
		return
	}
	if name == "complete" {
		if token == "" {
			http.Error(w, "no verified token", http.StatusConflict)
			return
		}
		if !b.finish(result{token: token}) {
			http.Error(w, "verification finished", http.StatusGone)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if token != "" || (name == "redeem" && !b.challenged) {
		http.Error(w, "unexpected verification step", http.StatusConflict)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
		return
	}
	if (name == "challenge" && len(body) != 0) || (name == "redeem" && !json.Valid(body)) {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	b.challenged = false
	b.proxy(w, r, name, body)
}

func (b *bridge) proxy(w http.ResponseWriter, r *http.Request, action string, body []byte) {
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(b.ctx, cancel)
	defer stop()
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint+action, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "invalid endpoint", http.StatusInternalServerError)
		return
	}
	// Deliberately construct new headers: no browser cookies, authorization,
	// Origin or forwarding headers are sent to Cap.
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		http.Error(w, "Cap request failed; retry manually", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 || !json.Valid(raw) || resp.StatusCode >= 300 && resp.StatusCode < 400 {
		http.Error(w, "invalid Cap response", http.StatusBadGateway)
		return
	}
	if v := resp.Header.Get("Retry-After"); v != "" {
		w.Header().Set("Retry-After", v)
	}
	if resp.StatusCode == http.StatusOK {
		if action == "challenge" {
			b.challenged = true
		} else {
			var solved struct {
				Success bool   `json:"success"`
				Token   string `json:"token"`
			}
			if json.Unmarshal(raw, &solved) == nil && solved.Success && solved.Token != "" && len(solved.Token) <= 256 {
				b.mu.Lock()
				if !b.finished {
					b.token = solved.Token
				}
				b.mu.Unlock()
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
}
