// Package auth decides who is calling a remote `fons mcp --http` server and which sources
// that person may use.
//
// fons never runs a login page itself. Someone else signs the person in and hands fons a
// signed JWT, which fons checks against that issuer's public keys:
//
//   - cloudflare-access: Cloudflare Access sits in front (usually with Cloudflare Tunnel),
//     signs the person in with your identity provider, and sends the request on with the
//     Cf-Access-Jwt-Assertion header. Access can also act as the OAuth server for MCP
//     clients (its "Managed OAuth"), so Claude and other clients sign in through it.
//   - oauth: fons is an OAuth 2.1 resource server as the MCP authorization spec describes.
//     It publishes /.well-known/oauth-protected-resource pointing at your authorization
//     server (Auth0, Okta, Keycloak, Entra ID, ...), and accepts JWT access tokens issued
//     for its URL in the Authorization: Bearer header.
//
// The verified email (or subject) is then matched against the users list of server.yaml,
// which says which sources each person may see. Anyone not listed gets nothing.
package auth

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Meerkatia/fons/internal/config"
	"gopkg.in/yaml.v3"
)

// Modes.
const (
	ModeNone             = "none"
	ModeCloudflareAccess = "cloudflare-access"
	ModeOAuth            = "oauth"
)

// HeaderCloudflare is where Cloudflare Access puts its signed assertion.
const HeaderCloudflare = "Cf-Access-Jwt-Assertion"

// Config is server.yaml, next to the global sources.yaml.
type Config struct {
	Version int `yaml:"version"`
	// PublicURL is the address people reach the server at, such as https://fons.example.com.
	// It names the resource in OAuth metadata and is an allowed browser Origin.
	PublicURL string `yaml:"public_url"`
	Auth      Auth   `yaml:"auth"`
	Users     []Rule `yaml:"users"`
	// AllowedOrigins lists extra browser origins that may call the server.
	AllowedOrigins []string `yaml:"allowed_origins"`
}

// Auth says who signs people in.
type Auth struct {
	Mode string `yaml:"mode"` // none, cloudflare-access or oauth

	// cloudflare-access
	TeamDomain string `yaml:"team_domain"` // https://<team>.cloudflareaccess.com

	// oauth
	Issuer  string   `yaml:"issuer"`   // the authorization server's issuer URL
	JWKSURL string   `yaml:"jwks_url"` // optional; found from the issuer's metadata when empty
	Scopes  []string `yaml:"scopes"`   // optional scopes a token must carry (all of them)

	// both
	Audience string `yaml:"audience"` // Access: the application's AUD tag; oauth: defaults to <public_url>/mcp
	// IdentityClaim names the claim matched against users; default email, then sub.
	IdentityClaim string `yaml:"identity_claim"`
	// GroupsClaim names the claim holding the person's groups; default groups.
	GroupsClaim string `yaml:"groups_claim"`
}

// Rule gives one person, a whole domain or a group a set of sources. The first rule that
// matches decides; a person who matches none is refused.
type Rule struct {
	Match   string   `yaml:"match"`   // alice@example.com, *@example.com, or * for anyone signed in
	Group   string   `yaml:"group"`   // or: anyone whose groups claim holds this
	Sources []string `yaml:"sources"` // source names; "*" for all
}

// Path is $FONS_HOME/server.yaml (or ~/.config/fons/server.yaml).
func Path() (string, error) {
	gp, err := config.GlobalPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(gp), "server.yaml"), nil
}

// Load reads server.yaml. A missing file is a server with no sign-in and no users.
func Load(p string) (*Config, error) {
	c := &Config{Version: 1}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		c.Auth.Mode = ModeNone
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return c, nil
}

