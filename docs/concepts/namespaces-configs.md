# Namespaces & Configs

## Namespaces

A **namespace** is the top-level container for configs. It maps directly to the
first path segment of an etcd key (see [Configs](#configs)), so every config
lives in exactly one namespace.

Fields (`internal/domain/namespace.go`):

- `Name` — the identifier, used verbatim in etcd keys and RBAC scopes. See
  [Namespace names](#namespace-names).
- `DisplayName` — optional human-friendly label.
- `Description` — optional free text.
- `Locked` — change-freeze flag (see below).
- `ConfigCount`, `CreatedAt`, `UpdatedAt` — bookkeeping.

Lifecycle operations (`internal/usecase/namespace/`): create, update, delete,
lock, unlock.

### Namespace names

A namespace name is the first segment of an etcd key, and etcd clients pick it
themselves, so Elara accepts what such a segment can hold instead of imposing a
naming style ([ADR 0005](../adr/0005-namespace-names-follow-etcd-keys.md)).
Upper case, `_`, `.`, spaces (also at the start or end), punctuation and any
Unicode are all fine: `MyApp`, `my_app`, `my.service`, `team a` and `日本` are
valid names.

A name is refused only when Elara could not store, route or authorize it:

| Refused | Why |
|---|---|
| empty, or contains `/` | the first `/` of a key ends the namespace |
| contains a NUL byte | storage separates namespace and path with NUL |
| invalid UTF-8 | names travel as protobuf strings |
| exactly `*` | `*` means "every namespace" in permissions and tokens |
| exactly `.` or `..` | browsers resolve these URL segments, so the Web UI could not open them |
| longer than 16 KiB | the rest of the storage key needs room for the config path |

Names are **case-sensitive** and compared byte for byte, as etcd compares keys:
`MyApp` and `myapp` are two namespaces.

The first etcd `Put` or `Txn` write under a new prefix registers its namespace,
so keys written through the etcd API show up in the Web UI and can be granted
to groups and tokens like any other namespace. A prefix whose name is refused
above stays writable and readable over etcd but is not registered: it does not
appear in the UI and cannot be named in a permission, except through `*`.

**Locking.** Locking a namespace sets `Locked = true`. While a namespace is
locked, every config write inside it — create, update, delete, both via the
Web/ConnectRPC API and the etcd gRPC API — is rejected with `ErrNamespaceLocked`.
Use it as a change freeze to protect a whole environment (e.g. `prod`) from
edits. A locked namespace also cannot be deleted; you must unlock it first.

**Delete guard.** A namespace can only be deleted when it is unlocked *and*
empty. Deleting a namespace that still contains one or more configs fails with a
validation error reporting the config count — Elara never cascades a namespace
delete into its configs.

## Configs

A **config** is a single key/value entry inside a namespace
(`internal/domain/config.go`).

Fields that matter:

- `Path` — must start with `/`, must not contain `//`, and must not end with
  `/` (e.g. `/services/api.yaml`).
- `Content` — the config body, stored normalized.
- `Format` — `json`, `yaml`, or `other`. Parsed via `ParseFormat` (`yml` is
  accepted as an alias for `yaml`); auto-detected from the path extension
  (`.json` / `.yaml` / `.yml`, else `other`) when not set. **Format is
  immutable on update** — you cannot change a config's format after creation.
- `ContentHash` — SHA-256 of the content, used to detect no-op writes.
- `Version` — per-config counter, starts at `1` and increments on each write.
- `Revision` / `CreateRevision` — the
  [global revision](watch-revisions.md#global-revision) at last modify (etcd
  `mod_revision`) and at first create.
- `Metadata` — arbitrary string map.
- `Locked` / `NamespaceLocked` — this config's own lock, and whether its
  namespace is locked.

**etcd key mapping.** A config is addressable over the etcd gRPC API as
`/{namespace}{path}`, where the path keeps its leading slash
(`internal/domain/keyrange.go`):

```text
namespace "prod" + path "/services/api.yaml"  →  /prod/services/api.yaml
namespace "default" + path "/foo.json"        →  /default/foo.json
```

The first path segment after the leading `/` is the namespace; everything from
the second `/` onward (leading slash included) is the config path. See
[Reference → etcd API compatibility](../reference/etcd-compatibility.md) for
the full RPC support matrix.

**History.** Every change to a key — UI or etcd, put or delete — appends one
revision record to the `kv_revisions` bucket, in the same transaction that
updates the key's current state. A record holds what etcd keeps per revision:
the value, the version, the create revision, the lease, and a link to the
key's previous record; a delete leaves a tombstone. Records are keyed by
namespace, path and revision, so one key's history is a single ordered scan
(`internal/storage/bbolt/config/kv_revisions.go`, record format in
`internal/storage/internal/revision_record.go`). You can list a config's
history and read it as it existed at any past revision
(`internal/usecase/config/service_history.go`), and the same records back
etcd point-in-time reads (`RangeQuery` at a revision) and watch-from-revision
(`ListRevisionRecords`). See
[Watch & Revisions](watch-revisions.md).

Databases written before revision records existed kept only values, in the
`history` bucket. On first start the server seeds one record per live key from
its current state and records the current revision as the compaction point
(`sys/compact_revision`; a fresh database starts at 0); the old
`history` rows stay and still back the Web UI history for revisions older than
a key's first record.

**Retention.** By default history is kept forever. Set
`history.retainRevisions` (`HISTORY_RETAINREVISIONS`) to `N` to keep only the
newest `N` revisions, the way etcd's `--auto-compaction-mode=revision` does: a
background worker (every `history.prune.interval`, default `5m`) raises the
compaction point to `current − N` and then discards, in small transactions
(`history.prune.batch` changes each), what lies at or below it — every record
superseded by a later change at or below the point, every tombstone there (a
key deleted that long ago disappears entirely), and the old value-only
`history` rows. Each live key keeps its newest record at or below the point, so
reads at the compaction revision still see every key. The window is one global
boundary for etcd reads, watches and the Web UI history alike: a config's UI
history then lists only the versions that remain. `0` keeps everything, as
before. The etcd `Compact` RPC never discards anything; only this setting
does. See [Configuration](../deployment/configuration.md#history-retention).

**Config locking.** Individual configs can be locked and unlocked
(`internal/usecase/config/service_update.go`). While a config is locked, any
attempt to update or delete it is rejected with `ErrLocked` — enforced in
storage, so it holds for both the UI and the etcd API (the etcd `Put`/
`DeleteRange` paths return the same error). Lock/unlock transitions are recorded
in a lock-history bucket. Over ConnectRPC a locked write surfaces as a
`failed_precondition` error. Locking a namespace has the same effect on all of
its configs (`NamespaceLocked`).
