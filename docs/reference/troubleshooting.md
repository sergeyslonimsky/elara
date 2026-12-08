# Troubleshooting & FAQ

## Startup

### `load container: open bbolt database: timeout`

Another process already holds the exclusive lock on the bbolt file at
`CONFIG_DATA_PATH` (default `~/.elara/data/elara.db` for a bare binary,
`/var/lib/elara/elara.db` in the container image). Elara waits up to 1 second
for the lock before giving up. This is by design: **only one Elara instance
may run against a given data file at a time** — see
[Kubernetes → `replicaCount`](../deployment/kubernetes.md#values-reference).

Fix: stop the other instance, or point `CONFIG_DATA_PATH` at a different
directory if you actually intend to run two independent instances.

### `basic-auth requires ui.auth.basicAuth.username to be set` / `...password to be set`

`UI_AUTH_TYPE=basic-auth` but `UI_AUTH_BASICAUTH_USERNAME` or
`UI_AUTH_BASICAUTH_PASSWORD` is empty. See
[Basic Auth Setup](../auth/basic.md#environment).

### `oidc requires ui.auth.oidc.adminEmail to be set`

`UI_AUTH_TYPE=oidc` but `UI_AUTH_OIDC_ADMINEMAIL` is empty — Elara needs it to
know who to bootstrap as the first superadmin. See
[OIDC Setup](../auth/oidc.md#environment).

### `ui.auth.type must be "oidc", "basic-auth", or "none" (or unset)`

`UI_AUTH_TYPE` carries a value outside that set — almost always a typo
(`basicAuth`, `basic_auth`, `OIDC` with different casing). Elara fails fast
rather than falling back to no-auth, because the silent fallback used to boot a
wide-open instance from a one-character mistake.

An **empty** `UI_AUTH_TYPE` is legal and means `none`: the Helm chart always
emits the variable, so blank is an expected state rather than a mistake.

### `dangerously.skip.permissions=true cannot be combined with ui.auth.enabled=true or client.auth.enabled=true`

`DANGEROUSLY_SKIP_PERMISSIONS` disables authorization entirely. Combined with a
real auth surface it produces a deployment that *looks* secured — a login
screen, a Tokens UI that appears to enforce scopes — while every permission
check is bypassed underneath.

Fix: pick one. For a deliberately open dev instance leave `UI_AUTH_ENABLED` and
`CLIENT_AUTH_ENABLED` at `false`; for anything else drop the flag. See
[Configuration → Advanced / dangerous](../deployment/configuration.md).

## Login and permissions

### "password change required" blocks every API call after basic-auth login

Expected on first login with the bootstrap admin credentials. Call
`ProfileService.ChangePassword` — see
[Basic Auth Setup → Required first step](../auth/basic.md#required-first-step-forced-password-change).
Only `ProfileService/{ChangePassword,Me,Logout}` and
`CapabilitiesService/GetCapabilities` work until you do.

### Logged in but the sidebar only shows Dashboard

Classic symptom of a fresh bbolt file where Casbin's superadmin wildcard
policy hasn't propagated into the in-memory enforcer yet — should self-resolve
after the first successful boot, since `main.go`'s startup sequence reloads
the policy right after bootstrap. If it persists across restarts, check that
`ui.auth.enabled` and the auth type match what you expect
(`GetCapabilities`/`GetAuthInfo` in the browser network tab will show what the
server thinks is configured) and that the logged-in identity is actually a
member of the superadmin group.

### Login works over HTTP but the session doesn't stick (redirects back to login)

`UI_AUTH_SESSION_SECURECOOKIE=true` marks the cookie `Secure`, and browsers
silently drop `Secure` cookies over plain HTTP (RFC 6265). Set it `false` for
local/plain-HTTP setups, `true` only behind TLS. See
[Auth & Access → `secureCookie` warning](../auth/index.md#configuration-keys).

### An OIDC user gets `PermissionDenied` / `identity not provisioned`

Elara does not JIT-provision OIDC users — only the configured
`adminEmail` bootstraps automatically. Every other user must be created in
Elara first, then linked on their first verified OIDC login. See
[OIDC Setup](../auth/oidc.md).

### A write over the etcd-compatible API is rejected with `InvalidArgument`

The value does not satisfy the JSON Schema attached to that namespace. Schema
validation runs on the etcd `Put` path exactly as it does on the Web
UI/ConnectRPC path, and the rejected write is not stored. Either fix the value
or detach the schema — see
[Schema Validation](../concepts/schema-validation.md) and
[etcd API compatibility → KV](../reference/etcd-compatibility.md#supported-rpcs).

Note that this applies to `json` and `yaml` configs; `other`-format content is
not schema-checked. A `Put` of opaque bytes (a distributed lock, a
leader-election payload) under a path no schema pattern matches is unaffected.

## Backup & Restore

### Online backup with `etcdctl snapshot save`

A running Elara serves `Maintenance/Snapshot` on the etcd port: a consistent
copy of the whole store, taken without stopping the service. With client
authentication on, it needs a
[superadmin-capable credential](etcd-compatibility.md#superadmin-capable-credentials) —
a personal access token of a superadmin whose scope does not narrow
namespaces. Service tokens are always refused.

```bash
etcdctl --endpoints=elara.example:2379 \
  --user=admin@example.com --password=elp_… \
  snapshot save /backup/elara-$(date +%F).snap
```

> **The snapshot is the whole database**, not just config: users and
> password hashes, groups and permission rules, sessions, token and PAT
> hashes, and audit events. Store it with the same care as the live data
> directory — restricted permissions, encrypted at rest.

### Restore

The file `etcdctl` saves is Elara's bbolt database followed by its 32-byte
sha256 checksum. It is **not** an etcd backend: `etcdutl snapshot restore`
and `etcdutl snapshot status` cannot read it. To restore, check the
checksum, drop it, and put the database in place while Elara is stopped:

```bash
snap=/backup/elara-2026-12-08.snap
size=$(( $(wc -c < "$snap") - 32 ))

# 1. the last 32 bytes must equal the sha256 of everything before them
[ "$(head -c "$size" "$snap" | sha256sum | cut -d' ' -f1)" = \
  "$(tail -c 32 "$snap" | od -An -tx1 | tr -d ' \n')" ] || echo "checksum mismatch"

# 2. stop elara, then:
head -c "$size" "$snap" > /var/lib/elara/elara.db
# 3. start elara
```

On macOS, use `shasum -a 256` in place of `sha256sum`.

### Offline backup

Copying the bbolt file works too, but only while the process is **stopped**:

```bash
# stop elara, then:
cp /var/lib/elara/elara.db /backup/elara-$(date +%F).db
# restart elara
```

Copying the file while Elara is running is unsafe — bbolt's on-disk format
requires a consistent snapshot, and a live file copy can capture a
torn/inconsistent write. Use `etcdctl snapshot save` for a live instance.
[Bundle exports](../concepts/bundles.md) (`TransferService`) are another
live option, though they capture config content only, not the full store
(RBAC policy, sessions, tokens, webhook history).

## General error reference

For what a given error code/message means across both APIs, see
[Reference → Errors catalog](errors-catalog.md).

### Where does Elara store its data?

A single bbolt file — see `CONFIG_DATA_PATH` in
[Configuration reference](../deployment/configuration.md#server-data).
No external database, message broker, or cluster.
