# etcd API compatibility

Elara serves the etcd v3 gRPC API on port `2379` (`internal/handler/etcdv3/`).
Any etcd v3 client — `etcdctl`, `clientv3`, or an SDK in another language —
connects unchanged, provided it only uses the RPCs below.

## Reported etcd version

`Maintenance.Status` reports the version of the etcd API module Elara is
built against (`go.etcd.io/etcd/api/v3`, see `go.mod`). This is a deliberate choice: the version moves with that dependency rather
than being maintained by hand, and the differential conformance suite
(`test/conformance`, `make conformance`) compares Elara with an embedded etcd
server of the same version, so any behaviour a client might gate on that
version is checked against the real thing. A dependency bump that changes
behaviour Elara does not match fails that suite until the difference is fixed
or pinned as a known one. The differences that remain are listed on this page.

## Key encoding

A config is addressable as `/{namespace}{path}`, where `path` keeps its
leading slash:

```text
namespace "prod" + path "/services/api.yaml"  →  /prod/services/api.yaml
```

The first path segment after the leading `/` is the namespace; everything
from the second `/` onward is the config path
(`internal/domain/keyrange.go`). Any prefix works: the first write under a new
one registers it as a namespace, so `/MyApp/…`, `/my_app/…` and `/my.service/…`
appear in the Web UI like namespaces created there. Only a prefix that is
exactly `*`, `.` or `..`, is not valid UTF-8, or is longer than 16 KiB stays
unregistered — its keys work over etcd but are not shown in the UI and can be
granted only through `*` (see
[Namespace names](../concepts/namespaces-configs.md#namespace-names)). See
[Namespaces & Configs](../concepts/namespaces-configs.md#configs) for the
underlying domain fields this maps to.

Elara stores configs by namespace and path, not raw etcd keys, so a key is
normalized to that pair on the way in and rebuilt from it on the way out. A
key that names only a namespace has no path of its own and is normalized to the
namespace's root config, path `/`:

```text
/conf   →  namespace "conf" + path "/"  →  /conf/
/conf/  →  namespace "conf" + path "/"  →  /conf/
```

The two keys are therefore one key in Elara, unlike etcd. A `Put` to `/conf`
writes `/conf/`, and `Get`, `Delete`, `Watch` and Txn compares on either
spelling address the same config, whose key is always returned as `/conf/`.
Clients that compare keys byte for byte should write `/conf/` (or a key with a
path) rather than the bare namespace.

## Supported RPCs

### KV (`kv_server.go`)

| RPC | Support | Notes |
|---|---|---|
| `Range` | ✅ Full | Prefix ranges (`range_end`) and full-keyspace scans work — `etcdctl get / --prefix`, `get "" --prefix` and `get --from-key ""` all read every key. As in etcd, `count` is the number of keys in the range before `limit` and before the `min/max_create/mod_revision` filters, while `more` says whether the keys those filters leave go past `limit`; a `count_only` request never sets `more`. A `keys_only` range sorted by value is sorted by the stored values, which the response then leaves out. A range at a past `revision` (`etcdctl get --rev`, `clientv3.WithRev`) is a point-in-time read, as in etcd: it returns the keys that existed at that revision — including keys deleted since — with the value, version, create revision, mod revision and lease they had then, and leaves out keys created later; ranges inside `Txn` behave the same. History reaches back to the compaction revision, which is the revision at which the database was migrated to per-revision records (or repaired after an older release wrote to it), raised by the server's retention window when one is configured (`history.retainRevisions`; `Compact` never moves it). A range at a revision above the current one fails with `etcdserver: mvcc: required revision is a future revision` (`rpctypes.ErrFutureRev`), and one below the compaction revision with `etcdserver: mvcc: required revision has been compacted` (`rpctypes.ErrCompacted`); the compaction revision itself is readable. The check and the read share one snapshot. Inside a `Txn`, such a range fails the whole transaction and none of its writes are applied. A range spanning namespaces holds exactly the keys etcd's byte order puts between its bounds — `/ns-x/…` sorts before `/ns/…` — and returns them in that order. A range that is not confined to one namespace, including a full-keyspace scan, needs a token scoped to `*` (and the writer role for `DeleteRange`) — or a personal access token whose owner holds the action on every namespace (`*`) and whose scope does not narrow namespaces; anything narrower gets `PermissionDenied`, never a partial result. The same rule applies to `DeleteRange`, ranges inside `Txn`, and `Watch`. |
| `RangeStream` | ✅ | `etcdctl get --stream`, `clientv3` `GetStream`. Answers the same request as `Range` in chunks whose merge is the `Range` response, cut as etcd 3.7 cuts them: the first chunk holds 10 keys and later ones grow or shrink toward 1.5 MiB; `header`, `more` and `count` travel on the last chunk only, and a `count_only` request is that one chunk. The whole stream is one point-in-time read: the first chunk pins the current revision (or the request's `revision`) and every later chunk reads at it, so writes made while the stream runs are not in it. If the retention window (`history.retainRevisions`) passes the pinned revision before a slow client has read the stream, it fails with `rpctypes.ErrCompacted`, as compaction fails an etcd stream. A sort other than ascending by key and the `min/max_create/mod_revision` filters fail with `Unimplemented`, as in etcd. Authorization is `Range`'s, checked once for the whole request. |
| `Put` | ✅ | Writes a config. **Runs JSON Schema validation** against the namespace's attached schema — a violation is rejected with `InvalidArgument` and nothing is stored (see [Schema Validation](../concepts/schema-validation.md)). Rejected with `FailedPrecondition` if the target config or its namespace is locked. `ignore_value` and `ignore_lease` keep the key's current value or lease and apply the rest of the request, standalone and inside a `Txn`; on a missing key they fail with `rpctypes.ErrKeyNotFound`, and combined with a value or a lease with `ErrValueProvided` / `ErrLeaseProvided`, as in etcd. A lease that does not exist or has expired fails with `rpctypes.ErrLeaseNotFound`. An `ignore_value` put does not run schema validation again: the value is the one already stored. |
| `DeleteRange` | ✅ | Supports `PrevKv` to return deleted values. A range spanning several namespaces fails with `FailedPrecondition` if any namespace or config it touches is locked, and then deletes nothing. |
| `Txn` | ✅ | Atomic: the compares and the branch they select run in one transaction, so compare-and-swap is safe under concurrent writers and a multi-op branch is all-or-nothing. A `Txn` that only reads is served from one snapshot — every range sees the same revision. Watch notifications are published after the commit, never for a rolled-back write. A `Txn` with a write in either branch takes the writer path even when the branch it runs only reads. Compares behave as in etcd for every target — `Version`, `CreateRevision`, `ModRevision`, `Value` and `LeaseValue` — on a single key and over a range (`range_end`), where every key in the range must satisfy the compare: a missing key (or an empty range) compares as `0` for the revision, version and lease targets, so `LeaseValue(k) = 0` holds for an unleased or missing key, while a `Value` compare on a missing key never holds, not even `= ""`. A branch that writes one key twice — two puts, or a put and a delete range covering it, nested transactions included — is refused before anything is evaluated, both branches checked, with `rpctypes.ErrDuplicateKey`, as in etcd; one key put in the two branches of a nested transaction is allowed, since only one runs, and, as in etcd, a from-key delete (`range_end` `"\x00"`) never counts as covering a put. |
| `Compact` | ⚠️ Partial | Validated as etcd validates it: a revision above the current one fails with `etcdserver: mvcc: required revision is a future revision` (`rpctypes.ErrFutureRev`), one at or below the compaction revision with `etcdserver: mvcc: required revision has been compacted` (`rpctypes.ErrCompacted`), and anything else succeeds with the current revision in the header. It **never deletes anything and never moves the compaction revision**: a client's `Compact` only states that this client will not read below that revision, and other clients may still need what lies there. History is bounded by the server's retention window alone (`history.retainRevisions`, see [Configuration](../deployment/configuration.md#history-retention)); with the default `0` it is never truncated. So, unlike etcd, after `Compact(R)` reads and watches below `R` keep succeeding until the retention window passes `R`, and compacting at `R` again succeeds. `physical: true` gets the same answer — there is no deletion to wait for. Safe to call from a client library that compacts periodically. |

### Watch (`watch_server.go`)

| RPC | Support | Notes |
|---|---|---|
| `Watch` | ✅ Full | Bidirectional streaming, `CreateRequest`/`CancelRequest`, `StartRevision` for resumable watches (history replay from the revision records, one response per revision with the exact `KeyValue` etcd sends, then live); a `StartRevision` below the compaction revision cancels that watch with `CompactRevision` set, as etcd does (`rpctypes.ErrCompacted` in clientv3), `PrevKv` (live and replayed: a PUT over an existing key and every DELETE carry the key's previous value, revisions, version and lease, a PUT that creates the key carries none; live events from Web UI / ConnectRPC writes carry none yet), `filters` (`NOPUT`/`NODELETE`, applied to replayed and live events), `progress_notify` (a caught-up watcher that received no event during a whole interval is sent an empty response with its watch ID and the current revision, every `watch.progressNotify.interval`, default 10 minutes as in etcd; the revision is never ahead of an event still to be delivered to it), `fragment` (a response of at least `watch.fragment.bytes` holding more than one event is split as etcd splits it: each fragment takes events until the next would reach the limit, and every fragment but the last has `fragment` set; clientv3 reassembles them). Watch IDs follow etcd: a create request with `watch_id` 0 gets the stream's next free ID, starting at 0; a non-zero `watch_id` is used as given, and one already held on the stream refuses that create with `mvcc: duplicate watch ID provided on the WatchStream`. A `CancelRequest` for an ID the stream does not hold is ignored, with no response, as in etcd. A create request that is refused (out-of-scope key range, undecodable key) cancels only that watch, as etcd does — `Created` + `Canceled` with the error as `CancelReason` — and the stream with every other watch on it stays up. A running watch is cancelled the same way, with `CancelReason` `etcdserver: watch cancelled: authorization unavailable`, if the server cannot decide whether the caller may read an event (as opposed to deciding it may not — such an event is simply not delivered); the client should re-create the watch. See [Watch & Revisions](../concepts/watch-revisions.md). |

### Maintenance (`maintenance_server.go`)

| RPC | Support | Notes |
|---|---|---|
| `Status` | ✅ Single node | Describes the one Elara node as an etcd member describes itself. `version` is the [etcd version Elara speaks](#reported-etcd-version) and `storage_version` its `major.minor.0`. `db_size` is the size of the bbolt database and `db_size_in_use` that size less its free pages, computed as etcd computes them for its own bbolt backend, so `etcdctl endpoint status` and monitoring built on it read real numbers; the difference is the space a compaction of the file would give back. With no raft log behind it, `raft_index` and `raft_applied_index` are both the current revision, `raft_term` is `1`, the leader is the node itself, and `db_size_quota` is `0` (Elara enforces no size quota). If the revision or the size cannot be read, the field is `0` and the error is logged; the call still succeeds. |
| `Alarm` | ⚠️ Always empty | Accepted; always returns no alarms. Elara has no equivalent of etcd's NOSPACE/CORRUPT alarms. |
| `Snapshot` | ⚠️ Elara's own format | Online backup, streamed the way etcd streams it — 32 KiB chunks with `remaining_bytes`, then the sha256 of the whole copy — so `etcdctl snapshot save` works unchanged. The bytes are Elara's bbolt database, not an etcd backend: `etcdutl snapshot restore` and `etcdutl snapshot status` cannot read them. Restore by placing the file, less its 32-byte checksum, as Elara's database — see [Troubleshooting → Backup & Restore](troubleshooting.md#backup-restore). The copy holds every credential hash, so it needs a [superadmin-capable credential](#superadmin-capable-credentials). A slow client keeps one read transaction open until the copy is sent; like etcd's, a write that has to grow the file waits for it. |
| `HashKV` | ⚠️ Current revision only | A CRC-32 over every key with its value, revisions, version and lease, read from one snapshot — stable across calls, changed by any write, and not comparable with etcd's hash for the same data. Only the current revision (`0` or its number) can be hashed: an older one answers `etcdserver: mvcc: required revision has been compacted` and a later one `…is a future revision`; `compact_revision` is reported as the hashed revision. This is deliberate: `Range` still reads older revisions down to the compaction revision, but an older key space cannot be rebuilt exactly enough to hash. Needs a [superadmin-capable credential](#superadmin-capable-credentials). |
| `Defragment`, `Hash`, `MoveLeader`, `Downgrade` | ❌ Unimplemented | Not applicable to a single bbolt-backed instance. |

### Cluster (`cluster_server.go`)

| RPC | Support | Notes |
|---|---|---|
| `MemberList` | ⚠️ Synthetic | Returns a single synthetic member so clients that call it (some SDKs do, for endpoint discovery) don't break. Its client URLs are `client.etcd.advertise_urls` — what `clientv3` with endpoint auto-sync switches to, so they must be how clients reach the server (see [Configuration](../deployment/configuration.md)). |
| `MemberAdd`, `MemberRemove`, `MemberUpdate`, `MemberPromote` | ❌ Unimplemented | Elara is single-instance; there is no cluster to reconfigure. |

## Explicitly unsupported

| API | Status | Why |
|---|---|---|
| **Auth `Authenticate`** | ✅ Supported | Log in with a service token (its username as the user name, the raw `elara_…` token as the password) or a [personal access token](../auth/personal-access-tokens.md) (the owner's email as the user name, the `elp_…` secret as the password) — `etcdctl --user`, `clientv3.Config{Username, Password}`. The password's prefix alone decides which; the user name never does. The returned auth token is sent as `token` metadata — see [Sessions & Tokens](../auth/sessions-tokens.md#using-a-token-against-the-etcd-grpc-api). |
| **Auth `AuthStatus`** | ✅ Supported | `Enabled` is `client.auth.enabled` — one switch for service tokens and personal access tokens alike. Answered without credentials, as in etcd, so a client (`etcdctl auth status`) can ask before logging in. `AuthRevision` is always `1`: Elara checks every credential against the current tokens, PATs and group rights on each call, so there is no auth-store revision that could invalidate a login. |
| **Auth `UserList`, `UserGet`, `RoleList`, `RoleGet`** | ✅ Read-only | Describe Elara's access model in etcd's terms — see [Users and roles](#users-and-roles). Need a [superadmin-capable credential](#superadmin-capable-credentials). |
| **Auth management** (etcd's own `AuthEnable`/`UserAdd`/`RoleGrantPermission`/…) | ❌ Not applicable | Elara has its own token-based auth for this port — see [Client Auth (etcd)](../auth/client-auth.md) — not etcd's built-in RBAC. Users, groups and permissions are managed in the UI and ConnectRPC API. Don't confuse the two. |

## Lease

| RPC | Support | Notes |
|---|---|---|
| `LeaseGrant` | ✅ Supported | A requested TTL is clamped to the configured bounds and the granted TTL is returned, as in etcd. Asking for an ID that is taken fails with `FailedPrecondition`. |
| `LeaseKeepAlive` | ✅ Supported | A lease that will not be renewed — unknown or already expired — is answered with `TTL 0` rather than a stream error, which is the contract `clientv3` relies on to close its keep-alive channel. Every renewal is authorized on its own: the caller needs write access to every namespace the lease holds keys in (a lease with no keys follows the lease-operation rule alone). A refused renewal ends the stream with `etcdserver: permission denied`. |
| `LeaseRevoke` | ✅ Supported | Deletes every key the lease held in a single revision, and publishes one watch batch for them. The caller needs write access to every key it deletes; the keys are read and checked in the same transaction that deletes them, so a key attached to the lease in the meantime cannot be deleted on behalf of a caller who may not write it. A refusal deletes nothing and fails with `etcdserver: permission denied`. |
| `LeaseTimeToLive` | ✅ Supported | Reports remaining and granted TTL; `-1` means there is no such lease. As in etcd, the caller needs read access to every key the lease holds, whether or not it asks for them with `keys`; otherwise `etcdserver: permission denied`. |
| `LeaseLeases` | ✅ Supported | Lease IDs are not filtered by namespace: an ID carries no key material, and every operation that can act on one checks the scope of the keys it holds. |

Keys attached to a lease are deleted by a background sweep when the lease
expires. The sweep reads expiry from the store rather than from an in-process
timer, so a restart loses nothing.

**Renewals are throttled.** `KeepAlive` answers immediately and writes the new
expiry only once it has drifted past a fraction of the TTL
(`lease.checkpoint.threshold`, default 0.5). The cost is bounded staleness: after
an abrupt process death, a lease can expire up to that fraction of its TTL
earlier than the client was last promised. This is the same trade etcd makes when
lease checkpointing is off. The benefit is measurable — see
[Performance](performance.md).

Lock and leader-election recipes from `clientv3/concurrency` work against Elara:
`Session`, `Mutex`, and `Election` (including a leader's lease expiring and
leadership moving to a waiting candidate) are covered by the integration suite.

## Users and roles

The read-only Auth RPCs map Elara's access model onto etcd's:

| etcd | Elara |
|---|---|
| user | a user, named by email — the name `etcdctl --user` takes for a personal access token. Deactivated users are listed too (etcd has no user status). Service tokens are not users. |
| user's roles | the groups the user belongs to |
| role | a group |
| role permission `READ` on prefix `/<ns>/` | the group can read namespace `<ns>` |
| role permission `READWRITE` on prefix `/<ns>/` | the group can write namespace `<ns>` (write includes read) |
| role permission on the whole key space (`"\x00"` from-key range) | the group holds the permission on every namespace (`*`) |

Permissions on anything other than namespaces (users, groups, tokens, …) have
no etcd equivalent and are not listed. `etcdctl user list`, `user get <email>`,
`role list` and `role get <group>` work; every write RPC stays unsupported.

## Superadmin-capable credentials

`Snapshot`, `HashKV` and the read-only Auth RPCs reach the whole
store or its access model. With client authentication on they need a
**superadmin-capable** credential: a [personal access token](../auth/personal-access-tokens.md)
whose owner holds every permission — `*`, `*`, `*`, through any group; the
system `superadmin` group has it — at the moment of the request, and whose
scope does not narrow namespaces. A read-only scope qualifies, since these
RPCs only read. A service token never qualifies, even one scoped to `*` with
the writer role. Losing that permission (for example, leaving `superadmin`)
takes effect on the next call.

With client authentication off (`client.auth.enabled=false`) every caller may
use them, like the rest of the port. The same holds under
`dangerously.skip.permissions`, where a request without usable credentials is
admitted as an unrestricted caller.

## Where the write path diverges

A key written through `Put` is stored differently from the same key written
through the ConnectRPC `ConfigService`:

- **Content is stored byte-for-byte.** The normalization the management path
  applies (re-marshaling, canonical formatting) is deliberately skipped, so a
  value round-trips exactly as written. etcd values are frequently not
  structured config at all — distributed locks, leader-election payloads — and
  rewriting them would break clients that compare bytes.
- **Path validation is skipped.** A key written over etcd may carry a path the
  ConnectRPC API would reject.

Schema validation is the one management-path rule that *does* apply — see the
`Put` row above (it is skipped for `ignore_value`, which writes no new value).

## Authentication and error mapping

Requests are authenticated with a service token or a user's personal access
token — either through etcd's own login (`Auth.Authenticate`, then `token`
metadata), or as `authorization: Bearer` metadata (or unauthenticated if
`client.auth.enabled=false`). A service token acts with its own role and
namespaces — see
[Sessions & Tokens → Tokens](../auth/sessions-tokens.md#tokens-service-credentials-for-etcd-clients).
A personal access token acts with its owner's current group permissions,
narrowed by its scope, and is re-checked on every call and stream start — see
[Personal Access Tokens](../auth/personal-access-tokens.md).

An open stream (`Watch`, `LeaseKeepAlive`, `Snapshot`) authenticates its token
or PAT again every `client.auth.stream_recheck_interval` (default 5 seconds).
Once the token is revoked or expires — or the PAT is revoked or expires, or
its owner is deactivated — the stream ends within that interval with
`Unauthenticated` / `etcdserver: invalid auth token`
(`rpctypes.ErrGRPCInvalidAuthToken`), the error a new call with that
credential gets. etcd itself does not re-check an open stream. What the
credential may do is re-checked more often: a watch asks for every event
whether the caller may read its key, and a keep-alive asks for every renewal,
so a PAT owner who loses a group stops receiving that group's events and
renewing leases on its keys at once.
Every error that has an etcd equivalent is returned as etcd's own canonical
value (`go.etcd.io/etcd/api/v3/v3rpc/rpctypes`), byte for byte. `clientv3`
recognises server errors by their exact message, so this is what makes
`errors.Is(err, rpctypes.ErrPermissionDenied)`, `rpctypes.ErrLeaseNotFound`
and friends work, and what drives its automatic re-login. Details such as the
namespace or lease ID are written to the server log, not sent to the client.

| Condition | gRPC code | Message |
|---|---|---|
| Login with a wrong user name or token (for a PAT also: revoked, expired, deactivated owner) | `InvalidArgument` | `etcdserver: authentication failed, invalid user ID or password` |
| Invalid, revoked or expired token or PAT on a call, or a PAT whose owner is deactivated | `Unauthenticated` | `etcdserver: invalid auth token` — `clientv3` logs in again on its own |
| No credentials at all (auth enabled) | `InvalidArgument` | `etcdserver: user name is empty` — `clientv3` logs in again if it holds credentials |
| Namespace outside the token's scope, a range spanning namespaces with a scoped token, a write with a reader token; for a PAT, anything its owner's permissions or its scope do not allow | `PermissionDenied` | `etcdserver: permission denied` |
| Empty key on `Range` / `Put` / `DeleteRange` (also inside `Txn`) | `InvalidArgument` | `etcdserver: key is not provided` |
| Unknown or expired lease | `NotFound` | `etcdserver: requested lease not found` |
| `Put` with a lease that does not exist or has expired (also inside `Txn`) | `NotFound` | `etcdserver: requested lease not found` |
| `Put` with `ignore_value` or `ignore_lease` on a key that does not exist (also inside `Txn`) | `InvalidArgument` | `etcdserver: key not found` |
| `Txn` branch writing one key twice (two puts, or a put and a delete range covering it) | `InvalidArgument` | `etcdserver: duplicate key given in txn request` |
| `LeaseGrant` with an ID already in use | `FailedPrecondition` | `etcdserver: lease already exists` |

Elara-specific conditions have no etcd equivalent and keep their own messages:
a malformed `authorization: Bearer` header (`Unauthenticated`), a key that does
not name a namespace or whose namespace contains a NUL byte (`InvalidArgument`,
`invalid key encoding`), a range bound
outside the encodable keyspace — a `range_end` such as `/` or `.`, which etcd
would simply match nothing with (`InvalidArgument`, `invalid range_end
encoding`), a locked config or namespace
(`FailedPrecondition`), a value that fails the namespace's JSON Schema
(`InvalidArgument`), and a non-positive lease TTL (`OutOfRange`; etcd would
raise it to its minimum instead). A write (`Put`, `DeleteRange`, `Txn`) that
fails for a reason on the server's side answers `Internal` with the operation
only, such as `put: internal error`; the cause goes to the server log. See
[Reference → Errors catalog](errors-catalog.md) for the full domain-error
mapping.
