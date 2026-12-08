package auth

import (
	"errors"
	"net/http"
	"strings"
)

// Authenticator turns an HTTP request into an Identity.
type Authenticator struct {
	Config   *Config
	Verifier *Verifier // nil in mode none
}

// New builds the authenticator for a loaded config.
func New(c *Config) *Authenticator {
	a := &Authenticator{Config: c}
	switch c.Auth.Mode {
	case ModeCloudflareAccess:
		a.Verifier = &Verifier{
			Issuer:   c.Auth.TeamDomain,
			Audience: c.Auth.Audience,
			JWKSURL:  c.Auth.TeamDomain + "/cdn-cgi/access/certs",
		}
	case ModeOAuth:
		a.Verifier = &Verifier{
			Issuer:   c.Auth.Issuer,
			Audience: c.Auth.Audience,
			JWKSURL:  c.Auth.JWKSURL,
			Scopes:   c.Auth.Scopes,
		}
	}
	return a
}

// Failure says why a request was refused and how to answer it.
type Failure struct {
	Status int    // 401: sign in (again); 403: signed in but not allowed
	Reason string // for the server's log and the audit record, never secrets
}

func (f *Failure) Error() string { return f.Reason }

// Identify checks the request's credentials. In mode none everyone is Anonymous.
func (a *Authenticator) Identify(r *http.Request) (*Identity, *Failure) {
	if a.Verifier == nil {
		return Anonymous(), nil
	}
	var token string
	switch a.Config.Auth.Mode {
	case ModeCloudflareAccess:
		token = strings.TrimSpace(r.Header.Get(HeaderCloudflare))
		if token == "" {
			return nil, &Failure{http.StatusUnauthorized, "no " + HeaderCloudflare + " header: is the request coming through Cloudflare Access?"}
		}
	case ModeOAuth:
		h := r.Header.Get("Authorization")
		if len(h) < 7 || !strings.EqualFold(h[:7], "bearer ") {
			return nil, &Failure{http.StatusUnauthorized, "no bearer token"}
		}
		token = strings.TrimSpace(h[7:])
	}
	claims, err := a.Verifier.Verify(r.Context(), token)
	if err != nil {
		if errors.Is(err, ErrToken) {
			return nil, &Failure{http.StatusUnauthorized, err.Error()}
		}
		// The issuer's keys could not be loaded: not the caller's fault.
		return nil, &Failure{http.StatusServiceUnavailable, err.Error()}
	}
	subject := claims.String(a.Config.Auth.IdentityClaim)
	if subject == "" {
		subject = claims.Subject
	}
	if subject == "" { // a Cloudflare Access service token names its client id here
		subject = claims.String("common_name")
	}
	if subject == "" {
		return nil, &Failure{http.StatusUnauthorized, "the token names nobody (no " + a.Config.Auth.IdentityClaim + " or sub claim)"}
	}
	id, err := a.Config.Authorize(subject, claims.Strings(a.Config.Auth.GroupsClaim))
	if err != nil {
		return nil, &Failure{http.StatusForbidden, subject + " is " + err.Error()}
	}
	return id, nil
}
