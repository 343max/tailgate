# Tailgate

A macOS menu-bar app and CLI that publish local HTTP(S) upstreams as browser-trusted HTTPS on your Tailscale or headscale tailnet.

```
localhost:5173  ──▶  https://karaoke-app.ainu-major.ts.net/   (tailnet only)
```

Tailgate runs each host as its own userspace tsnet node. Nothing is bound on the host's public interfaces, and no traffic leaves the tailnet. One host maps one local upstream to one `https://<name>.<magic-dns-suffix>/` URL on `:443`.

## What you get

- **Menu bar app** with an optional dashboard window and a Dock icon while it is open.
- **Many hosts**, each started/stopped independently.
- **Saved hosts** that return to their last up/down state when the app restarts.
- **Ephemeral `tailgate serve` sessions** for ad-hoc runs. They disappear from the UI when stopped but keep their node identity cached.
- **One personal reusable auth key** in the macOS Keychain; nodes are owned by you, not `tagged-devices`.
- **CLI as a client** of the running app. It never starts its own daemon.
- **Explicit access control** per host: only you, listed tailnet users, or the whole tailnet as allowed by your ACL.
- **Notifications** for host/session lifecycle, daemon restarts, and key changes.

## Requirements

- macOS 27 or newer.
- Tailscale SaaS or a headscale control server.
- For Tailscale/headscale HTTPS certificates, the control plane must be able to issue certificates for the node's MagicDNS name. For headscale this means `dns.certificates.enabled` and a DNS-01 provider (see the headscale docs).
- One **personal, reusable, non-ephemeral, untagged** auth key.

## Build and install

```sh
make check          # gofmt + vet + Go tests
make app            # build Tailgate.app (Go helper + SwiftUI app)
make install-app    # copy to ~/Applications/Tailgate.app
make install-cli    # symlink ~/bin/tailgate -> the app's helper
```

`~/bin` must be on your `PATH`. The CLI is not a separate binary; it is the helper inside the app bundle. If you move the app, re-run `make install-cli` or the command shown in **Settings › Command-line tool**.

For Go-only development, `make build` produces `./tailgate`.

## First run

1. Open **Tailgate** from `~/Applications` (or `open ~/Applications/Tailgate.app`).
2. The menu bar icon appears. Open the dashboard or Settings.
3. Paste your auth key and, for headscale, the control server URL.
4. The app checks the key's **shape only** and says “Format looks fine — not verified yet.”
5. Add your first host (or run `tailgate serve`). The first successful node registration verifies the key and discovers your user, tailnet, and MagicDNS suffix.

### Creating the key

**Tailscale**

1. Open <https://login.tailscale.com/admin/settings/keys>.
2. Generate an auth key.
3. **Reusable: on** — one key for all Tailgate hosts.
4. **Ephemeral: off** — saved hosts must persist.
5. **Tags: none** — a tagged key creates `tagged-devices`, not a user-owned node.
6. Pre-approved: on if device approval is enabled.
7. Copy the `tskey-auth-…` value.

**Headscale**

```sh
# current headscale
headscale auth keys create <user>

# older headscale
headscale preauthkeys create --reusable --expiration 1y --user <user>
```

No `--tags`, not `--ephemeral`. Copy the `hskey-…` value and enter the headscale URL in Tailgate.

The app cannot read key metadata (reusable/ephemeral/tags) without an API token. Tags are detected on the first registration; a single-use key registers the first host and fails on the second. Use the checklist above.

## Hosts

A saved host is one tsnet node and one upstream:

- **Name** becomes the first label of the URL: `karaoke-app` → `https://karaoke-app.<magic-dns-suffix>/`.
- **Upstream** is a port (`5173`), `host:port`, or `http(s)://` URL.
- **Access** is required:
  - **Only me** (`--allow-me`) — only the node owner.
  - **Specific users** (`--allow-users a,b`) — owner plus those tailnet logins.
  - **Whole Tailnet** (`--allow-tailnet`) — anyone the tailnet ACL already admits. This does not open the public internet.
- Changing access hot-applies; no host restart.
- Start/Stop is persisted as the host's desired state. Quit stops everything but remembers the state; Stop All stops and clears it.
- Removing a host keeps its local node identity so re-adding the same name reattaches. “Forget local identity” deletes it after a warning; the control-plane node must then be deleted manually to free the name.

