package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Meerkatia/fons/internal/auth"
)

// HTTP serves the same tools over MCP's Streamable HTTP transport at /mcp:
//
//	POST   /mcp  one JSON-RPC message; a request gets one application/json reply,
//	             a notification or response gets 202 Accepted
//	GET    /mcp  405: fons never sends messages of its own, so it opens no SSE stream
//	DELETE /mcp  ends the session named by Mcp-Session-Id
//
// plus /.well-known/oauth-protected-resource (RFC 9728) in oauth mode, and /healthz.
// Every /mcp request is authenticated; the person's identity is bound to the session it
// started, and decides which sources the tools can see.
type HTTP struct {
	srv  *Server
	auth *auth.Authenticator
	cfg  *auth.Config
	Log  io.Writer // one line per refused request; nil to stay quiet

	mu       sync.Mutex
	sessions map[string]*httpSession
}

type httpSession struct {
	clientSession
	subject string
	used    time.Time
}

const (
	maxSessions = 1000
	sessionIdle = 24 * time.Hour
	maxBody     = 4 << 20
)

// NewHTTP wraps a server for HTTP. The server should have GlobalOnly set.
func NewHTTP(s *Server, a *auth.Authenticator) *HTTP {
	return &HTTP{srv: s, auth: a, cfg: a.Config, sessions: map[string]*httpSession{}}
}

// Handler returns the routes.
func (h *HTTP) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", h.serveMCP)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "ok\n")
	})
	if h.cfg.Auth.Mode == auth.ModeOAuth {
		mux.HandleFunc("/.well-known/oauth-protected-resource", h.serveResourceMetadata)
		mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", h.serveResourceMetadata)
	}
	return mux
}

func (h *HTTP) logf(format string, a ...any) {
	if h.Log != nil {
		fmt.Fprintf(h.Log, "fons mcp: "+format+"\n", a...)
	}
}

func (h *HTTP) resourceMetadataURL() string {
	return h.cfg.PublicURL + "/.well-known/oauth-protected-resource/mcp"
}

func (h *HTTP) serveResourceMetadata(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	meta := map[string]any{
		"resource":                 h.cfg.Auth.Audience,
		"authorization_servers":    []string{h.cfg.Auth.Issuer},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "fons",
	}
	if len(h.cfg.Auth.Scopes) > 0 {
		meta["scopes_supported"] = h.cfg.Auth.Scopes
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(meta)
}

// originAllowed guards against DNS rebinding: a browser page on another site must not
// reach a server on localhost or the private network. Requests without Origin (every
// non-browser MCP client) pass.
func (h *HTTP) originAllowed(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	ou, err := url.Parse(o)
	if err != nil {
		return false
	}
	if h.cfg.PublicURL != "" {
		if pu, err := url.Parse(h.cfg.PublicURL); err == nil && strings.EqualFold(pu.Scheme+"://"+pu.Host, ou.Scheme+"://"+ou.Host) {
			return true
		}
	}
	for _, a := range h.cfg.AllowedOrigins {
		if strings.EqualFold(strings.TrimRight(a, "/"), ou.Scheme+"://"+ou.Host) {
			return true
		}
	}
	return false
}

func jsonError(w http.ResponseWriter, status int, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{code, msg}})
}

