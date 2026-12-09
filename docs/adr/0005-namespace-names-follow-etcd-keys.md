# Namespace names follow etcd keys, not a naming convention

- Status: accepted
- Date: 2026-12-09
- Deciders: Elara maintainers
- Tags: etcd-wire, namespaces, rbac, web

## Context and Problem Statement

A namespace is the first segment of an etcd key: `/{namespace}/{path}`. Clients
on the etcd port choose that segment themselves, and they already choose
names such as `/MyApp/…`, `/my_app/…` and `/my.service/…`. Elara has to
accept such writes, because rejecting them would break etcd compatibility.

The namespace registry, which drives the UI and the RBAC scopes, takes a much
narrower set of names: `ValidateCanonicalName` allows `^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`,
up to 63 characters, the shape of a DNS-1123 label. That rule arrived with user
management (PR #67) as a shared style for group, PAT-scope and namespace
names. It replaced an older and looser namespace rule
(`^[a-zA-Z0-9]([a-zA-Z0-9_-]*[a-zA-Z0-9])?$`, up to 128 characters), and
`CreateNamespaceRequest` in `proto/elara/namespace/v1/namespace_service.proto`
still carries that older pattern. No storage, RBAC or wire constraint asked
for it.

The result is a split key space. An etcd write to a prefix the registry
rejects succeeds but never registers its namespace (`registrable` in
`internal/usecase/config/kv_namespace.go`). Those keys are readable by etcd
clients and invisible to operators. Two ways out were on the table: show the
keys in the UI as read-only "unregistered" namespaces, or reject such writes
in a strict mode. Both treat the gap as given.

This ADR closes the gap instead. A namespace name is whatever an etcd key
can carry as its first segment, minus what Elara cannot store, route or
authorize correctly. Elara does not decide in advance how users name their
configuration.

## Decision Drivers

- **Do not constrain users in advance.** Existing deployments name their key
  prefixes however they like; the registry must take what the etcd port
  already accepts.
- **One rule everywhere.** The name a write registers, the name the UI
  creates, a token's namespace list and a PAT's scope must all accept the same
  set, so that no name is writable and yet unreachable.
- **Every exclusion must name the bug it prevents.** A character is refused
  only when accepting it would break storage, authorization, the wire format
  or the UI. Taste is not a reason.
- **Loosening is one-way.** Once names exist in data they cannot be banned
  again without a migration, so the set has to be right before it ships.

## Considered Options

1. Keep the canonical rule; surface the other prefixes read-only in the UI.
2. Keep the canonical rule; reject other prefixes on the etcd port behind a
   strict-mode flag.
3. Relax namespace names to what an etcd key segment can hold, excluding only
   what breaks Elara (chosen).

## Decision Outcome

Chosen option: **3**. A new `domain.ValidateNamespaceName` replaces
`ValidateCanonicalName` for namespaces. `Namespace.Validate`, `registrable`,
the PAT scope check (`internal/domain/pat.go`), token creation and the proto
pattern all use it. Group names keep the canonical rule: no etcd client names
a group.

### The rule

A namespace name is a **non-empty, valid UTF-8 string** that is not refused
by any of the rows below. Everything else is allowed: upper case, `_`, `.`,
spaces, `:`, `,`, `%`, `?`, `#`, `*` inside a longer name, any Unicode letter,
leading or trailing whitespace.

| Refused | Why |
|---|---|
| contains `/` | The first `/` of an etcd key ends the namespace (`domain.DecodeKey`); a name with `/` cannot round-trip through a key. |
| contains NUL | Storage joins namespace and path with NUL (`<ns>\x00<path>`, revision records `<ns>\x00<path>\x00`); a NUL would let one namespace's keys sort into another's. Already refused by `DecodeKey`. |
| invalid UTF-8 | Namespace names travel as proto3 `string` fields, which must be valid UTF-8. One such name in the registry would make `ListNamespaces` fail to marshal for every caller. Keys under such a prefix stay writable on the etcd port and unregistered, as today. |
| exactly `*` | `*` is `domain.DomainAll`, the wildcard domain of the Casbin matcher (`p.dom == "*" \|\| r.dom == p.dom`). A namespace named `*` would be indistinguishable from "every namespace". A `*` inside a longer name is safe: the matcher compares domains exactly, and the `keyMatch` domain function applies only to group-membership g-rules, whose stored domain is always `*`. |
| exactly `.` or `..` | The web UI puts the namespace in a URL path segment. Browsers and react-router resolve `.` and `..` segments before routing, even when they are percent-encoded (`%2E%2E`), so these two names cannot be opened in the UI at all. They stay writable on the etcd port and unregistered. |
| longer than the storage key limit | The registry has to hold the name as a key. The limit is the one the etcd write path already enforces for revision records, not a separate number, so a prefix that could be written can be registered. |

Names are compared **byte for byte**, as etcd compares keys: `MyApp` and
`myapp` are different namespaces. Folding case would merge prefixes etcd
keeps apart.

### What has to change for the rule to be safe

These are part of the decision, not follow-ups: shipping the rule without them
ships known bugs.

- **Web UI: encode every namespace in a URL.** No link in `web/src` encodes
  the namespace today; all are raw template strings (`/browse/${namespace}`,
  `/config/${namespace}${path}`, `/namespaces/${name}/schemas`, about twenty
  sites). With the relaxed rule, `?` and `#` cut the URL, a literal `%xx` is
  decoded a second time, and a lone `%` makes the router give up decoding the
  whole path. All namespace links go through one helper built on
  `generatePath` (or `encodeURIComponent` per segment); `useParams` already
  returns decoded values and must not be decoded again.
- **Web UI: routes named `new` and `edit`.** `config-routes.tsx` has
  `new/:namespace/*` and `edit/:namespace/*` next to `:namespace/*`, and
  react-router matches static segments case-insensitively. A namespace named
  `new`, `edit`, `New` or `EDIT` opens the config form instead of the config.
  The form and editor routes move off the namespace's segment position (for
  example `/config/:namespace/*` with the mode in a separate segment after
  a fixed prefix, or `/config-new/…`); the case-sensitive
  `pathname.startsWith("/config/edit/")` in the form goes with them.
