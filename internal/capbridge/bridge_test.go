package capbridge

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testEndpoint = "https://cap.lafi.sh/hb/scope/claim:a1/"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func testBridge(t *testing.T, transport roundTripFunc) (*bridge, *http.Client) {
	t.Helper()
	b := newBridge(context.Background(), Options{Endpoint: testEndpoint, Title: "<script>alert(1)</script>"}, "")
	b.client.Transport = transport
	srv := httptest.NewServer(b)
	b.origin = srv.URL
	t.Cleanup(srv.Close)
	return b, srv.Client()
}

func request(t *testing.T, client *http.Client, b *bridge, method, path, body string, headers map[string]string) *http.Response {
	t.Helper()
	r, err := http.NewRequest(method, b.origin+b.path+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if method == "POST" {
		r.Header.Set("Origin", b.origin)
	}
	for k, v := range headers {
		if k == "Host" {
			r.Host = v
		} else {
			r.Header.Set(k, v)
		}
	}
	resp, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestBridgeRelaysOriginalProofWithoutCredentials(t *testing.T) {
	calls := 0
	const proof = `{"token":"signed-challenge","solutions":[14],"instr":{"browser":"original"}}`
	b, client := testBridge(t, func(r *http.Request) (*http.Response, error) {
		calls++
		for _, name := range []string{"Cookie", "Authorization", "Origin", "X-CSRF-Token", "X-Forwarded-For"} {
			if r.Header.Get(name) != "" {
				t.Errorf("forwarded %s", name)
			}
		}
		body, _ := io.ReadAll(r.Body)
		if calls == 1 {
			if r.URL.String() != testEndpoint+"challenge" || len(body) != 0 {
				t.Errorf("bad challenge request")
			}
			return response(200, `{"token":"signed-challenge","challenge":[["salt","0"]]}`), nil
		}
		if r.URL.String() != testEndpoint+"redeem" || string(body) != proof {
			t.Errorf("proof changed: %s", body)
		}
		return response(200, `{"success":true,"token":"id:accepted","expires":9999999999999}`), nil
	})
	for _, name := range []string{"", "app.js", "style.css", "vendor/cap.min.js", "vendor/cap.wasm", "vendor/pako.min.js"} {
		r := request(t, client, b, "GET", name, "", nil)
		if r.StatusCode != 200 || r.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("GET %s: %d", name, r.StatusCode)
		}
		if name == "" {
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), "<script>alert(1)</script>") {
				t.Fatal("packet title not escaped")
			}
		}
	}
	if calls != 0 {
		t.Fatal("page load contacted Cap before user action")
	}
	if got := request(t, client, b, "POST", "complete", `{"token":"forged"}`, nil).StatusCode; got != 409 {
		t.Fatalf("forged completion: %d", got)
	}
	if got := request(t, client, b, "POST", "challenge", "", nil).StatusCode; got != 200 {
		t.Fatal(got)
	}
	credentials := map[string]string{"Cookie": "hb_session=private", "Authorization": "Bearer private", "X-CSRF-Token": "private", "X-Forwarded-For": "1.2.3.4"}
	if got := request(t, client, b, "POST", "redeem", proof, credentials).StatusCode; got != 200 {
		t.Fatal(got)
	}
	if got := request(t, client, b, "POST", "complete", `{"token":"forged"}`, nil).StatusCode; got != 204 {
		t.Fatal(got)
	}
	select {
	case r := <-b.done:
		if r.err != nil || r.token != "id:accepted" {
			t.Fatalf("%+v", r)
		}
	default:
		t.Fatal("no completion")
	}
	if got := request(t, client, b, "POST", "complete", "", nil).StatusCode; got != 410 {
		t.Fatalf("replay: %d", got)
	}
	if calls != 2 {
		t.Fatalf("%d upstream requests", calls)
	}
}

