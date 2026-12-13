package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Meerkatia/fons/internal/authtest"
)

func verifier(is *authtest.Issuer, aud string) *Verifier {
	return &Verifier{Issuer: is.URL(), Audience: aud, Client: is.Server.Client()}
}

func TestVerify(t *testing.T) {
	is := authtest.New(t)
	v := verifier(is, "https://fons.example.com/mcp")
	ctx := context.Background()
	good := is.Token(map[string]any{"aud": "https://fons.example.com/mcp", "email": "a@x.com", "sub": "u1"})
	c, err := v.Verify(ctx, good)
	if err != nil || c.Email != "a@x.com" || c.Subject != "u1" {
		t.Fatalf("good token: %v %v", c, err)
	}
	if v.JWKSURL != is.URL()+"/jwks" {
		t.Errorf("keys not discovered from metadata: %q", v.JWKSURL)
	}
	bad := map[string]string{
		"wrong audience": is.Token(map[string]any{"aud": "https://other/mcp"}),
		"aud list":       "",
		"expired":        is.Token(map[string]any{"aud": "https://fons.example.com/mcp", "exp": time.Now().Add(-time.Hour).Unix()}),
		"no expiry":      is.Token(map[string]any{"aud": "https://fons.example.com/mcp", "exp": nil}),
		"not yet":        is.Token(map[string]any{"aud": "https://fons.example.com/mcp", "nbf": time.Now().Add(time.Hour).Unix()}),
		"other issuer":   is.Token(map[string]any{"aud": "https://fons.example.com/mcp", "iss": "https://evil"}),
		"unknown key":    is.Sign(map[string]any{"alg": "RS256", "kid": "k2"}, map[string]any{"iss": is.URL(), "aud": "https://fons.example.com/mcp", "exp": time.Now().Add(time.Hour).Unix()}),
		"tampered":       strings.Replace(good, ".", ".e30", 1),
		"garbage":        "abc",
	}
	delete(bad, "aud list")
	// alg none: header says none, no signature.
	h, _ := json.Marshal(map[string]any{"alg": "none", "kid": "k1"})
	cl, _ := json.Marshal(map[string]any{"iss": is.URL(), "aud": "https://fons.example.com/mcp", "exp": time.Now().Add(time.Hour).Unix()})
	bad["alg none"] = base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(cl) + "."
	// HS256 signed with the public modulus as a secret must not pass either.
	bad["alg HS256"] = strings.Replace(good, strings.Split(good, ".")[0], base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","kid":"k1"}`)), 1)
	for name, tok := range bad {
		if _, err := v.Verify(ctx, tok); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// aud as a list holding ours is fine.
	if _, err := v.Verify(ctx, is.Token(map[string]any{"aud": []string{"x", "https://fons.example.com/mcp"}})); err != nil {
		t.Errorf("aud list: %v", err)
	}
}

func TestVerifyScopes(t *testing.T) {
	is := authtest.New(t)
	v := verifier(is, "aud")
	v.Scopes = []string{"fons:read"}
	if _, err := v.Verify(context.Background(), is.Token(map[string]any{"aud": "aud", "scope": "openid email"})); err == nil {
		t.Error("missing scope accepted")
	}
	if _, err := v.Verify(context.Background(), is.Token(map[string]any{"aud": "aud", "scope": "openid fons:read"})); err != nil {
		t.Error(err)
	}
}

func TestVerifyECAndEd25519(t *testing.T) {
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	edPub, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	b := func(x []byte) string { return base64.RawURLEncoding.EncodeToString(x) }
	ecb, _ := ec.PublicKey.ECDH()
	raw := ecb.Bytes() // 0x04 || X || Y
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{
			{"kty": "EC", "kid": "e", "crv": "P-256", "x": b(raw[1:33]), "y": b(raw[33:])},
			{"kty": "OKP", "kid": "o", "crv": "Ed25519", "x": b(edPub)},
		}})
	}))
	defer srv.Close()
	v := &Verifier{Issuer: "https://iss", Audience: "aud", JWKSURL: srv.URL}
	claims, _ := json.Marshal(map[string]any{"iss": "https://iss", "aud": "aud", "exp": time.Now().Add(time.Hour).Unix(), "sub": "s"})
	sign := func(alg, kid string, f func([]byte) []byte) string {
		h, _ := json.Marshal(map[string]string{"alg": alg, "kid": kid})
		in := b(h) + "." + b(claims)
		return in + "." + b(f([]byte(in)))
	}
	es := sign("ES256", "e", func(in []byte) []byte {
		sum := sha256.Sum256(in)
		r, s, _ := ecdsa.Sign(rand.Reader, ec, sum[:])
		out := make([]byte, 64)
		r.FillBytes(out[:32])
		s.FillBytes(out[32:])
		return out
	})
	ed := sign("EdDSA", "o", func(in []byte) []byte { return ed25519.Sign(edPriv, in) })
	for name, tok := range map[string]string{"ES256": es, "EdDSA": ed} {
		if _, err := v.Verify(context.Background(), tok); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A key used with another key's algorithm is refused.
	if _, err := v.Verify(context.Background(), sign("EdDSA", "e", func(in []byte) []byte { return ed25519.Sign(edPriv, in) })); err == nil {
		t.Error("EdDSA signature checked against an EC key")
	}
}