- **Export archive entry names.** `writeZipNamespace` names entries
  `namespaces/<ns><ext>`. A `\` in a name is a path separator to Windows
  archive tools, so `a\..\..\x` could escape the extraction directory. The
  namespace is escaped in entry names (and in the server's suggested download
  filename); import keeps reading namespaces from the bundle content, not from
  file names.
- **Tests that pin the edges:** a namespace containing `*` gets no wildcard
  rights; `ns` and `ns-x`, `MyApp` and `myapp` stay separate in ranges,
  watches and RBAC; a name with `?`, `#`, `%`, a space and non-ASCII
  round-trips through every UI route; registering a prefix with invalid UTF-8
  is skipped and `ListNamespaces` still answers.

### Consequences

- Every key prefix an etcd client is likely to use is registered on its first
  write, shows up in the UI, and can be granted to a group or token. The
  "unregistered namespaces" gap shrinks to the four refusals above, which are
  documented in `docs/reference/etcd-compatibility.md` as the only prefixes
  that stay invisible.
- The proto change only widens what `CreateNamespaceRequest` accepts; old
  clients keep working. `make proto-breaking` should not flag it.
- The UI must render names it did not choose: long names, whitespace at the
  edges and right-to-left text. Visible whitespace markers in tables are
  worth considering; they are cosmetic and not part of this decision.
- Names that differ only in case are legal and distinct. The create dialog
  can warn when a name differs from an existing one only in case, without
  refusing it.
- Group names, PAT names and token name prefixes keep their own rules. Only
  values that name a namespace follow this one.

## Pros and Cons of the Options

### Option 1 — Read-only "unregistered" namespaces in the UI

- Good: no change to validation; the gap becomes visible.
- Bad: two kinds of namespace with different abilities; operators can see
  keys they cannot lock, attach a schema to or grant to a group.
- Bad: needs its own RBAC answer for who may see an unregistered namespace.

### Option 2 — Strict mode that rejects non-canonical prefixes

- Good: the registry and the key space stay aligned by construction.
- Bad: breaks etcd compatibility exactly where it matters. The
  `clientv3/concurrency` recipes write under whatever prefix the application
  picks (`/my_app/lock/…`), and a flag that is off by default protects
  nobody.

### Option 3 — Names follow etcd keys (chosen)

- Good: removes the gap instead of managing it; one rule for every place a
  namespace is named.
- Good: every refusal is tied to a concrete failure.
- Bad: the web UI needs URL-encoding work and a route change before the rule
  can ship.
- Bad: case-distinct and whitespace-edged names are possible and may
  confuse operators.
