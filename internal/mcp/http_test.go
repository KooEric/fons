package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Meerkatia/fons/internal/auth"
	"github.com/Meerkatia/fons/internal/authtest"
	"github.com/Meerkatia/fons/internal/config"
)

type httpClient struct {
	t      *testing.T
	url    string
	header http.Header
	sid    string
}

func (c *httpClient) post(body string) (*http.Response, map[string]any) {
	c.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, c.url+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range c.header {
		req.Header[k] = v
	}
	if c.sid != "" {
		req.Header.Set("Mcp-Session-Id", c.sid)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	json.NewDecoder(resp.Body).Decode(&m)
	return resp, m
}

func (c *httpClient) initialize() {
	c.t.Helper()
	resp, m := c.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"claude","version":"9"}}}`)
	if resp.StatusCode != 200 || m["result"] == nil {
		c.t.Fatalf("initialize: %d %v", resp.StatusCode, m)
	}
	c.sid = resp.Header.Get("Mcp-Session-Id")
	if c.sid == "" {
		c.t.Fatal("no session id")
	}
	if resp, _ := c.post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`); resp.StatusCode != http.StatusAccepted {
		c.t.Fatalf("notification: %d", resp.StatusCode)
	}
}

func (c *httpClient) tool(name string, args map[string]any) (string, bool) {
	c.t.Helper()
	resp, m := c.post(call(7, name, args))
	if resp.StatusCode != 200 {
		c.t.Fatalf("%s: HTTP %d %v", name, resp.StatusCode, m)
	}
	return text(c.t, m)
}

