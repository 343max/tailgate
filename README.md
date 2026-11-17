# tailgate

A personal ngrok for your own [headscale](https://headscale.net/) tailnet. `tailgate` publishes a local `host:port` as browser-trusted HTTPS on your tailnet, entirely in userspace — nothing is bound on the host's public interfaces, and no traffic leaves the tailnet.

It uses [`tailscale.com/tsnet`](https://pkg.go.dev/tailscale.com/tsnet) to run an ephemeral node, lets headscale's control plane mint a real Let's Encrypt certificate for the node's MagicDNS name, and reverse-proxies inbound HTTPS to your local app.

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

The preauth key **must be ephemeral**. tailgate keeps no node identity (an
in-memory store), so a non-ephemeral key leaves a node behind on every run and
the second run of the same name then gets `<name>-1` and fails. Check
`headscale preauthkeys list` — the `Ephemeral` column must read `true`:

```sh
headscale preauthkeys create --user you --ephemeral --reusable --expiration 1y
# add --tags tag:apps if you plan to run tagged nodes
```

## Quick start

```sh
# 1. mint the key (once)
headscale preauthkeys create --user you --ephemeral --reusable --expiration 100y

# 2. hand it to tailgate via a file so it never shows in argv
echo hskey-... > ~/.config/tailgate/authkey
export TAILGATE_AUTHKEY_FILE="$HOME/.config/tailgate/authkey"

# 3. publish your app
tailgate --name myapp 8080
```

Open `https://myapp.ts.43v.de/` from any device on the tailnet.

Build it from this repo with `go build ./...` (or `go install .`).

## Storing the preauth key

The node is ephemeral (there is no persisted identity), so the key is read on
every run. Whatever source you pick, the entry must hold an **ephemeral** key —
it is a standing credential that mints disposable nodes. Pick a source that
fits how you start `tailgate`:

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

5. **Because nodes are ephemeral, the key is read on every run** (there is no
   persisted node identity, by design) — so unattended setups need an unlock
   path that does not require a human (login keychain, or a `0600` file), and
   interactive ones can afford a Touch ID prompt.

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
| `--tag` | — | advertise an ACL tag (repeatable; key must carry it) |
| `--http-redirect` | true | also listen on `:80` and 301 to https |
| `--health-addr` | `127.0.0.1:8099` | loopback health listen address |
| `--upstream-insecure` | false | skip TLS verification for an `https://` upstream |
| `-q`, `--quiet` | false | print only the final URL |
| `-v`, `--verbose` | false | verbose tsnet logs |

Environment names: `TAILGATE_NAME`, `TAILGATE_CONTROL`, `TAILGATE_AUTHKEY` (fallback `TS_AUTHKEY`), `TAILGATE_AUTHKEY_FILE`, `TAILGATE_AUTHKEY_COMMAND`, `TAILGATE_STATE_DIR`, `TAILGATE_ALLOW`, `TAILGATE_PUBLIC`, `TAILGATE_TAG`, `TAILGATE_HTTP_REDIRECT`, `TAILGATE_HEALTH_ADDR`, `TAILGATE_UPSTREAM_INSECURE`, `TAILGATE_QUIET`, `TAILGATE_VERBOSE`.

Config file keys (repeated keys accumulate for lists): `control`, `state_dir`, `authkey_command`, `allow`, `tag`.

The upstream argument is a port (`8080`), `host:port` (`127.0.0.1:8080`), or an `http(s)://` URL.

## State dir and the cert cache

The cert cache lives at `<state-dir>/<name>/certs/<name>.<base>.crt`. First issuance takes ~26–44 s (Let's Encrypt, via headscale's DNS-01); every later run serves the same cert from disk in well under a second. **Keep it** — Let's Encrypt allows only 5 duplicate certificates per name per week, so deleting the cache repeatedly will hit the rate limit.

## Identity gate

By default the gate is **closed to everyone but the node's owner**. `--allow` widens it additively (it never narrows), and `--public` opens it to everyone the tailnet ACL already admits.

The gate injects these headers upstream (inbound copies are always stripped first so callers can't spoof them):

- `Tailscale-User-Login`
- `Tailscale-User-Name`
- `Tailscale-User-Profile-Pic`
- `Tailscale-Node-Tags`

**Tagged-node caveat:** tags come from the **preauth key**, and a key's tags are applied to *every* node that registers with it — `--tag` is only a request the key must permit, so a tagged key tags the node even without `--tag`. A tagged node belongs to the synthetic `tagged-devices` user, so with the default gate it admits *nobody*. Pass `--allow <login>` or `--public` on tagged runs.

## Docker

`docker-compose.example.yaml` (in this repo) runs a worked example: an `app` service and a `tailgate` service on one bridge network, with the app reachable only from the tailgate container. There are deliberately **no `ports:`/`expose:`/`cap_add:`/`devices:`** and no `privileged:`/`network_mode:` — tailgate needs only ordinary bridge networking plus outbound UDP (WireGuard) and TCP 443 (control plane); inbound traffic arrives on the tailnet through tsnet's userspace stack.

The preauth key is provided via compose `secrets:` (a file mounted at `/run/secrets/ts_authkey`, referenced by `TAILGATE_AUTHKEY_FILE`), never as a literal env value or argv. The cert cache lives on a named volume (`tailgate-certs` → `/var/lib/tailgate`) so a recreate reuses the cached Let's Encrypt cert instead of burning a new ACME issuance; node identity stays throwaway (ephemeral key). The container healthcheck is the binary checking itself: `["CMD", "/tailgate", "healthcheck"]`. `TAILGATE_NAME` and the image `VERSION` come from the environment (or a `.env` file).

The image is distroless (`gcr.io/distroless/static-debian12:nonroot`), runs as the non-root user `65532`, is ~23 MB, and needs no privileges — no `NET_ADMIN`, no `/dev/net/tun`, no capabilities.

## Doctor and selfcheck

### `tailgate doctor [--name N]`

A preflight that checks, in order: the control server, the auth key, the state dir and cert cache, the health addr, and (with `--name`) a real one-shot ephemeral registration, ACL sanity, and a reaping check (the node must disappear on logout). It exits 0 unless something failed (warnings are fine).

```
$ tailgate doctor --name ta-core
ok   control       https://headscale.343max.de/health -> HTTP 200 in 95ms
ok   auth key      TS_AUTHKEY (env): hskey-auth… (len=88, hskey)
ok   state dir     /Users/max/Library/Application Support/tailgate: exists and writable
ok   state dir     cert cache ta-core.ts.43v.de: valid until 2027-02-15T18:08:15Z
ok   health addr   127.0.0.1:8099: free
ok   name          registered as ta-core.ts.43v.de
ok   ip            tailnet IPs: 100.64.0.41, fd7a:115c:a1e0::29
ok   tags          none (untagged)
ok   cert domains  ta-core.ts.43v.de
ok   acl           reachability from other devices depends on your tailnet ACL
ok   reaping       ephemeral node ta-core disappears on logout

summary: ok
```

The registration step never prints the key and never fetches a certificate (that would spend a Let's Encrypt slot); `CertDomains` being non-empty is enough. The reaping step closes the node and re-registers the same name to prove the control plane released it — a `FAIL reaping` (the name came back as `<name>-1`) means the preauth key is not ephemeral.

### `tailgate selfcheck --name N`

An end-to-end proof that needs no second device: it starts the tunnel exactly as `serve` would (same node, same cached cert for `N`) behind a built-in handler wrapped in the **real identity gate**, then starts a second ephemeral node named `N-cli` on the *same key* (so it stands in for a second device) and fetches `https://<N>.<base>/` through it. Only the server node needs a cert; the client node needs none.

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
| Node comes up as `<name>-1` | A stale node still holds the name — an unclean kill, or a non-ephemeral preauth key (nodes then stay registered after exit) | `headscale preauthkeys list` → `Ephemeral` must be `true`; `headscale nodes list`, then `headscale nodes delete -i <id>` |
| Registration fails: tags "invalid or not permitted" | The preauth key doesn't carry the requested tags | Recreate the key with `headscale preauthkeys create --tags tag:apps ...` |
| `403` from the gate | Caller isn't the owner (or a tagged node has no `--allow`/`--public`) | Add `--allow <login>` / `--allow tag:...` / `--public` |
| First run: `acme: order ... status: invalid`, then success | Known first-issuance flake (tls-alpn-01 probe); `tailgate` retries once | Nothing — it self-heals |
| `rate limited` during cert warm | Let's Encrypt 5-duplicate-certs/week limit | Stop deleting the cert cache; wait for the window |
| `502` from the upstream | The local app isn't listening on the upstream address | Check the upstream is up on `127.0.0.1:<port>` |
| Tailnet devices can't reach it | ACL denies them (gate is a second, separate layer) | Fix the headscale ACL; `--public` only opens the gate, not the ACL |
| curl falls back to HTTP/1.1 | HTTP/2 is negotiated with clients that offer h2; curl may not offer it by default | Use `curl --http2`; the server speaks both |
| Upstream hop is HTTP/1.1 | The app itself listens HTTP/1.1 on its port | Fine — only the tailnet hop is h2; the proxy talks to the app over HTTP/1.1 |
| No HTTP/3 | tsnet serves HTTP/2 only | HTTP/3 is not available; use h2 |

## Limitations

- HTTP(S) upstreams only — no raw TCP.
- The node is ephemeral per run: identity, state and any non-cert data are thrown away on exit.
- Tailnet-only reachability: no Funnel and no public-internet exposure.

## Migrating from ts-serve

`tailgate` supersedes the old `ts-serve` script: it needs no Docker, no
`/dev/net/tun` and no `host.docker.internal` hop, and runs natively on macOS. The
node is always ephemeral (the Let's Encrypt cert persists in `--state-dir`, not
the node identity), and the identity gate plus `doctor`/`selfcheck` replace
ts-serve's container bookkeeping.

| ts-serve | tailgate |
| --- | --- |
| `ts-serve NAME PORT` | `tailgate --name NAME PORT` |
| `ts-serve NAME PORT -- CMD` | `tailgate --name NAME PORT -- CMD` |
| `ts-serve -d NAME PORT` | run it under launchd/systemd or a terminal multiplexer (no `--detach`) |
| `ts-serve -e NAME PORT` | always ephemeral now; the cert cache in `--state-dir` is what persists |
| `ts-serve -u host:port` | pass it as the upstream argument (`host:port`, `http://host:port`) |
| `ts-serve list/status/url` | `tailgate doctor --name NAME` |
| `ts-serve stop/down` | `Ctrl+C`; a hard kill is reaped by headscale's GC |
| key from Strongbox | `tailgate --authkey-command '<one-liner>'` (never put the key in argv) |
| `TS_AUTHKEY` / `HEADSCALE_URL` | `TAILGATE_AUTHKEY` / `TAILGATE_CONTROL` |

The one thing ts-serve did that tailgate does not: it could expose a port
already bound on the Docker host from inside a container. `tailgate` publishes
local HTTP(S) upstreams only.
