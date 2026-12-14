# Configuration reference

Values can come from config files, but **environment variables override every
other source** — so a container deployment can be driven purely by env vars with
no config file at all.

## Environment-variable naming

Config keys are dotted (e.g. `ui.auth.basicAuth.username`). The environment
variable for a key is the key upper-cased, with `.` (and `-`) replaced by `_`:

```text
ui.auth.basicAuth.username   →   UI_AUTH_BASICAUTH_USERNAME
config.data.path             →   CONFIG_DATA_PATH
```

camelCase segments are **not** split on case — `basicAuth` becomes `BASICAUTH`,
not `BASIC_AUTH`. Every env var in the tables below was derived from this rule
and cross-checked against the key strings in `internal/di/config/`.

A variable that is set but empty (or only whitespace) counts as not set, so the
next source — a config file or the default — applies.

Values are read strictly: a duration needs a unit (`30s`, not `30`), a boolean
is one of `true/false`, `yes/no`, `on/off`, `1/0`, and a number must be a whole
number where an integer is expected. A value that does not parse is logged as a
warning and the setting falls back to its default.

## Config files

`CONFIG_FILES` lists the config files to read, comma-separated:

```bash
CONFIG_FILES=/etc/elara/config.yaml,/etc/elara/secrets.yaml ./elara
```

Files are merged in order (later files win) and every file must exist. The format
follows the extension: `.yaml`, `.yml` or no extension is YAML, `.json` is JSON.
Each entry is a file path; a directory is not accepted.

### Config file for local installs

When you run the `elara` binary directly (rather than the container image),
it auto-loads `~/.elara/config.yaml` if that file exists — no `CONFIG_FILES`
needed. This is skipped entirely if you set `CONFIG_FILES` yourself, and it
never applies inside the container image, which always configures itself
through environment variables.

```yaml
# ~/.elara/config.yaml
ui:
  auth:
    enabled: true
    type: basic-auth          # one of: basic-auth | oidc | none
    basicAuth:
      username: admin@example.com   # must be email-shaped
      password: change-me
```

Both `enabled: true` and a recognized `type` are required: with `enabled`
omitted auth stays off entirely, and an unrecognized `type` now fails startup
rather than silently falling back to no-auth.

Environment variables still override anything set here.

## Server & data

| Env Var | Config Key | Default | Description |
|---|---|---|---|
| `UI_SERVER_PORT` | `ui.server.port` | `8080` | Port for the HTTP/2 server that serves the Web UI, the ConnectRPC API, and (when enabled) `/metrics`. |
| `UI_SERVER_READTIMEOUT` | `ui.server.readTimeout` | `1s` | Max duration for reading a whole request, body included. Accepts Go durations (`5s`, `250ms`); `0` means the default, a negative value means no timeout. |
| `UI_SERVER_WRITETIMEOUT` | `ui.server.writeTimeout` | `24h` | Max duration for writing a response. Defaults to 24h because server-streaming RPCs (`WatchClients`, `WatchClient`) are hosted on this port and must not be cut off mid-stream. Lower it only if you do not use watch streams. |
| `CLIENT_ETCD_PORT` | `client.etcd.port` | `2379` | Port for the etcd-compatible gRPC API consumed by `etcdctl` and typed clients. |
| `CLIENT_ETCD_ADVERTISE_URLS` | `client.etcd.advertise_urls` | `http://<hostname>:<port>` | Comma-separated client URLs the etcd API advertises in `MemberList`. A `clientv3` with endpoint auto-sync (`AutoSyncInterval`) replaces its endpoints with them, so they must be how clients reach the server — a Service DNS name or load balancer address, not the pod's own name. Each must be an absolute `http://` or `https://` URL; anything else fails at startup. The Helm chart sets the Service's in-cluster DNS name unless `config.client.etcd.advertiseUrls` is given. |
| `CONFIG_DATA_PATH` | `config.data.path` | `~/.elara/data` (bare binary) / `/var/lib/elara` (container image) | Directory holding the single bbolt state file (`elara.db`). Only one instance may run against it at a time (exclusive file lock). |
| `SERVICE_NAME` | `service.name` | `elara` | Service identity embedded in Prometheus / OTLP resource labels. |
| `SERVICE_VERSION` | `service.version` | _(empty — falls back to the build-stamped version, see `elara version`)_ | Service version embedded in Prometheus / OTLP resource labels. |

