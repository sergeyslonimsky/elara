# Watch & Revisions

## Global Revision

Elara maintains a single **monotonic revision counter** that increments once per
write transaction that changes at least one key, across all namespaces — the
etcd `mod_revision` model. A single Put, a DeleteRange, a lease revoke, a UI
create/update/delete and a whole etcd `Txn` each advance it by exactly one,
however many keys they touch; one that changes no key — a DeleteRange that
matches nothing, a revoke of a lease without keys, a `Txn` whose chosen branch
only reads — leaves it unchanged, as in etcd. Every
key the transaction writes is stamped with that revision as its `Revision` (and,
on create, `CreateRevision`), and a revision record — a tombstone for a delete
— is recorded at it for each key.

This counter is what enables point-in-time reads and etcd
watch-from-revision, and it surfaces on the dashboard as the **Global Revision**
KPI (`internal/usecase/dashboard/service_stats.go`, `CurrentRevision`). Because
it is global, its value reflects total write activity across the whole store,
not any single namespace.

## Watch

Elara implements the etcd v3 `Watch` RPC (`internal/handler/etcdv3/watch_server.go`)
as a bidirectional gRPC stream: a client opens one stream and multiplexes any
number of watches over it by sending `WatchCreateRequest`/`WatchCancelRequest`
messages, each identified by a `WatchId` — the stream's next free ID (from 0)
unless the create request names one, as in etcd.

- **Live watches** — omit `StartRevision` (or set it to `0`) and the watch
  fires only for writes that happen from the moment it's created onward.
- **Resumable / from-revision watches** — set `StartRevision` to a past
  revision and Elara first **replays history** from that revision up through
  the current one, then transitions to live delivery — so a client that was
  disconnected can reconnect with its last-seen revision and not miss any
  writes, the same resume pattern real etcd clients rely on. Replay reads the
  revision records, so each replayed event carries the key exactly as that
  change left it — value, version, create and mod revision, lease; a delete
  carries the key and the deleting revision — the same `KeyValue` etcd sends.
  Replay and live delivery hand over without a gap or a duplicate.
- **Compacted start revision** — history reaches back to the compaction
  revision (see [etcd compatibility](../reference/etcd-compatibility.md)). A
  watch whose `StartRevision` lies below it is cancelled as etcd cancels it:
  `Canceled` with `CompactRevision` set to the compaction revision, which
  clientv3 reports as `rpctypes.ErrCompacted` on the watch channel. Other
  watches on the same stream are unaffected; a `StartRevision` equal to the
  compaction revision is served. With a retention window configured
  (`history.retainRevisions`, see
  [Namespaces & configs](namespaces-configs.md)), the compaction revision
  follows the current one at a distance of that many revisions, so a client
  resuming from a revision older than the window gets this cancellation and
  must re-read the current state before watching again — as with etcd's
  auto-compaction. The Web UI config history shares the same window. With no
  window (the default) retention never moves the compaction revision; the one
  exception is startup after a downgrade, whose repair compacts at the current
  revision (see [Configuration](../deployment/configuration.md#history-retention)).
  Every change at the compaction revision itself is kept until the boundary
  moves past it, so a watch starting there receives all of them, deletes
  included.
- **`PrevKv`** — set the flag on `WatchCreateRequest` (`clientv3.WithPrevKV()`)
  and a PUT over an existing key and every DELETE carry `PrevKv`: the key as it
  was just before the event's revision — value, create and mod revision,
  version, lease — as etcd sends it. A PUT that creates the key (including
  re-creating it after a delete) carries none. Live events take it from the
  write transaction itself; replayed events from the revision records. A
  replayed event at the compaction revision carries none, since the state
  before it is no longer held — etcd omits it in the same case. Writes made
  through the Web UI / ConnectRPC API do not capture it yet: their events
  reach etcd watchers without `PrevKv` while live, and with it when replayed.
- **Event-type filters** — `NOPUT` / `NODELETE` in `WatchCreateRequest.filters`
  (`clientv3.WithFilterPut()` / `WithFilterDelete()`) drop events of that type
  server-side, both during history replay and in live delivery.
- The events of one revision arrive together in a single `WatchResponse`, in
  the order the transaction made them — in live delivery and in replay alike.
- Every event is namespace/prefix filtered server-side against the watch's
  key range — clients only receive events for keys they actually asked about.

The connected-clients monitor (see
[Clients & Observability](clients-observability.md)) tracks each active watch
per connection, including its key range, start revision, and flags — visible
live in the Web UI's Clients view.

!!! note "Watching from outside the etcd API"
    Webhooks (see [Webhooks](webhooks.md)) and the Web UI's live views consume
    the same underlying domain-level change publisher
    (`internal/transport/watch/publisher.go`) that feeds etcd watches — a
    write triggers all three consumers uniformly, regardless of which surface
    made the write.
