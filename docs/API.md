# Tailgate daemon API

The daemon listens on a Unix domain socket:

```
~/Library/Application Support/de.343max.tailgate/daemon.sock
```

- Directory `0700`, socket `0600`.
- The daemon checks the peer UID with `LOCAL_PEERCRED` and rejects other users.
- HTTP/1.1, JSON. No TCP listener.
- `protocol` is `1`; clients must reject a mismatch.

## Errors

Non-2xx responses are `{"error":"..."}`. Common codes:

- `400` invalid input / key format
- `404` unknown host or session
- `409` name already running / conflicting tailnet
- `500` daemon/Keychain failure

## Health

`GET /v1/health`

```json
{"version":"dev","protocol":1,"pid":123,"owner":"app","startedAt":"..."}
```

## Status

`GET /v1/status`

```json
{
  "version": "dev",
  "protocol": 1,
  "pid": 123,
  "owner": "app",
  "startedAt": "...",
  "tailnet": {
    "controlURL": "https://controlplane.tailscale.com",
    "provider": "tailscale",
    "name": "343max.github",
    "stableID": "",
    "magicDNSSuffix": "ainu-major.ts.net",
    "magicDNSEnabled": true,
    "userID": 20530632693651689,
    "userLogin": "343max@github",
    "userDisplayName": "Max von Webel",
    "userAvatarURL": "https://...",
    "keyMasked": "tskey-auth-...",
    "verifiedAt": "...",
    "lastError": ""
  },
  "keyPresent": true,
  "keyMasked": "tskey-auth-...",
  "keyError": "",
  "hosts": [
    {
      "host": {
        "name": "karaoke-app",
        "upstream": "5173",
        "access": {"mode": "me", "users": []},
        "httpRedirect": true,
        "upstreamInsecure": false,
        "desiredRunning": true,
        "lastPhase": "running",
        "lastError": "",
        "createdAt": "..."
      },
      "status": {
        "name": "karaoke-app",
        "phase": "running",
        "url": "https://karaoke-app.ainu-major.ts.net/",
        "domain": "karaoke-app.ainu-major.ts.net",
        "ips": ["100.64.0.42"],
        "access": {"mode": "me"},
        "desiredRunning": true,
        "ephemeral": false,
        "error": "",
        "startedAt": "...",
        "certExpiry": "...",
        "certCached": true
      }
    }
  ],
  "sessions": [],
  "warnings": []
}
```

Phases: `stopped`, `queued`, `starting`, `registering`, `certifying`, `running`, `stopping`, `error`.

## Tailnet and key

- `GET /v1/tailnet` → `{tailnet, keyPresent, keyMasked, keyError}`
- `PUT /v1/tailnet` body `{authKey, controlURL}` → same shape. The daemon validates key shape only, stores it in Keychain, and marks the profile pending. The first host/session registration verifies it.
- `DELETE /v1/tailnet/key` → removes the Keychain item, keeps the profile/URLs and running hosts, blocks new registrations.

## Hosts

- `GET /v1/hosts` → `{hosts:[{host,status}]}`
- `POST /v1/hosts` body:
  ```json
  {"name":"karaoke-app","upstream":"5173","access":{"mode":"me","users":[]},
   "httpRedirect":true,"upstreamInsecure":false,"start":false}
  ```
  Saved hosts are added stopped unless `start` is true.
- `DELETE /v1/hosts/{name}?forget=true` — stop and remove config; `forget` also deletes the local identity dir.
- `POST /v1/hosts/{name}/forget-identity` — delete the local identity dir, keep config.
- `POST /v1/hosts/{name}/start?wait=true` — set desired running; `wait` blocks until running/error.
- `POST /v1/hosts/{name}/stop` — set desired stopped.
- `POST /v1/hosts/{name}/restart`
- `POST /v1/hosts/{name}/access` body `{"mode":"users","users":["max@example.com"]}` — hot-apply.
- `POST /v1/hosts/start-all`, `POST /v1/hosts/stop-all` — stop-all clears desired state.
- `GET /v1/hosts/{name}/logs?tail=200` → `{lines:[...]}`; `follow=true` switches to SSE `data: {"line":"..."}`.

## CLI sessions

- `POST /v1/sessions` body like a host (`name`, `upstream`, `access`, `httpRedirect`, `upstreamInsecure`); `wait=true` blocks until running.
  Response: `{id, session}`.
- `GET /v1/sessions` → `{sessions:[...]}`
- `GET /v1/sessions/{id}/watch` — SSE heartbeat; disconnecting stops the session.
- `DELETE /v1/sessions/{id}` — stop.

Sessions are never persisted. Their node identity is cached under `nodes/<name>`; a later saved host or session with the same name reuses it.

## Events and shutdown

- `GET /v1/events` — SSE lifecycle events:
  ```json
  {"type":"host_started","name":"karaoke-app","phase":"running","status":{...},"at":"..."}
  ```
  Types include `status`, `host_started`, `host_stopped`, `host_removed`, `host_access_changed`, `host_identity_forgotten`, `session_started`, `session_stopped`, `tailnet_updated`, `error`.
- `POST /v1/shutdown` — stop all runtimes and exit (used by the app on quit).