func TestBridgeRejectsForeignOriginsAndUnknownRoutes(t *testing.T) {
	b, client := testBridge(t, func(*http.Request) (*http.Response, error) {
		t.Error("must not contact upstream")
		return response(500, `{}`), nil
	})
	for _, tc := range []struct {
		method, path, body string
		headers            map[string]string
		status             int
	}{
		{"GET", "", "", map[string]string{"Host": "evil.test"}, 403},
		{"GET", "", "", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"POST", "challenge", "", map[string]string{"Origin": "http://evil.test"}, 403},
		{"POST", "challenge", "", map[string]string{"Origin": "null"}, 403},
		{"POST", "challenge", "", map[string]string{"Origin": ""}, 403},
		{"POST", "siteverify", `{}`, nil, 404},
		{"POST", "claim", `{}`, nil, 404},
		{"GET", "?url=https://evil.test", "", nil, 404},
		{"GET", "../app.js", "", nil, 404},
		{"POST", "redeem", `{}`, nil, 409},
		{"POST", "challenge", strings.Repeat("x", (64<<10)+1), nil, 413},
		{"POST", "challenge", `{}`, nil, 400},
	} {
		if got := request(t, client, b, tc.method, tc.path, tc.body, tc.headers).StatusCode; got != tc.status {
			t.Errorf("%s %s: %d want %d", tc.method, tc.path, got, tc.status)
		}
	}
}

func TestBridgeErrorsNeverCompleteOrRetry(t *testing.T) {
	for _, code := range []int{400, 429, 503, 302, 0} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			calls := 0
			b, client := testBridge(t, func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					return response(200, `{"token":"signed"}`), nil
				}
				if code == 0 {
					return nil, errors.New("network lost")
				}
				r := response(code, `{"success":false,"error":"instr_blocked"}`)
				r.Header.Set("Retry-After", "60")
				r.Header.Set("Location", "https://evil.test/")
				return r, nil
			})
			request(t, client, b, "POST", "challenge", "", nil)
			r := request(t, client, b, "POST", "redeem", `{"solutions":[]}`, nil)
			if r.StatusCode < 400 {
				t.Fatalf("status=%d", r.StatusCode)
			}
			if code == 429 && r.Header.Get("Retry-After") != "60" {
				t.Fatal("lost cooldown")
			}
			if request(t, client, b, "POST", "complete", "", nil).StatusCode != 409 {
				t.Fatal("accepted failed proof")
			}
			if calls != 2 {
				t.Fatalf("retried %d times", calls)
			}
			select {
			case <-b.done:
				t.Fatal("completed after upstream error")
			default:
			}
		})
	}
}

func TestSolveCancelAndTimeoutCloseListener(t *testing.T) {
	for _, cancelPage := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		var address string
		_, err := Solve(ctx, Options{Origin: "https://cap.lafi.sh", Endpoint: testEndpoint, Open: func(u string) error {
			address = u
			if cancelPage {
				r, _ := http.NewRequest("POST", u+"cancel", nil)
				r.Header.Set("Origin", r.URL.Scheme+"://"+r.URL.Host)
				resp, err := http.DefaultClient.Do(r)
				if err != nil {
					return err
				}
				resp.Body.Close()
			}
			return nil
		}})
		cancel()
		want := error(context.DeadlineExceeded)
		if cancelPage {
			want = ErrCanceled
		}
		if !errors.Is(err, want) {
			t.Fatalf("err=%v want=%v", err, want)
		}
		c := &http.Client{Timeout: time.Second}
		if resp, err := c.Get(address); err == nil {
			resp.Body.Close()
			t.Fatal("listener still open")
		}
	}
}

func TestCancelWinsOverAnInflightRedeem(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	b, client := testBridge(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/challenge") {
			return response(200, `{"token":"signed"}`), nil
		}
		close(entered)
		<-release
		return response(200, `{"success":true,"token":"id:too-late"}`), nil
	})
	request(t, client, b, "POST", "challenge", "", nil)
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		r, _ := http.NewRequest("POST", b.origin+b.path+"redeem", strings.NewReader(`{}`))
		r.Header.Set("Origin", b.origin)
		resp, err := client.Do(r)
		if err != nil {
			t.Error(err)
			return
		}
		resp.Body.Close()
	}()
	<-entered
	if got := request(t, client, b, "POST", "challenge", "", nil).StatusCode; got != 409 {
		t.Errorf("parallel request: %d", got)
	}
	if got := request(t, client, b, "POST", "cancel", "", nil).StatusCode; got != 204 {
		t.Errorf("cancel: %d", got)
	}
	result := <-b.done
	close(release)
	<-returned
	if result.err != ErrCanceled || result.token != "" {
		t.Fatalf("cancellation lost: %+v", result)
	}
	if got := request(t, client, b, "POST", "complete", "", nil).StatusCode; got != 410 {
		t.Fatalf("late token accepted: %d", got)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.token != "" {
		t.Fatal("late redeem retained token after cancellation")
	}
}
