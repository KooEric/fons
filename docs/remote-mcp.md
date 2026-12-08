# Remote fons: MCP over HTTP with sign-in

`fons mcp --http` serves the same five read-only tools as `fons mcp`, over MCP's
[Streamable HTTP](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#streamable-http)
transport, so agents on other machines (Claude on the web, a teammate's Claude Code, a
scheduled job) can reach your sources through one URL.

Local `fons mcp` on stdio is unchanged and needs no sign-in: the person who starts it is the user.

```
agent ──HTTPS──▶ Cloudflare (Access: who are you?) ──Tunnel──▶ fons mcp --http 127.0.0.1:8765 ──▶ your sources
```

## What stays the same

Every rule of [docs/mcp.md](mcp.md) holds on the HTTP path: one SELECT only, read-only
attachments, no file or network access beyond the sources, masking, row caps, timeouts,
each source's `policy`, and an audit record of every call. On top of that:

- **Only the global `sources.yaml`.** A `.fons/sources.yaml` in the folder the server was
  started in is ignored, so what the server offers never depends on where it ran.
- **Each person sees only their sources.** `server.yaml` maps a signed-in email, domain or
  group to source names. A source someone may not use does not exist for them: it is not
  listed and cannot be attached by a query. Anyone not listed is refused (HTTP 403).
- **Sessions belong to one person.** The `Mcp-Session-Id` a client gets is bound to who
  signed in; another person's token with it gets 404.
- **The record names the person.** `fons log --surface mcp-http --user ann@acme.com`.
- **No sign-in means this machine only.** Without `auth` the server refuses to listen beyond
  `127.0.0.1`, and refuses any request that came through a tunnel or proxy (it carries
  `Cf-Connecting-IP`, `X-Forwarded-For`, ...). Browser requests from other origins are
  refused too (DNS-rebinding guard).

## server.yaml

It lives next to the global `sources.yaml` (`~/.config/fons/server.yaml`, or
`$FONS_HOME/server.yaml`); `--config` points elsewhere. It holds no secrets: fons checks
signatures with the issuer's public keys.

```yaml
version: 1
public_url: https://fons.example.com     # where people reach it

auth:
  mode: cloudflare-access                 # or oauth, or none (this machine only)
  team_domain: https://acme.cloudflareaccess.com
  audience: 4714c1358e65fe4b408ad6d432a5f878f08194bdb4752441fd56faefa9b2b6f2   # Access app's AUD tag

users:                                    # the first rule that matches decides
  - match: erkoo@example.com
    sources: ["*"]                        # every source
  - group: data-team                      # the token's groups claim holds this
    sources: [warehouse, events]
  - match: "*@example.com"                # anyone at this domain
    sources: [events]
```

| Key | Meaning |
|---|---|
| `auth.mode` | `cloudflare-access`, `oauth` or `none` |
| `auth.team_domain` | Access: `https://<team>.cloudflareaccess.com` (keys come from `/cdn-cgi/access/certs`) |
| `auth.audience` | Access: the application's AUD tag. OAuth: the resource the token must be issued for (default `<public_url>/mcp`) |
| `auth.issuer` | OAuth: your authorization server's issuer URL (https) |
| `auth.jwks_url` | OAuth, optional: its key set; found from the issuer's metadata when empty |
| `auth.scopes` | OAuth, optional: scopes every token must carry |
| `auth.identity_claim` | claim matched by `match` (default `email`, then `sub`, then Access service tokens' `common_name`) |
| `auth.groups_claim` | claim holding groups (default `groups`) |
| `users[].match` | an email or subject; `*` works as a wildcard (`*@example.com`, `*`) |
| `users[].group` | instead of `match`: a group name |
| `users[].sources` | source names from `sources.yaml`, or `"*"` |
| `allowed_origins` | extra browser origins allowed to call it (`public_url` always is) |

Tokens must be signed with RS256/384/512, PS256/384/512, ES256/384/512 or EdDSA; `none` and
shared-secret (HS*) tokens are refused. Expiry is required; one minute of clock skew is allowed.

## Deploy with Cloudflare Tunnel and Access

You need a domain on Cloudflare and a (free) Zero Trust team. fons listens on localhost
only; nothing opens a port on your machine or server.

**1. Run fons**

```bash
fons mcp --http 127.0.0.1:8765
```

As a service on Linux (`/etc/systemd/system/fons.service`):

```ini
[Unit]
Description=fons remote MCP
After=network-online.target

[Service]
User=fons
Environment=FONS_HOME=/etc/fons
EnvironmentFile=/etc/fons/secrets.env      # the ${VAR} values your sources need
ExecStart=/usr/local/bin/fons mcp --http 127.0.0.1:8765
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

**2. Create the tunnel**

In the Zero Trust dashboard: *Networks → Tunnels → Create a tunnel → Cloudflared*, install
the connector with the command it shows, then add a *public hostname*
`fons.example.com` → service `http://127.0.0.1:8765`.

Or from the command line:

```bash
cloudflared tunnel login
cloudflared tunnel create fons
cloudflared tunnel route dns fons fons.example.com
cat > ~/.cloudflared/config.yml <<'YAML'
tunnel: fons
credentials-file: /home/me/.cloudflared/<tunnel-id>.json
ingress:
  - hostname: fons.example.com
    service: http://127.0.0.1:8765
  - service: http_status:404
YAML
cloudflared tunnel run fons
```

Until step 3 is done fons refuses everything coming through the tunnel (no sign-in yet).

**3. Put Access in front**

*Access controls → Applications → Add an application → Self-hosted*:

- Application domain: `fons.example.com`.
- Policy: *Allow*, include the emails, domain or IdP groups who may use fons at all.
  (Which *sources* each person gets is decided by `server.yaml`.)
- *Advanced settings → Managed OAuth*: turn on. MCP clients then sign in through Access
  with the OAuth flow they already speak, instead of a browser cookie. A short access
  token (5–15 min) and a 1–2 week grant session suit agents.
- Copy the *Application Audience (AUD) Tag* into `auth.audience`, and your team domain into
  `auth.team_domain`. Restart fons.

Access forwards each signed-in request with a `Cf-Access-Jwt-Assertion` header; fons checks
its signature against `https://<team>.cloudflareaccess.com/cdn-cgi/access/certs`, its
issuer, its audience and its expiry, then applies `users`.

**4. Connect an agent**

```bash
claude mcp add --transport http fons https://fons.example.com/mcp
```

On claude.ai: *Settings → Connectors → Add custom connector*, URL
`https://fons.example.com/mcp`. The first use opens the Access sign-in.

For a job with no browser, create an Access *service token*, add a policy with action
*Service Auth* that includes it, send `CF-Access-Client-Id` and `CF-Access-Client-Secret`
headers, and list its client id in `users` (`match: <client-id>.access`, as the token's
`common_name` reads).

**5. Optional hardening on Cloudflare**

- *Security → WAF → Rate limiting rules*: for example 60 requests per minute per IP on
  `fons.example.com/mcp`.
- *WAF custom rules*: block countries or ASNs you never use.
- Keep `max_rows`, `mask` and `allow` in each source's `policy`: they hold whoever asks.

## Native OAuth (without Cloudflare)

With `auth.mode: oauth`, fons is an OAuth 2.1 *resource server* as the
[MCP authorization spec](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization)
describes. It does not run a login page or issue tokens: your identity provider does.

```yaml
version: 1
public_url: https://fons.example.com
auth:
  mode: oauth
  issuer: https://acme.eu.auth0.com/
  # audience: https://fons.example.com/mcp   (default)
  # scopes: [fons:read]
users:
  - match: "*@example.com"
    sources: ["*"]
```

- An unauthenticated request gets `401` with
  `WWW-Authenticate: Bearer resource_metadata="https://fons.example.com/.well-known/oauth-protected-resource/mcp"`.
- That metadata names `issuer` as the authorization server; the client signs the person in
  there and comes back with a bearer token.
- fons accepts a JWT access token whose `iss` is the issuer and whose `aud` is the
  audience, checked against the issuer's published keys.

Your provider must issue **JWT** access tokens for that audience (Auth0 API identifier,
Okta authorization server audience, Keycloak audience mapper, Entra ID app ID URI), and
should let MCP clients register themselves (dynamic client registration or client ID
metadata documents), or you register the client by hand. Serve fons over HTTPS: behind
Cloudflare Tunnel without Access, Caddy, or nginx.

## Troubleshooting

`fons mcp --http` logs every refused request to stderr with the reason (`expired`,
`not issued for this server`, `not listed in server.yaml users`, ...). The agent only sees
"sign-in required" or "no access to this fons server".

```bash
fons log --surface mcp-http --refused
curl -s https://fons.example.com/healthz     # "ok" without sign-in, for monitoring
```