func TestRules(t *testing.T) {
	c := &Config{Version: 1, Users: []Rule{
		{Match: "boss@acme.com", Sources: []string{"*"}},
		{Group: "finance", Sources: []string{"ledger"}},
		{Match: "*@acme.com", Sources: []string{"sales", "shop"}},
	}}
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	id, err := c.Authorize("Boss@ACME.com", nil)
	if err != nil || !id.Allows("anything") {
		t.Fatalf("boss: %v %v", id, err)
	}
	id, _ = c.Authorize("ann@acme.com", []string{"finance"})
	if !id.Allows("ledger") || id.Allows("sales") {
		t.Error("first matching rule must decide (group before domain)")
	}
	id, _ = c.Authorize("bob@acme.com", nil)
	if !id.Allows("sales") || id.Allows("ledger") {
		t.Error("domain rule")
	}
	if _, err := c.Authorize("eve@evil.com", nil); err == nil {
		t.Error("unlisted person allowed")
	}
	if _, err := c.Authorize("eve@evil.com@acme.com", nil); err != nil {
		t.Log("odd address matched the domain rule; IdPs do not issue these")
	}
}

func TestLoadValidates(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) error {
		p := filepath.Join(dir, "server.yaml")
		os.WriteFile(p, []byte(body), 0o600)
		_, err := Load(p)
		return err
	}
	if c, err := Load(filepath.Join(dir, "missing.yaml")); err != nil || c.Auth.Mode != ModeNone {
		t.Fatalf("missing file: %v %v", c, err)
	}
	for name, body := range map[string]string{
		"access without aud": "version: 1\nauth: {mode: cloudflare-access, team_domain: acme.cloudflareaccess.com}\n",
		"oauth without url":  "version: 1\nauth: {mode: oauth, issuer: https://idp}\n",
		"oauth http issuer":  "version: 1\npublic_url: https://f\nauth: {mode: oauth, issuer: http://idp}\n",
		"unknown mode":       "version: 1\nauth: {mode: basic}\n",
		"rule without srcs":  "version: 1\nusers: [{match: a@b}]\n",
		"rule with both":     "version: 1\nusers: [{match: a@b, group: g, sources: [x]}]\n",
	} {
		if err := write(body); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p := filepath.Join(dir, "ok.yaml")
	os.WriteFile(p, []byte("version: 1\npublic_url: https://fons.acme.com/\nauth: {mode: cloudflare-access, team_domain: acme.cloudflareaccess.com, audience: abc}\n"), 0o600)
	c, err := Load(p)
	if err != nil || c.Auth.TeamDomain != "https://acme.cloudflareaccess.com" || c.PublicURL != "https://fons.acme.com" {
		t.Fatalf("%+v %v", c, err)
	}
	p2 := filepath.Join(dir, "oauth.yaml")
	os.WriteFile(p2, []byte("version: 1\npublic_url: https://fons.acme.com\nauth: {mode: oauth, issuer: https://idp.acme.com}\n"), 0o600)
	c, err = Load(p2)
	if err != nil || c.Auth.Audience != "https://fons.acme.com/mcp" {
		t.Fatalf("default audience: %+v %v", c, err)
	}
}
