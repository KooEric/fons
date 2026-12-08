package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Verifier checks JWTs signed by one issuer.
type Verifier struct {
	Issuer   string
	Audience string
	JWKSURL  string // set, or found from the issuer's metadata on first use
	Scopes   []string
	Client   *http.Client
	Now      func() time.Time
	Leeway   time.Duration

	mu      sync.Mutex
	keys    map[string]crypto.PublicKey // by kid
	fetched time.Time
}

// Claims are the parts of a verified token fons uses, plus the raw set.
type Claims struct {
	Subject string
	Email   string
	Raw     map[string]any
}

// String returns a claim as a string ("" when missing or not a string).
func (c Claims) String(name string) string {
	s, _ := c.Raw[name].(string)
	return s
}

// Strings returns a claim that is a list of strings, or a single string.
func (c Claims) Strings(name string) []string {
	switch v := c.Raw[name].(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// ErrToken is wrapped by every reason a token is refused.
var ErrToken = errors.New("invalid token")

func tokenErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrToken, fmt.Sprintf(format, a...))
}

// Verify checks the signature, issuer, audience, time and scopes of a compact JWT.
func (v *Verifier) Verify(ctx context.Context, token string) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Claims{}, tokenErr("not a JWT")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
		Typ string `json:"typ"`
	}
	if err := decodeSegment(parts[0], &hdr); err != nil {
		return Claims{}, tokenErr("header: %v", err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Claims{}, tokenErr("signature encoding")
	}
	key, err := v.key(ctx, hdr.Kid)
	if err != nil {
		return Claims{}, err
	}
	if err := verifySig(hdr.Alg, key, []byte(parts[0]+"."+parts[1]), sig); err != nil {
		return Claims{}, err
	}
	raw := map[string]any{}
	if err := decodeSegment(parts[1], &raw); err != nil {
		return Claims{}, tokenErr("claims: %v", err)
	}
	c := Claims{Raw: raw}
	c.Subject, c.Email = c.String("sub"), c.String("email")
	if iss := c.String("iss"); iss != v.Issuer && strings.TrimRight(iss, "/") != strings.TrimRight(v.Issuer, "/") {
		return Claims{}, tokenErr("issuer %q is not %q", iss, v.Issuer)
	}
	if !contains(c.Strings("aud"), v.Audience) {
		return Claims{}, tokenErr("not issued for this server (audience %v, want %q)", c.Strings("aud"), v.Audience)
	}
	now := time.Now()
	if v.Now != nil {
		now = v.Now()
	}
	leeway := v.Leeway
	if leeway == 0 {
		leeway = 60 * time.Second
	}
	exp, ok := numClaim(raw, "exp")
	if !ok {
		return Claims{}, tokenErr("no expiry")
	}
	if now.After(time.Unix(exp, 0).Add(leeway)) {
		return Claims{}, tokenErr("expired")
	}
	if nbf, ok := numClaim(raw, "nbf"); ok && now.Add(leeway).Before(time.Unix(nbf, 0)) {
		return Claims{}, tokenErr("not valid yet")
	}
	if len(v.Scopes) > 0 {
		have := strings.Fields(c.String("scope"))
		have = append(have, c.Strings("scp")...)
		for _, want := range v.Scopes {
			if !contains(have, want) {
				return Claims{}, tokenErr("missing scope %q", want)
			}
		}
	}
	return c, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func numClaim(m map[string]any, k string) (int64, bool) {
	switch n := m[k].(type) {
	case float64:
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	}
	return 0, false
}

func decodeSegment(seg string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func verifySig(alg string, key crypto.PublicKey, signed, sig []byte) error {
	var h hash.Hash
	var ch crypto.Hash
	switch alg {
	case "RS256", "ES256", "PS256":
		h, ch = sha256.New(), crypto.SHA256
	case "RS384", "ES384", "PS384":
		h, ch = sha512.New384(), crypto.SHA384
	case "RS512", "ES512", "PS512":
		h, ch = sha512.New(), crypto.SHA512
	case "EdDSA":
	default:
		return tokenErr("algorithm %q is not accepted", alg) // "none" and HS* included
	}
	if h != nil {
		h.Write(signed)
	}
	switch k := key.(type) {
	case *rsa.PublicKey:
		switch alg[:2] {
		case "RS":
			if rsa.VerifyPKCS1v15(k, ch, h.Sum(nil), sig) == nil {
				return nil
			}
		case "PS":
			if rsa.VerifyPSS(k, ch, h.Sum(nil), sig, nil) == nil {
				return nil
			}
		}
	case *ecdsa.PublicKey:
		size := (k.Curve.Params().BitSize + 7) / 8
		if alg[:2] == "ES" && len(sig) == 2*size {
			r := new(big.Int).SetBytes(sig[:size])
			s := new(big.Int).SetBytes(sig[size:])
			if ecdsa.Verify(k, h.Sum(nil), r, s) {
				return nil
			}
		}
	case ed25519.PublicKey:
		if alg == "EdDSA" && ed25519.Verify(k, signed, sig) {
			return nil
		}
	}
	return tokenErr("bad signature")
}

// key returns the issuer's key for kid, fetching the key set when it is unknown (at most
// once a minute) or older than an hour, so rotated keys are picked up.
func (v *Verifier) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now()
	k, ok := v.keys[kid]
	stale := now.Sub(v.fetched) > time.Hour
	if ok && !stale {
		return k, nil
	}
	if v.keys == nil || stale || now.Sub(v.fetched) > time.Minute {
		if err := v.fetch(ctx); err != nil {
			if ok { // keep using a known key when the issuer cannot be reached
				return k, nil
			}
			return nil, err
		}
	}
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	if kid == "" && len(v.keys) == 1 {
		for _, k := range v.keys {
			return k, nil
		}
	}
	return nil, tokenErr("signed with an unknown key %q", kid)
}

func (v *Verifier) client() *http.Client {
	if v.Client != nil {
		return v.Client
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (v *Verifier) getJSON(ctx context.Context, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := v.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// fetch loads the key set. Called with v.mu held.
func (v *Verifier) fetch(ctx context.Context) error {
	if v.JWKSURL == "" {
		u, err := v.discover(ctx)
		if err != nil {
			return err
		}
		v.JWKSURL = u
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := v.getJSON(ctx, v.JWKSURL, &set); err != nil {
		return fmt.Errorf("signing keys: %w", err)
	}
	keys := map[string]crypto.PublicKey{}
	for _, j := range set.Keys {
		if j.Use != "" && j.Use != "sig" {
			continue
		}
		if k, err := j.public(); err == nil {
			keys[j.Kid] = k
		}
	}
	if len(keys) == 0 {
		return fmt.Errorf("signing keys: %s holds no usable key", v.JWKSURL)
	}
	v.keys, v.fetched = keys, time.Now()
	return nil
}

// discover finds jwks_uri from the issuer's OAuth (RFC 8414) or OpenID metadata.
func (v *Verifier) discover(ctx context.Context) (string, error) {
	iss := strings.TrimRight(v.Issuer, "/")
	var lastErr error
	for _, u := range []string{iss + "/.well-known/oauth-authorization-server", iss + "/.well-known/openid-configuration"} {
		var meta struct {
			Issuer  string `json:"issuer"`
			JWKSURI string `json:"jwks_uri"`
		}
		if err := v.getJSON(ctx, u, &meta); err != nil {
			lastErr = err
			continue
		}
		if meta.JWKSURI != "" {
			return meta.JWKSURI, nil
		}
	}
	return "", fmt.Errorf("cannot find the issuer's signing keys (set auth.jwks_url): %v", lastErr)
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func b64int(s string) (*big.Int, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return new(big.Int).SetBytes(b), nil
}

func (j jwk) public() (crypto.PublicKey, error) {
	switch j.Kty {
	case "RSA":
		n, err := b64int(j.N)
		if err != nil {
			return nil, err
		}
		e, err := b64int(j.E)
		if err != nil {
			return nil, err
		}
		if n.BitLen() < 2048 {
			return nil, errors.New("RSA key under 2048 bits")
		}
		return &rsa.PublicKey{N: n, E: int(e.Int64())}, nil
	case "EC":
		var curve elliptic.Curve
		switch j.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		case "P-521":
			curve = elliptic.P521()
		default:
			return nil, fmt.Errorf("curve %q", j.Crv)
		}
		x, err := b64int(j.X)
		if err != nil {
			return nil, err
		}
		y, err := b64int(j.Y)
		if err != nil {
			return nil, err
		}
		k := &ecdsa.PublicKey{Curve: curve, X: x, Y: y}
		if !curve.IsOnCurve(x, y) {
			return nil, errors.New("point not on curve")
		}
		return k, nil
	case "OKP":
		if j.Crv != "Ed25519" {
			return nil, fmt.Errorf("curve %q", j.Crv)
		}
		b, err := base64.RawURLEncoding.DecodeString(j.X)
		if err != nil || len(b) != ed25519.PublicKeySize {
			return nil, errors.New("bad Ed25519 key")
		}
		return ed25519.PublicKey(b), nil
	}
	return nil, fmt.Errorf("key type %q", j.Kty)
}