## Observability

| Env Var | Config Key | Default | Description |
|---|---|---|---|
| `METRICS_ENABLED` | `metrics.enabled` | `false` | When `true`, the HTTP server serves Prometheus-format metrics at `/metrics` (scrapeable by Prometheus / a `ServiceMonitor`). |
| `TRACING_ENABLED` | `tracing.enabled` | `false` | When `true`, Elara creates spans for HTTP requests and gRPC RPCs and pushes them via OTLP. Requires `TRACING_OTLP_ENDPOINT`. |
| `TRACING_OTLP_ENDPOINT` | `tracing.otlp.endpoint` | _(empty)_ | OTLP/HTTP collector endpoint (OTel Collector, Tempo, or Jaeger OTLP gateway): a base URL such as `http://otel-collector:4318` (`https://` uses TLS), or a bare `host:port`, which means plain HTTP. `/v1/traces` is appended. Required when tracing is enabled; validated at startup. |
| `LOG_LEVEL` | `log.level` | `info` | Structured-log verbosity: `debug` \| `info` \| `warn` \| `error`. |
| `LOG_FORMAT` | `log.format` | `json` | Log output format: `json` \| `text`. |
| `LOG_NOSOURCE` | `log.noSource` | `false` | When `true`, omit source file/line from log records. |

See [Concepts → Clients & Observability](../concepts/clients-observability.md)
for what the connected-clients monitor tracks separately from these metrics.

## Authentication

The variables below are listed for completeness. Auth setup — basic-auth vs OIDC,
the bootstrap superadmin flow, and session behavior — is covered in depth in
[Auth & Access](../auth/index.md). Do not enable auth from this table
alone; read that section first.

