# tailgate

A personal ngrok for your own [headscale](https://headscale.net/) tailnet. `tailgate` publishes a local `host:port` as browser-trusted HTTPS on your tailnet, entirely in userspace — nothing is bound on the host's public interfaces, and no traffic leaves the tailnet.

It uses [`tailscale.com/tsnet`](https://pkg.go.dev/tailscale.com/tsnet) to run a node in your tailnet, lets headscale's control plane mint a real Let's Encrypt certificate for the node's MagicDNS name, and reverse-proxies inbound HTTPS to your local app.

```
localhost:8080   ──▶   https://myapp.ts.43v.de/   (tailnet only)
```

Only HTTP(S) upstreams are supported; there is no raw TCP mode.

## Prerequisites

On the headscale side, node certificates need **headscale ≥ 0.30** and this DNS block (keys as in this repo's own setup):

```yaml
dns:
  magic_dns: true
  base_domain: ts.43v.de          # your tailnet's MagicDNS base
  certificates:
    enabled: true
    zone: 43v.de                  # the public DNS zone that holds the base domain
  challenge:
    provider:
      name: hetzner               # any provider headscale's ACME supports
      api_token_path: /etc/headscale/hetzner-dns-token
```

`certificates.zone` is the zone headscale writes the ACME DNS-01 challenge record into. It is the *public* zone (e.g. `43v.de`) that contains your MagicDNS base (`ts.43v.de`), which is not necessarily equal to `base_domain`.

### The node identity and the preauth key

By default tailgate keeps its node identity in `<state-dir>/<name>`: a run
re-attaches to the **same** node, so the MagicDNS name and the tailnet IP stay
stable across restarts. That matters because a peer's resolver caches the name: MagicDNS answers come
from the *client's* DNS proxy with `defaultTTL = 5 s` (and an NXDOMAIN carries an
SOA advertising `negativeTTL = 10 s`) — both hardcoded in tailscale
(`net/dns/resolver/tsdns.go`) and not settable from headscale or tailgate, which
never serve these records. A name that is deleted on exit and reappears as a
*new* node with a *new* IP makes the first request after a restart fail — either
`Could not resolve host` or a connection timeout to the previous run's dead IP. A stable identity also means a name can never
collide with itself, so the `<name>-1` rename cannot happen.

By default a node also requests the ACL tag **`tag:tailgate`**, and tags come
from the key: a key's tags are applied to every node registered with it, and
`--tag` is only a request the key must permit. So the key for the default setup
is **reusable, non-ephemeral and tagged**:

```sh
headscale preauthkeys create --user you --tags tag:tailgate --reusable --expiration 1y
```

A tagged node has no human owner (it belongs to the synthetic `tagged-devices`
user), so the owner check can never admit anyone — for tagged nodes the
**tailnet ACL is the policy**, and that is what the gate does by default (see
[Identity gate](#identity-gate)). `--tag tag:other` requests a different tag,
`--no-tag` requests none — which only works with a key that carries no tags —
and `--allow` narrows the policy back down.

`tailgate --ephemeral` is the opposite trade: the identity is thrown away on
exit (tsnet logs out, headscale deletes the node, nothing is left behind), the
next run registers a fresh node with a fresh IP, and the key must then be
**ephemeral** — otherwise headscale only *expires* the node on logout and its
record keeps the name, so the next run gets `<name>-1`:

```sh
headscale preauthkeys create --user you --ephemeral --reusable --expiration 1y
```

Use `--ephemeral` for one-shot, CI and stateless-container runs.

## Quick start

```sh
# 1. mint the key (once; --tags must match the requested tag, see above)
headscale preauthkeys create --user you --tags tag:tailgate --reusable --expiration 1y

# 2. hand it to tailgate via a file so it never shows in argv
echo hskey-... > ~/.config/tailgate/authkey
export TAILGATE_AUTHKEY_FILE="$HOME/.config/tailgate/authkey"

# 3. publish your app
tailgate --name myapp 8080
```

Open `https://myapp.ts.43v.de/` from any device on the tailnet. Once the
endpoint is up, tailgate also prints a QR code for that URL to stderr so you
can scan it from a phone; `--quiet` suppresses it and leaves stdout as the only
output (a single URL line, suitable as a readiness signal).

Build it from this repo with `go build ./...` (or `go install .`).

## Storing the preauth key

tailgate resolves the key on every run (it is only *used* when the node has to
register: the first run for a name, or after its identity was thrown away), so
pick a source that fits how you start it. The entry must match the mode — a
non-ephemeral key by default, an ephemeral one for `--ephemeral` — and it is a
standing credential that can register and revive nodes:

1. **`--authkey-command` with Strongbox** (what this machine uses):
   ```sh
   tailgate --name myapp --authkey-command 'strongbox-cli get --database 343max.de TS_AUTHKEY --field password' 8080
   ```
   Or once, in `~/.config/tailgate/config` (flags > env > file):
   ```
   control=https://headscale.343max.de
   authkey_command=strongbox-cli get --database 343max.de TS_AUTHKEY --field password
   ```
   Add `--unlock` to the command if the vault is normally locked — Strongbox
   then raises its own biometric/master-password prompt and `tailgate` blocks
   until it is answered. The secret never appears in argv, in the environment,
   or in `ps`; only the *command* does (and it is not a secret).

2. **`--authkey-command` with the macOS Keychain** — best fit for unattended
   runs (launchd), because the login keychain is unlocked at login:
   ```sh
   # one-time setup (paste the key at the prompt, it is not echoed)
   security add-generic-password -a "$USER" -s tailgate-authkey -w
   # then, unattended:
   tailgate --name myapp --authkey-command 'security find-generic-password -s tailgate-authkey -w' 8080
   ```
   The first read may raise "wants to access … in your keychain" — choose
   **Always Allow**, otherwise unattended runs fail.

3. **`--authkey-file` with `0600`** — simplest, plaintext at rest:
   ```sh
   install -m 0600 /dev/null ~/.config/tailgate/authkey   # then paste the key
   tailgate --name myapp --authkey-file ~/.config/tailgate/authkey 8080
   ```
   Fine if the disk is encrypted (FileVault) and the key is scoped; it is the
   form the Docker examples use (compose `secrets:` → `TAILGATE_AUTHKEY_FILE`).
   Mount it `0400`/root-owned in containers; a compose "secret" is a
   bind-mounted file, not encrypted at rest — only Docker Swarm secrets are.

4. **What not to do**: `TAILGATE_AUTHKEY`/`TS_AUTHKEY` in a shell profile or
   launchd plist, and `--authkey` on the command line — both land in `ps`,
   shell history, launchd plists and `docker inspect`.

5. **The key is resolved on every run**, even when the node only has to
   reconnect — so unattended setups need an unlock path that does not require a
   human (login keychain, or a `0600` file), and interactive ones can afford a
   Touch ID prompt.

6. **Scope and rotation**: mint the key with `--tags tag:apps` so it can only
   ever create app nodes (then restrict `tag:apps` in the ACL policy); use a
   bounded `--expiration` (e.g. `1y`, not `100y`) and recreate it when it
   expires; `headscale preauthkeys list` shows `Reusable`/`Ephemeral`/`Used`/
   `Expiration`; old keys can be expired with the CLI. `tailgate doctor`
   reports *which source* won and the masked key, and a failing command now
   prints its stderr line.

## Flags

Every flag has a `TAILGATE_*` environment equivalent, and precedence is **flags > env > config file** (`$XDG_CONFIG_HOME/tailgate/config`, falling back to `~/.config/tailgate/config`).

| Flag | Default | Meaning |
| --- | --- | --- |
| `--name` | (required for serve/selfcheck) | node name: lowercase `[a-z0-9-]`, ≤ 40 chars |
| `--control` | `https://headscale.343max.de` | headscale control server URL |
| `--authkey` | — | preauth key (literal) |
| `--authkey-file` | — | read the key from a file |
| `--authkey-command` | — | produce the key via `sh -c` (secret never in argv) |
| `--state-dir` | `$XDG_STATE_HOME/tailgate` | state dir holding the cert cache |
| `--allow` | — | allow a login or `tag:...` (repeatable; adds to the owner) |
| `--public` | false | allow every caller the tailnet ACL already admits |
| `--tag` | `tag:tailgate` | advertise an ACL tag (repeatable; the key must carry it) |
| `--no-tag` | false | request no tag at all (the key must then carry none; untagged nodes are owner-gated) |
| `--http-redirect` | true | also listen on `:80` and 301 to https |
| `--upstream-insecure` | false | skip TLS verification for an `https://` upstream |
| `--ephemeral` | false | throw the node identity away on exit (needs an ephemeral key); the default keeps one node per name, so the name and IP stay stable |
| `-q`, `--quiet` | false | print only the final URL (no progress output or QR code) |
| `-v`, `--verbose` | false | verbose tsnet logs |

Environment names: `TAILGATE_NAME`, `TAILGATE_CONTROL`, `TAILGATE_AUTHKEY` (fallback `TS_AUTHKEY`), `TAILGATE_AUTHKEY_FILE`, `TAILGATE_AUTHKEY_COMMAND`, `TAILGATE_STATE_DIR`, `TAILGATE_ALLOW`, `TAILGATE_PUBLIC`, `TAILGATE_TAG`, `TAILGATE_NO_TAG`, `TAILGATE_HTTP_REDIRECT`, `TAILGATE_UPSTREAM_INSECURE`, `TAILGATE_EPHEMERAL`, `TAILGATE_QUIET`, `TAILGATE_VERBOSE`.

Config file keys (repeated keys accumulate for lists): `control`, `state_dir`, `authkey_command`, `ephemeral` (`true`/`false`), `no_tag` (`true`/`false`), `allow`, `tag`.

The upstream argument is a port (`8080`), `host:port` (`127.0.0.1:8080`), or an `http(s)://` URL.

## State dir and the cert cache

`<state-dir>/<name>/` holds two things: the node identity tsnet persists (so a re-run re-attaches to the same node — see above) and the cert cache at `<state-dir>/<name>/certs/<name>.<base>.crt`. With `--ephemeral` only the cert cache is kept (the identity lives in memory).

## Identity gate

For an **untagged** node the gate is closed to everyone but the node's owner. `--allow` widens it additively, and `--public` opens it to everyone the tailnet ACL already admits.

For a **tagged** node — the default, `tag:tailgate` — there is no human owner
(the owner is the synthetic `tagged-devices` user), so the owner check could
never admit anybody. There the gate admits **every caller your tailnet ACL
already lets through**: the ACL is the policy, and `--allow <login|tag:…>`
narrows it further. Nothing is opened beyond what your ACL permits, and the
identity headers are still stripped and re-injected.

The gate injects these headers upstream (inbound copies are always stripped first so callers can't spoof them):

- `Tailscale-User-Login`
- `Tailscale-User-Name`
- `Tailscale-User-Profile-Pic`
- `Tailscale-Node-Tags`

**Tagged-node caveat:** tags come from the **preauth key**, and a key's tags are applied to *every* node that registers with it — `--tag` is only a request the key must permit. A tagged key therefore tags the node even with `--no-tag`, and tailgate says so at startup rather than pretending the node is untagged. Use a key without tags for untagged nodes.

## Docker

`docker-compose.example.yaml` (in this repo) runs a worked example: an `app` service and a `tailgate` service on one bridge network, with the app reachable only from the tailgate container. There are deliberately **no `ports:`/`expose:`/`cap_add:`/`devices:`** and no `privileged:`/`network_mode:` — tailgate needs only ordinary bridge networking plus outbound UDP (WireGuard) and TCP 443 (control plane); inbound traffic arrives on the tailnet through tsnet's userspace stack.

The preauth key is provided via compose `secrets:` (a file mounted at `/run/secrets/ts_authkey`, referenced by `TAILGATE_AUTHKEY_FILE`), never as a literal env value or argv. The state volume (`tailgate-certs` → `/var/lib/tailgate`) holds both the cert cache and the node identity, so a recreate reuses the cached Let's Encrypt cert instead of burning a new ACME issuance and re-attaches to the same node (same name, same IP) instead of registering a new one. For a genuinely throwaway container, set `TAILGATE_EPHEMERAL=true` and mount an ephemeral key instead. `TAILGATE_NAME` and the image `VERSION` come from the environment (or a `.env` file).

The image is distroless (`gcr.io/distroless/static-debian12:nonroot`), runs as the non-root user `65532`, is ~23 MB, and needs no privileges — no `NET_ADMIN`, no `/dev/net/tun`, no capabilities.

## Doctor and selfcheck

### `tailgate doctor [--name N]`

A preflight that checks, in order: the control server, the auth key, the state dir and cert cache, and (with `--name`) a real one-shot registration, ACL sanity, and an identity check (the node must come back as the *same* node after a restart in the default mode, and be gone in `--ephemeral` mode). It exits 0 unless something failed (warnings are fine).

```
$ tailgate doctor --name ta-core
ok   control       https://headscale.343max.de/health -> HTTP 200 in 95ms
ok   auth key      authkey_command (config file) (config): hskey-auth-9fad794cfeb9… (len=88, hskey)
ok   state dir     /Users/max/Library/Application Support/tailgate: exists and writable
ok   state dir     cert cache ta-core.ts.43v.de: valid until 2027-02-15T18:08:15Z
ok   mode          persistent: a re-run re-attaches to the same node, name and tailnet IP (state: …/tailgate/ta-core); needs a reusable NON-ephemeral preauth key
ok   name          registered as ta-core.ts.43v.de
ok   ip            tailnet IPs: 100.64.0.41, fd7a:115c:a1e0::29
ok   tags          tag:tailgate (requested with --tag)
ok   cert domains  ta-core.ts.43v.de
ok   acl           reachability from other devices depends on your tailnet ACL
ok   gate          node is tagged (tag:tailgate): every caller the tailnet ACL admits passes (ACL is the policy); narrow it with --allow <login|tag:…>
ok   identity      persistent as configured: same node (172) and same tailnet IP (100.64.0.147, …) after a restart — peers keep their MagicDNS cache and data path

summary: ok
```

The registration step never prints the key and never fetches a certificate (that would spend a Let's Encrypt slot); `CertDomains` being non-empty is enough. The identity step closes the node and re-registers the same name to prove what the mode promises: in the default mode the **same node ID and the same tailnet IP** must come back (that is what keeps a peer's 5 s resolver cache valid and makes the next request work immediately); with `--ephemeral` the node must instead be gone, so the next run gets the plain name back rather than `<name>-1`. A `FAIL identity` that shows a different node ID in the default mode usually means the state dir was deleted, or that the preauth key is ephemeral — headscale reaps ephemeral nodes after `node.ephemeral.inactivity_timeout`, so the stored identity dies with them. Key lines print the `hskey-auth-<id>` prefix, exactly as `headscale preauthkeys list` does, so the offending row is easy to find (nothing past the id is ever printed).

### `tailgate selfcheck --name N`

An end-to-end proof that needs no second device: it starts the tunnel exactly as `serve` would (same node, same cached cert for `N`) behind a built-in handler wrapped in the **real identity gate**, then starts a second node named `N-cli` on the *same key* (so it stands in for a second device) and fetches `https://<N>.<base>/` through it. The probe follows the configured mode, because the mode has to match the key: in the default mode it is one stable node of its own (state in `<state-dir>/N-cli`) that every `selfcheck` reuses, and with `--ephemeral` it is deleted on exit. Only the server node needs a cert; the client node needs none.

Because the client registers with the same preauth key, a **tagged** key makes the caller `tagged-devices` too — so on a tagged run, widen with `--allow tag:…` here (e.g. `selfcheck --name N --tag tag:apps --allow tag:apps`). `--allow <login>` is for *other, untagged* devices (a laptop, a CI box), which is the normal case when a tagged app node is reached from the rest of the tailnet.

It therefore proves the whole path in one command: registration, MagicDNS resolution, the tailnet data path, the certificate chain (real Let's Encrypt, verified against system roots), and the identity gate. A `403` here is a real policy failure — the gate refused the caller — not a tunnel failure; the transport facts are still printed as `ok:` so you can tell the two apart.

```
$ tailgate selfcheck --name ta-core
ok: https://ta-core.ts.43v.de/ -> HTTP 200
ok: body matches (54 bytes)
ok: protocol HTTP/2
ok: TLS 1.3
ok: chain verified, issuer CN=YE1 (O=Let's Encrypt)
PASS
```

Once the cert is cached this takes a few seconds (the two node registrations dominate); a fresh name would add a ~26–44 s issuance.

## Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| Node comes up as `<name>-1` | Another node already owns the name: a leftover from an earlier `--ephemeral` run, a second tailgate using the same `--name` from a different `--state-dir`, or (with `--ephemeral`) a non-ephemeral key, which only *expires* the node on logout so its record keeps the name | `headscale nodes list`, then `headscale nodes delete -i <id>`; for `--ephemeral` runs also check `headscale preauthkeys list` → `Ephemeral` must be `true` |
| First request right after a restart: `Could not resolve host` | With `--ephemeral` each run registers a *new* node with a *new* IP, and the client still has the old answer cached (MagicDNS A TTL 5 s, NXDOMAIN ≈10 s) | Retry after a second, or drop `--ephemeral` so the node and its IP persist |
| First request right after a restart times out, then works | The peer re-establishes its WireGuard path about a second after the node reconnects; the name and IP are already correct | Retry; nothing is misconfigured |
| Registration fails: tags "invalid or not permitted" | The key doesn't carry the tag being requested (tailgate asks for `tag:tailgate` unless `--tag`/`--no-tag` says otherwise) | Recreate the key with `headscale preauthkeys create --tags tag:tailgate --user you --reusable ...`, or pass `--tag` with a tag the key already has |
| `--no-tag` but the node still comes up tagged | The key carries tags, and a key's tags apply to every node it registers | Use a key without tags; tailgate warns about this at startup |
| `403` from the gate | Caller isn't the owner (or a tagged node has no `--allow`/`--public`) | Add `--allow <login>` / `--allow tag:...` / `--public` |
| First run: `acme: order ... status: invalid`, then success (often after ~1–2 min) | First issuance flake: headscale publishes the `_acme-challenge` TXT record and waits for every authoritative nameserver, but Let's Encrypt validates through its *recursive* resolvers, which can still have the record's absence cached — the order is then failed with no detail. (Not the tls-alpn-01 probe: tailscale only uses that for Funnel, and goes straight to dns-01 for a tailnet-only node.) `tailgate` retries the pair twice (3 s, then 12 s) | Nothing — it self-heals; `-v` shows the underlying acme error |
| `rate limited` during cert warm | Let's Encrypt 5-duplicate-certs/week limit | Stop deleting the cert cache; wait for the window |
| `502` from the upstream | The local app isn't listening on the upstream address | Check the upstream is up on `127.0.0.1:<port>` |
| Tailnet devices can't reach it | ACL denies them (gate is a second, separate layer) | Fix the headscale ACL; `--public` only opens the gate, not the ACL |
| curl falls back to HTTP/1.1 | HTTP/2 is negotiated with clients that offer h2; curl may not offer it by default | Use `curl --http2`; the server speaks both |
| Upstream hop is HTTP/1.1 | The app itself listens HTTP/1.1 on its port | Fine — only the tailnet hop is h2; the proxy talks to the app over HTTP/1.1 |
| No HTTP/3 | tsnet serves HTTP/2 only | HTTP/3 is not available; use h2 |

## Limitations

- HTTP(S) upstreams only — no raw TCP.
- The node identity persists per `--name` (one node, stable IP) unless you pass `--ephemeral`, which throws the identity away on exit.
- Tailnet-only reachability: no Funnel and no public-internet exposure.

## Migrating from ts-serve

`tailgate` supersedes the old `ts-serve` script: it needs no Docker, no
`/dev/net/tun` and no `host.docker.internal` hop, and runs natively on macOS. The
node identity and the Let's Encrypt cert both persist in `--state-dir` (use
`--ephemeral` for ts-serve's old throwaway behaviour), and the identity gate
plus `doctor`/`selfcheck` replace ts-serve's container bookkeeping.

| ts-serve | tailgate |
| --- | --- |
| `ts-serve NAME PORT` | `tailgate --name NAME PORT` |
| `ts-serve NAME PORT -- CMD` | `tailgate --name NAME PORT -- CMD` |
| `ts-serve -d NAME PORT` | run it under launchd/systemd or a terminal multiplexer (no `--detach`) |
| `ts-serve -e NAME PORT` | `tailgate --ephemeral --name NAME PORT` (the default keeps the node instead) |
| `ts-serve -u host:port` | pass it as the upstream argument (`host:port`, `http://host:port`) |
| `ts-serve list/status/url` | `tailgate doctor --name NAME` |
| `ts-serve stop/down` | `Ctrl+C`; a hard kill is reaped by headscale's GC |
| key from Strongbox | `tailgate --authkey-command '<one-liner>'` (never put the key in argv) |
| `TS_AUTHKEY` / `HEADSCALE_URL` | `TAILGATE_AUTHKEY` / `TAILGATE_CONTROL` |

The one thing ts-serve did that tailgate does not: it could expose a port
already bound on the Docker host from inside a container. `tailgate` publishes
local HTTP(S) upstreams only.