// httpSetup adds a second file source, writes server.yaml and starts the server.
func httpSetup(t *testing.T, serverYAML string) (*httptest.Server, string) {
	t.Helper()
	dir := setup(t)
	if err := os.WriteFile(filepath.Join(dir, "data", "ledger.csv"), []byte("acct,amount\n1,10\n2,20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gp, _ := config.GlobalPath()
	f, _ := config.Read(gp)
	f.Sources["ledger"] = config.Source{Kind: config.KindFiles, URL: filepath.Join(dir, "data", "ledger.csv")}
	if err := config.Write(gp, f); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(os.Getenv("FONS_HOME"), "server.yaml")
	if err := os.WriteFile(p, []byte(serverYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := auth.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return httpServer(t, cfg), dir
}

func httpServer(t *testing.T, cfg *auth.Config) *httptest.Server {
	a := auth.New(cfg)
	h := NewHTTP(New(Options{Version: "test", GlobalOnly: true}), a)
	ts := httptest.NewServer(h.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestHTTPCloudflareAccessPerUserSources(t *testing.T) {
	is := authtest.New(t)
	ts, _ := httpSetup(t, "version: 1\nauth: {mode: cloudflare-access, team_domain: x.cloudflareaccess.com, audience: AUD}\n"+
		"users:\n  - {match: boss@acme.com, sources: ['*']}\n  - {match: '*@acme.com', sources: [users]}\n")
	// Point the verifier at the fake issuer (team domains are https://<team>.cloudflareaccess.com).
	cfg, _ := auth.Load(filepath.Join(os.Getenv("FONS_HOME"), "server.yaml"))
	cfg.Auth.TeamDomain = is.URL()
	a := auth.New(cfg)
	a.Verifier.Client = is.Server.Client()
	h := NewHTTP(New(Options{Version: "test", GlobalOnly: true}), a)
	ts.Config.Handler = h.Handler()

	tok := func(email string) http.Header {
		return http.Header{"Cf-Access-Jwt-Assertion": {is.Token(map[string]any{"aud": []string{"AUD"}, "email": email, "type": "app"})}}
	}
	ann := &httpClient{t: t, url: ts.URL, header: tok("ann@acme.com")}
	ann.initialize()
	msg, _ := ann.tool("list_sources", nil)
	if !strings.Contains(msg, `"users"`) || strings.Contains(msg, "ledger") || strings.Contains(msg, "shop") {
		t.Fatalf("ann sees: %s", msg)
	}
	if msg, isErr := ann.tool("query", map[string]any{"sql": "select count(*) from ledger"}); !isErr {
		t.Errorf("ann read ledger: %s", msg)
	}
	if msg, isErr := ann.tool("peek", map[string]any{"table": "ledger"}); !isErr || !strings.Contains(msg, "no source") {
		t.Errorf("ann peeked ledger: %s", msg)
	}
	if msg, isErr := ann.tool("query", map[string]any{"sql": "select count(*) n from users"}); isErr || !strings.Contains(msg, "[3]") {
		t.Errorf("ann's own source: %s", msg)
	}
	boss := &httpClient{t: t, url: ts.URL, header: tok("boss@acme.com")}
	boss.initialize()
	if msg, isErr := boss.tool("query", map[string]any{"sql": "select sum(amount) from ledger"}); isErr || !strings.Contains(msg, "30") {
		t.Errorf("boss: %s", msg)
	}
	// Ann cannot ride on the boss's session.
	ann.sid = boss.sid
	if resp, _ := ann.post(call(8, "list_sources", nil)); resp.StatusCode != http.StatusNotFound {
		t.Errorf("session of another person: HTTP %d", resp.StatusCode)
	}
	// Signed in but unlisted: 403. No header: 401.
	eve := &httpClient{t: t, url: ts.URL, header: tok("eve@evil.com")}
	if resp, _ := eve.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`); resp.StatusCode != http.StatusForbidden {
		t.Errorf("unlisted: HTTP %d", resp.StatusCode)
	}
	anon := &httpClient{t: t, url: ts.URL}
	if resp, _ := anon.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no token: HTTP %d", resp.StatusCode)
	}
	// A token for another Access application is refused.
	other := &httpClient{t: t, url: ts.URL, header: http.Header{"Cf-Access-Jwt-Assertion": {is.Token(map[string]any{"aud": "OTHER", "email": "boss@acme.com"})}}}
	if resp, _ := other.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("other app's token: HTTP %d", resp.StatusCode)
	}
	// The audit record names the person and the surface.
	b, _ := os.ReadFile(os.Getenv("FONS_AUDIT"))
	if !strings.Contains(string(b), `"surface":"mcp-http"`) || !strings.Contains(string(b), `"user":"ann@acme.com"`) || !strings.Contains(string(b), `"client":"claude 9"`) {
		t.Errorf("audit: %s", b)
	}
}

func TestHTTPOAuthResourceServer(t *testing.T) {
	is := authtest.New(t)
	ts, _ := httpSetup(t, "version: 1\nusers: [{match: '*', sources: [users]}]\n")
	cfg := &auth.Config{Version: 1, PublicURL: "https://fons.acme.com",
		Auth:  auth.Auth{Mode: auth.ModeOAuth, Issuer: is.URL(), Audience: "https://fons.acme.com/mcp", IdentityClaim: "email", GroupsClaim: "groups"},
		Users: []auth.Rule{{Match: "*", Sources: []string{"users"}}}}
	a := auth.New(cfg)
	a.Verifier.Client = is.Server.Client()
	ts.Config.Handler = NewHTTP(New(Options{GlobalOnly: true}), a).Handler()

	anon := &httpClient{t: t, url: ts.URL}
	resp, _ := anon.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if resp.StatusCode != 401 || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `resource_metadata="https://fons.acme.com/.well-known/oauth-protected-resource/mcp"`) {
		t.Fatalf("401 challenge: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	mr, err := http.Get(ts.URL + "/.well-known/oauth-protected-resource/mcp")
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	json.NewDecoder(mr.Body).Decode(&meta)
	mr.Body.Close()
	if meta["resource"] != "https://fons.acme.com/mcp" || meta["authorization_servers"].([]any)[0] != is.URL() {
		t.Fatalf("metadata: %v", meta)
	}
	// A token without email falls back to sub.
	c := &httpClient{t: t, url: ts.URL, header: http.Header{"Authorization": {"Bearer " + is.Token(map[string]any{"aud": "https://fons.acme.com/mcp", "sub": "svc-1"})}}}
	c.initialize()
	if msg, isErr := c.tool("list_sources", nil); isErr || !strings.Contains(msg, "users") || strings.Contains(msg, "ledger") {
		t.Errorf("sources: %s", msg)
	}
	// The single-SELECT lock holds over HTTP too.
	if msg, isErr := c.tool("query", map[string]any{"sql": "select 1; copy (select 1) to '/tmp/x.csv'"}); !isErr || !strings.Contains(msg, "single SELECT") {
		t.Errorf("copy: %s", msg)
	}
	if msg, isErr := c.tool("query", map[string]any{"sql": "select * from read_csv('" + filepath.Join(filepath.Dir(os.Getenv("FONS_AUDIT")), "sources.yaml") + "')"}); !isErr {
		t.Errorf("read outside sources: %s", msg)
	}
	// Masking holds.
	if msg, _ := c.tool("query", map[string]any{"sql": "select email from users"}); strings.Contains(msg, "a@x.com") {
		t.Errorf("email not masked: %s", msg)
	}
}

func TestHTTPTransportRules(t *testing.T) {
	ts, dir := httpSetup(t, "version: 1\n")
	c := &httpClient{t: t, url: ts.URL}
	// Without initialize there is no session.
	if resp, _ := c.post(call(1, "list_sources", nil)); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("no session: %d", resp.StatusCode)
	}
	c.initialize()
	if msg, isErr := c.tool("list_sources", nil); isErr || !strings.Contains(msg, "ledger") {
		t.Errorf("no-auth local server sees all global sources: %s", msg)
	}
	// A project file in the folder the server started in is ignored.
	os.MkdirAll(filepath.Join(dir, ".fons"), 0o700)
	os.WriteFile(filepath.Join(dir, ".fons", "sources.yaml"), []byte("version: 1\nsources:\n  sneaky: {kind: files, url: /etc/hosts}\n"), 0o600)
	if msg, _ := c.tool("list_sources", nil); strings.Contains(msg, "sneaky") {
		t.Errorf("project source served: %s", msg)
	}
	// Batches, GET, a bad Origin, an unknown protocol version, and proxied requests without sign-in.
	if resp, _ := c.post(`[` + call(2, "list_sources", nil) + `]`); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("batch: %d", resp.StatusCode)
	}
	if resp, _ := http.Get(ts.URL + "/mcp"); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", resp.StatusCode)
	}
	for name, h := range map[string]http.Header{
		"origin":  {"Origin": {"https://evil.example"}},
		"version": {"Mcp-Protocol-Version": {"1999-01-01"}},
		"tunnel":  {"Cf-Connecting-Ip": {"203.0.113.9"}},
		"proxy":   {"X-Forwarded-For": {"203.0.113.9"}},
	} {
		bad := &httpClient{t: t, url: ts.URL, header: h, sid: c.sid}
		if resp, _ := bad.post(call(3, "list_sources", nil)); resp.StatusCode < 400 {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	// DELETE ends the session.
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/mcp", nil)
	req.Header.Set("Mcp-Session-Id", c.sid)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %v %v", resp, err)
	}
	if resp, _ := c.post(call(4, "list_sources", nil)); resp.StatusCode != http.StatusNotFound {
		t.Errorf("after delete: %d", resp.StatusCode)
	}
	// Too large.
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + string(bytes.Repeat([]byte("a"), maxBody)) + `"}}`
	if resp, _ := c.post(big); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("large: %d", resp.StatusCode)
	}
	if r, _ := http.Get(ts.URL + "/healthz"); r.StatusCode != 200 {
		t.Error("healthz")
	}
}