## CLI

The CLI only works while Tailgate.app is running.

```sh
tailgate serve --name karaoke-app --allow-me 5173
tailgate serve --name karaoke-app --allow-users max@example.com 5173 -- bun dev
tailgate hosts add karaoke-app 5173 --allow-me --start
tailgate hosts list
tailgate hosts start karaoke-app
tailgate hosts stop karaoke-app
tailgate hosts access karaoke-app --allow-users max@example.com
tailgate hosts url karaoke-app
tailgate hosts logs karaoke-app -f
tailgate status
```

- `serve` is the foreground, ephemeral mode. It prints the URL on stdout and a QR code on stderr (unless `--quiet`). With `-- <command>` it runs the command and keeps the tunnel alive until the command exits.
- `serve` refuses a name that is already running or owned by a saved host.
- `hosts add` adds a **stopped** host by default; `--start` starts it. The app's Add Host defaults to Add & Start.
- If the app is not running, every command prints an error and exits 1.
- There is no `--wait`, no `auth`, no `daemon` command, and no doctor/selfcheck.

## Key management

- **Replace key**: stores a new key (format checked) as pending. Running hosts keep running; the new key applies to the next node that registers.
- **Remove key**: deletes the Keychain item. Running hosts continue, the profile/URLs remain visible, and new registrations are blocked. `desiredRunning` is unchanged, so the next app launch will try and fail until you add a key again.
- There is no sign-out. Invalidate the key at Tailscale/headscale if you want to revoke it.
- One active tailnet at a time. A key from a different tailnet cannot be used while saved hosts or active sessions exist; remove/stop them first.
- No migration: the app ignores old `~/.config/tailgate`, old state directories, and old Keychain items.

## Daemon, state, and Keychain

- The app spawns `Tailgate.app/Contents/Helpers/tailgate daemon` as a child. The daemon exits when the app exits or crashes.
- App and daemon communicate over `~/Library/Application Support/de.343max.tailgate/daemon.sock`, a `0600` Unix socket with a peer-UID check. There is no TCP listener.
- `state.json` is written atomically at `0600`; node identities and cert caches live under `nodes/`.
- The auth key is stored as a generic password in the login Keychain:
  - service `de.343max.tailgate`
  - account `personal-authkey`
- Only the daemon reads/writes it. If the app moves or is re-signed, use the Keychain repair action to re-save the key with the current helper path.

## Notifications and login

- Notifications cover host started/stopped/error, CLI session started/ended, daemon restarted, and key removed/replaced.
- Permission is requested when the first host or session is created. Settings has an on/off toggle.
- Launch at login is off by default; enable it in Settings.

## Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| “Tailgate.app is not running” | The CLI needs the app's daemon | Open Tailgate.app and retry |
| “Format looks fine — not verified yet” | Shape passed; no node has registered yet | Add/start a host or run `tailgate serve` |
| “key is tagged” | The key carries ACL tags | Create a key with no tags |
| Second host fails, first worked | The key is single-use | Create a reusable key and replace it |
| Host fails after a while | The key may be ephemeral | Create a non-ephemeral key; saved hosts must persist |
| `<name>-1` or name mismatch | Another node already owns the name | Delete the stale node in Tailscale/headscale |
| “different tailnet” | The new key belongs to another tailnet | Remove saved hosts / stop sessions before switching |
| No URL yet | The first registration hasn't completed | Start the host and finish key verification |
| Keychain access prompt after moving the app | The Keychain ACL trusts the old helper path | Use the Keychain repair action |

## Limitations

- HTTP(S) upstreams only; no raw TCP/UDP.
- One upstream per host, on `:443` (plus optional `:80` redirect).
- One tailnet at a time.
- No Docker or standalone/headless mode. The CLI requires the app.
- No doctor/selfcheck, no sign-out, no multi-tailnet picker.
- Notarization/Homebrew distribution comes later; the personal build is signed with Developer ID.

## Development

```sh
make check
make build
make app
```

The Go engine lives in `internal/engine`, the daemon and Unix API in `internal/daemon`, the CLI in `internal/cli`, and the SwiftUI app in `app/`.