| Env Var | Config Key | Default | Description |
|---|---|---|---|
| `UI_AUTH_ENABLED` | `ui.auth.enabled` | `false` | Master switch for UI/API authentication. When `false`, auth type is forced to `none` and permission checks are skipped. |
| `UI_AUTH_TYPE` | `ui.auth.type` | `none` | `basic-auth` \| `oidc` \| `none`. Empty is treated as `none` (Helm's chart always sets this variable, so an empty value is expected, not a mistake). Any other unrecognized value fails startup instead of silently falling back — fix the typo rather than relying on a fallback. |
| `UI_AUTH_BASICAUTH_USERNAME` | `ui.auth.basicAuth.username` | _(empty)_ | Initial superadmin username (required when type is `basic-auth`; **must be email-shaped** — Elara refuses to boot otherwise). |
| `UI_AUTH_BASICAUTH_PASSWORD` | `ui.auth.basicAuth.password` | _(empty)_ | Initial superadmin password (required when type is `basic-auth`). |
| `UI_AUTH_OIDC_ISSUERURL` | `ui.auth.oidc.issuerUrl` | _(empty)_ | OIDC issuer URL. |
| `UI_AUTH_OIDC_CLIENTID` | `ui.auth.oidc.clientId` | _(empty)_ | OIDC client ID. |
| `UI_AUTH_OIDC_CLIENTSECRET` | `ui.auth.oidc.clientSecret` | _(empty)_ | OIDC client secret. |
| `UI_AUTH_OIDC_REDIRECTURL` | `ui.auth.oidc.redirectUrl` | _(empty)_ | OIDC callback/redirect URL. |
| `UI_AUTH_OIDC_SCOPES` | `ui.auth.oidc.scopes` | `openid,email,profile` | OIDC scopes (comma-separated). |
| `UI_AUTH_OIDC_ADMINEMAIL` | `ui.auth.oidc.adminEmail` | _(empty)_ | Email that bootstraps the first superadmin on OIDC (required when type is `oidc`). |
| `UI_AUTH_SESSION_SECURECOOKIE` | `ui.auth.session.secureCookie` | `false` | Marks the session cookie `Secure`. Set to `true` only when served over HTTPS — browsers drop `Secure` cookies on plain HTTP. |
| `HTTP_CORS_ALLOWED_ORIGINS` | `http.cors.allowed_origins` | _(empty)_ | Comma-separated origins (`https://ui.example.com`), besides Elara's own, whose pages may make state-changing requests with a user's session cookie. Each must be an absolute `http://` or `https://` origin without a path; anything else fails at startup. |

### Origin check on state-changing requests

Every request on the HTTP port that is not `GET`, `HEAD` or `OPTIONS` and
carries the `elara_session` cookie must come from an allowed origin, or it is
refused with `403`. Allowed are Elara's own origin — the request's host and
scheme, taken from `X-Forwarded-Host` / `X-Forwarded-Proto` when the ingress
sets them — and every entry of `http.cors.allowed_origins`.

The browser's `Origin` header is compared; when it is absent, the origin of the
`Referer` header is used instead. A request with neither header is allowed:
browsers always send `Origin` on cross-origin `POST`s, so such a request comes
from a non-browser client, which another site cannot drive. Requests without
the session cookie, such as the `elara` CLI sending `Authorization: Bearer`,
are not checked.

The Vite dev server (`npm run dev` on port 3000) proxies to Elara with the
browser's `Host` header kept, so its requests count as same-origin and need no
allow-list entry. A proxy that rewrites `Host` must either forward the original
in `X-Forwarded-Host` or list its public origin here.

## Client / etcd API

| Env Var | Config Key | Default | Description |
|---|---|---|---|
| `CLIENT_AUTH_ENABLED` | `client.auth.enabled` | `false` | Requires token authentication on the etcd-compatible gRPC API. See [Client Auth (etcd)](../auth/client-auth.md). |
| `CLIENT_AUTH_STREAM_RECHECK_INTERVAL` | `client.auth.stream_recheck_interval` | `5s` | How often an open `Watch`, `LeaseKeepAlive` or `Snapshot` stream authenticates its token or PAT again. A stream whose credential was revoked or expired, or whose PAT owner was deactivated, ends within this interval with `etcdserver: invalid auth token`. Values `<= 0` fall back to the default. |
| `CLIENT_HISTORY_MAX_RECORDS` | `client.history.max_records` | `1000` | Max connected-client history records retained. Values `<= 0` fall back to the default. |
| `CLIENT_HISTORY_MAX_AGE` | `client.history.max_age` | `720h` (30 days) | Max age of retained client-history records. Values `<= 0` fall back to the default. |
| `CLIENT_RECENT_EVENTS_CAPACITY` | `client.recent_events.capacity` | `100` | Ring-buffer capacity for recent client events. Values `<= 0` fall back to the default. |

## History retention

Revision history backs etcd point-in-time reads, watch-from-revision and the
Web UI config history. It is bounded by server configuration only; the etcd
`Compact` RPC never discards anything. See
[Namespaces & configs](../concepts/namespaces-configs.md).

Downgrading below the release that introduced revision history is detected:
when a newer release starts on a database an older one has written to, it
repairs the revision history from the current state and compacts it at the
current revision, logging a warning. History from before that point is gone —
reads and watches below it fail with `ErrCompacted`.

| Env Var | Config Key | Default | Description |
|---|---|---|---|
| `HISTORY_RETAINREVISIONS` | `history.retainRevisions` | `0` (keep everything) | Keep only the newest N revisions, like etcd's `--auto-compaction-mode=revision`. Reads and watches below `current − N` fail with `ErrCompacted`, and the Web UI history lists the versions inside the window plus, for a key last changed before it, the version it held at the window's start — the one reads at the compaction revision return. Negative values are treated as `0`. |
| `HISTORY_PRUNE_INTERVAL` | `history.prune.interval` | `5m` | How often the retention window is applied. Values `<= 0` fall back to the default. |
| `HISTORY_PRUNE_BATCH` | `history.prune.batch` | `1000` | Changes discarded per write transaction, so pruning a large backlog never holds the single database writer for long. Values `<= 0` fall back to the default. |

## Session and auth event retention

Sessions stay in the database after they expire or are revoked, so the session
list can still show them, and every login, refresh, revocation and PAT use
appends an event to an audit log. A background worker deletes what has aged
out: sessions that ended — expired or were revoked — longer ago than
`auth.retention.sessions`, and session and PAT events older than
`auth.retention.events`. Deleting writes no event of its own. PATs themselves
are not deleted. See [Sessions & tokens](../auth/sessions-tokens.md).

Durations use Go syntax (`720h`, not `30d`); a value that does not parse is
ignored and the default applies.

| Env Var | Config Key | Default | Description |
|---|---|---|---|
| `AUTH_RETENTION_SESSIONS` | `auth.retention.sessions` | `720h` (30 days) | How long a session is kept after it expired or was revoked. `0` keeps ended sessions forever; negative values are treated as `0`. |
| `AUTH_RETENTION_EVENTS` | `auth.retention.events` | `2160h` (90 days) | How long session and PAT events are kept. `0` keeps them forever; negative values are treated as `0`. |
| `AUTH_RETENTION_INTERVAL` | `auth.retention.interval` | `1h` | How often the retention is applied. Values `<= 0` fall back to the default. |
| `AUTH_RETENTION_BATCH` | `auth.retention.batch` | `1000` | Rows examined per write transaction, so purging a large backlog never holds the single database writer for long. Values `<= 0` fall back to the default. |

## Watch

| Env Var | Config Key | Default | Description |
|---|---|---|---|
| `WATCH_PROGRESSNOTIFY_INTERVAL` | `watch.progressNotify.interval` | `10m` | How often a watch created with `progress_notify` is sent the current revision when no event reached it during the last interval — etcd's `--experimental-watch-progress-notify-interval`, same default. Values `<= 0` fall back to the default. |
| `WATCH_FRAGMENT_BYTES` | `watch.fragment.bytes` | `2097152` | Size in bytes at which a response to a watch created with `fragment` is split into fragment responses. etcd fragments at its `--max-request-bytes` plus 512 KiB of gRPC overhead allowance; the default matches etcd's default (1.5 MiB + 512 KiB). Set it to that sum if your clients were tuned against an etcd with a different `--max-request-bytes`. Values `<= 0` fall back to the default. |

## Demo mode

| Env Var | Config Key | Default | Description |
|---|---|---|---|
| `DEMO_MODE` | `demo.mode` | `false` | Seeds sample namespaces/configs/schemas on startup, injects simulated etcd clients into the monitor, and shows a first-run welcome modal. See the [Quickstart](../getting-started/quickstart.md) for the demo walkthrough. |

## Advanced / dangerous

| Env Var | Config Key | Default | Description |
|---|---|---|---|
| `DANGEROUSLY_SKIP_PERMISSIONS` | `dangerously.skip.permissions` | `false` | **Disables RBAC authorization entirely.** When `true`, every request (UI/ConnectRPC handlers and the etcd token interceptor) bypasses permission enforcement — any authenticated caller gets full access. Never enable this in production; it exists only for local debugging. |

!!! warning "`DANGEROUSLY_SKIP_PERMISSIONS`"
    This flag turns off all authorization checks. It does not weaken permissions
    — it removes them. Leave it unset (`false`) in any shared or production
    environment.

    It cannot be combined with `UI_AUTH_ENABLED=true` or `CLIENT_AUTH_ENABLED=true`
    — Elara refuses to start rather than silently running with a login screen
    (or a Tokens UI) that looks like it enforces access when it doesn't. Use it
    only for a fully open instance with both of those left `false`.