func (h *HTTP) serveMCP(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r) {
		h.logf("refused origin %q", r.Header.Get("Origin"))
		jsonError(w, http.StatusForbidden, -32000, "origin not allowed")
		return
	}
	switch r.Method {
	case http.MethodPost, http.MethodDelete:
	case http.MethodGet:
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "fons sends no server-initiated messages; POST requests to /mcp", http.StatusMethodNotAllowed)
		return
	default:
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.cfg.Auth.Mode == auth.ModeNone && proxied(r) {
		// Without sign-in the server is for this machine only. A request relayed by a
		// tunnel or proxy (cloudflared, ngrok, nginx) could come from anyone.
		h.logf("refused a proxied request without sign-in configured; set auth in server.yaml")
		jsonError(w, http.StatusForbidden, -32001, "this fons server has no sign-in, so it only answers its own machine")
		return
	}
	id, fail := h.auth.Identify(r)
	if fail != nil {
		h.logf("refused %s: %s", r.RemoteAddr, fail.Reason)
		if fail.Status == http.StatusUnauthorized && h.cfg.Auth.Mode == auth.ModeOAuth {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata=%q`, h.resourceMetadataURL()))
		}
		msg := "sign-in required"
		switch fail.Status {
		case http.StatusForbidden:
			msg = "you are signed in but have no access to this fons server; ask its owner to add you to server.yaml"
		case http.StatusServiceUnavailable:
			msg = "the server cannot check sign-ins right now"
		}
		jsonError(w, fail.Status, -32001, msg)
		return
	}
	if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !knownVersion(v) {
		jsonError(w, http.StatusBadRequest, -32600, "unsupported MCP-Protocol-Version "+v)
		return
	}
	sid := r.Header.Get("Mcp-Session-Id")
	if r.Method == http.MethodDelete {
		if sid == "" {
			http.Error(w, "no Mcp-Session-Id", http.StatusBadRequest)
			return
		}
		h.mu.Lock()
		if s, ok := h.sessions[sid]; ok && s.subject == id.Subject {
			delete(h.sessions, sid)
		}
		h.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		jsonError(w, http.StatusBadRequest, -32700, "cannot read body")
		return
	}
	if len(body) > maxBody {
		jsonError(w, http.StatusRequestEntityTooLarge, -32600, "message too large")
		return
	}
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		jsonError(w, http.StatusBadRequest, -32600, "batches are not supported; send one message per request")
		return
	}
	var req request
	if err := json.Unmarshal(body, &req); err != nil {
		jsonError(w, http.StatusBadRequest, -32700, "parse error")
		return
	}
	if req.Method == "" { // a response to a server request; fons sends none
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var cs *clientSession
	if req.Method == "initialize" {
		// No one else knows the new id until this reply, so handle may fill in the client name.
		var sess *httpSession
		sess, sid = h.newSession(id)
		cs = &sess.clientSession
		w.Header().Set("Mcp-Session-Id", sid)
	} else {
		if sid == "" {
			jsonError(w, http.StatusBadRequest, -32600, "no Mcp-Session-Id: send initialize first")
			return
		}
		c, ok := h.session(sid, id)
		if !ok {
			// Unknown, expired, or started by someone else: the client starts over.
			jsonError(w, http.StatusNotFound, -32001, "session not found; initialize again")
			return
		}
		// The token may have been re-issued with different access: use the current rule.
		c.id = id
		cs = &c
	}
	result, rerr := h.srv.handle(r.Context(), cs, req)
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	resp := response{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr}
	if rerr == nil && result == nil {
		resp.Result = struct{}{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// proxied reports whether a request was relayed by a tunnel or reverse proxy.
func proxied(r *http.Request) bool {
	for _, k := range []string{"Cf-Connecting-Ip", "Cf-Ray", "X-Forwarded-For", "X-Real-Ip", "Forwarded", "Ngrok-Trace-Id"} {
		if r.Header.Get(k) != "" {
			return true
		}
	}
	return false
}

func knownVersion(v string) bool {
	for _, k := range protocolVersions {
		if k == v {
			return true
		}
	}
	return false
}

func (h *HTTP) newSession(id *auth.Identity) (*httpSession, string) {
	b := make([]byte, 16)
	rand.Read(b)
	sid := hex.EncodeToString(b)
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, s := range h.sessions {
		if now.Sub(s.used) > sessionIdle {
			delete(h.sessions, k)
		}
	}
	if len(h.sessions) >= maxSessions { // drop the least recently used
		var oldest string
		for k, s := range h.sessions {
			if oldest == "" || s.used.Before(h.sessions[oldest].used) {
				oldest = k
			}
		}
		delete(h.sessions, oldest)
	}
	s := &httpSession{clientSession: clientSession{id: id, surface: "mcp-http"}, subject: id.Subject, used: now}
	h.sessions[sid] = s
	return s, sid
}

// session returns a copy of a session's client details, so requests running at the same
// time share nothing they write.
func (h *HTTP) session(sid string, id *auth.Identity) (clientSession, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.sessions[sid]
	if !ok || s.subject != id.Subject || time.Since(s.used) > sessionIdle {
		return clientSession{}, false
	}
	s.used = time.Now()
	return s.clientSession, true
}

// ListenAndServe runs the HTTP server until ctx ends.
func (h *HTTP) ListenAndServe(ctx context.Context, addr string) error {
	hs := &http.Server{
		Addr:              addr,
		Handler:           h.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return hs.Shutdown(sctx)
	}
}
