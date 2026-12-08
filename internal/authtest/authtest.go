// Package authtest is a fake token issuer for tests: it serves a key set and signs JWTs.
package authtest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Issuer signs RS256 tokens with key id "k1" and serves its keys.
type Issuer struct {
	Server *httptest.Server
	Key    *rsa.PrivateKey
}

// New starts an issuer that serves /jwks, /cdn-cgi/access/certs and OAuth metadata.
func New(t *testing.T) *Issuer {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	is := &Issuer{Key: k}
	mux := http.NewServeMux()
	jwks := func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256",
			"n": b64(k.N.Bytes()), "e": b64(big.NewInt(int64(k.E)).Bytes()),
		}}})
	}
	mux.HandleFunc("/jwks", jwks)
	mux.HandleFunc("/cdn-cgi/access/certs", jwks)
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"issuer": is.URL(), "jwks_uri": is.URL() + "/jwks"})
	})
	is.Server = httptest.NewTLSServer(mux)
	t.Cleanup(is.Server.Close)
	return is
}

// URL is the issuer.
func (is *Issuer) URL() string { return is.Server.URL }

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// Token signs claims; exp defaults to an hour from now and iss to the issuer.
func (is *Issuer) Token(claims map[string]any) string {
	c := map[string]any{"iss": is.URL(), "exp": time.Now().Add(time.Hour).Unix()}
	for k, v := range claims {
		if v == nil {
			delete(c, k)
			continue
		}
		c[k] = v
	}
	return is.Sign(map[string]any{"alg": "RS256", "kid": "k1", "typ": "JWT"}, c)
}

// Sign signs any header and claims with the issuer's key (RS256).
func (is *Issuer) Sign(header, claims map[string]any) string {
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	signed := b64(h) + "." + b64(c)
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, is.Key, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	return signed + "." + b64(sig)
}