func (c *Config) validate() error {
	if c.Version != 1 {
		return fmt.Errorf("version %d is not supported (this fons reads version 1)", c.Version)
	}
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return fmt.Errorf("public_url %q must be an http(s) URL such as https://fons.example.com", c.PublicURL)
		}
		c.PublicURL = strings.TrimRight(c.PublicURL, "/")
	}
	a := &c.Auth
	if a.Mode == "" {
		a.Mode = ModeNone
	}
	switch a.Mode {
	case ModeNone:
	case ModeCloudflareAccess:
		if a.TeamDomain == "" || a.Audience == "" {
			return errors.New("auth.mode cloudflare-access needs team_domain (https://<team>.cloudflareaccess.com) and audience (the Access application's AUD tag)")
		}
		td := a.TeamDomain
		if !strings.Contains(td, "://") {
			td = "https://" + td
		}
		u, err := url.Parse(td)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("team_domain %q must look like https://<team>.cloudflareaccess.com", a.TeamDomain)
		}
		a.TeamDomain = "https://" + u.Host
	case ModeOAuth:
		if a.Issuer == "" {
			return errors.New("auth.mode oauth needs issuer (your authorization server's issuer URL)")
		}
		if u, err := url.Parse(a.Issuer); err != nil || u.Host == "" || (u.Scheme != "https" && !isLoopbackHost(u.Hostname())) {
			return fmt.Errorf("issuer %q must be an https URL", a.Issuer)
		}
		if a.Audience == "" {
			if c.PublicURL == "" {
				return errors.New("auth.mode oauth needs public_url (or audience): tokens must be issued for this server")
			}
			a.Audience = c.PublicURL + "/mcp"
		}
		if c.PublicURL == "" {
			return errors.New("auth.mode oauth needs public_url, which MCP clients use to find the authorization server")
		}
	default:
		return fmt.Errorf("auth.mode %q: use none, cloudflare-access or oauth", a.Mode)
	}
	if a.IdentityClaim == "" {
		a.IdentityClaim = "email"
	}
	if a.GroupsClaim == "" {
		a.GroupsClaim = "groups"
	}
	for i, r := range c.Users {
		if (r.Match == "") == (r.Group == "") {
			return fmt.Errorf("users[%d]: give exactly one of match or group", i)
		}
		if len(r.Sources) == 0 {
			return fmt.Errorf("users[%d]: sources is empty; list source names or \"*\"", i)
		}
		if r.Match != "" {
			if _, err := path.Match(strings.ToLower(r.Match), ""); err != nil {
				return fmt.Errorf("users[%d]: match %q: %w", i, r.Match, err)
			}
		}
	}
	return nil
}

func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Identity is a signed-in person and the sources they may use.
type Identity struct {
	Subject string // the matched identity: email, or sub
	Groups  []string
	all     bool
	sources map[string]bool
}

// Anonymous is the identity of a server without sign-in: everything is allowed.
func Anonymous() *Identity { return &Identity{all: true} }

// Allows reports whether this person may use the named source.
func (id *Identity) Allows(source string) bool {
	return id == nil || id.all || id.sources[source]
}

// Filter keeps the sources this person may use.
func (id *Identity) Filter(all []config.Entry) []config.Entry {
	if id == nil || id.all {
		return all
	}
	out := make([]config.Entry, 0, len(all))
	for _, e := range all {
		if id.sources[e.Name] {
			out = append(out, e)
		}
	}
	return out
}

// ErrNotListed means the person signed in but no users rule names them.
var ErrNotListed = errors.New("signed in, but not listed in server.yaml users")

// Authorize applies the first matching rule.
func (c *Config) Authorize(subject string, groups []string) (*Identity, error) {
	id := &Identity{Subject: subject, Groups: groups}
	subj := strings.ToLower(subject)
	for _, r := range c.Users {
		ok := false
		if r.Match != "" {
			ok, _ = path.Match(strings.ToLower(r.Match), subj)
		} else {
			for _, g := range groups {
				if g == r.Group {
					ok = true
				}
			}
		}
		if !ok {
			continue
		}
		id.sources = map[string]bool{}
		for _, s := range r.Sources {
			if s == "*" {
				id.all = true
			}
			id.sources[s] = true
		}
		return id, nil
	}
	return nil, ErrNotListed
}
