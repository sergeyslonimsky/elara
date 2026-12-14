# Personal Access Tokens

A **personal access token (PAT)** lets a person use `etcdctl` or a script
against Elara's etcd-compatible port (`:2379`) **as themselves**. A user
generates PATs in their profile, as many as they need, each for its own
purpose.

A PAT carries no rights of its own. On every request it gets exactly the
owner's **current** rights from their groups, optionally narrowed by the PAT's
scope. When the owner is removed from a group, deactivated or deleted, or
revokes the PAT, that takes effect on the next request.

PATs need both switches on: UI auth (`ui.auth.enabled` with basic or OIDC
login, so there are users) and client auth (`client.auth.enabled`, so the
etcd port checks credentials).

## PAT or service Token?

| | Service Token | Personal access token |
|---|---|---|
| For | a 3rd-party service | a person using etcdctl or scripts |
| Rights | its own role and namespaces | the owner's current rights via groups, narrowed by an optional scope |
| Owner deactivated or deleted, or password reset by an admin | unaffected | revoked, in the same transaction |
| Owner removed from a group | unaffected | rights shrink on the next request |
| Expiry | optional | mandatory: one month by default, at most one year |
| etcdctl `--user` | the token's username | the owner's email |
| Secret | `elara_…` | `elp_…` |
| Managed in | Tokens page | Profile → Personal access tokens |

The two never share logic. Use a [service Token](sessions-tokens.md#tokens-service-credentials-for-etcd-clients)
for anything that is not a person — a deployment, a CI job, an application —
so that its access does not end when someone leaves the team.

## Issuing a PAT

Profile → **Personal access tokens** → **Generate**:

- **Name** — free text for your own orientation. It is not unique and plays no
  part in authentication.
- **Expiry** — required. Omitted in the API, it defaults to one month; more
  than one year from now is rejected.
- **Scope** (optional) — *read-only* refuses every write; a *namespace list*
  confines the PAT to those namespaces. A scope only ever narrows: it never
  grants anything you do not hold, and a namespace you later lose access to is
  simply unreachable.

The secret (`elp_…`) is shown **once**. Only its hash is stored, so it cannot
be shown again — if you lose it, revoke the PAT and generate a new one.

A PAT cannot be edited. To change its name, scope or expiry, revoke it and
generate a new one.

Nobody can issue a PAT on someone else's behalf, administrators included.

## Using a PAT with etcdctl

The user name is your **email** (compared case-insensitively, as at login);
the password is the PAT:

```bash
etcdctl --endpoints=elara.example.com:2379 \
  --user='alice@example.com' --password='elp_…' \
  get /payments/ --prefix
```

or through the environment:

```bash
export ETCDCTL_USER='alice@example.com'
export ETCDCTL_PASSWORD='elp_…'
etcdctl --endpoints=elara.example.com:2379 get /payments/config.yaml
```

Any etcd v3 client works the same way: it calls `Auth.Authenticate` with the
user name and password and sends the returned auth token on every call. The
auth token is the PAT itself, so every request re-validates it.

A wrong email, an unknown, revoked or expired PAT, and a deactivated owner all
fail with the same `etcdserver: authentication failed, invalid user ID or
password`; the reason is only in the server log.

A request outside your rights (or outside the PAT's scope) fails with
`etcdserver: permission denied`. A range that is not confined to one
namespace — for example `etcdctl get "" --prefix` — needs rights on every
namespace (`*`) and a PAT whose scope does not narrow namespaces.

Leases carry no key, so granting, renewing and revoking one — and `compact`,
which is a write in etcd — needs a PAT that is not read-only and an owner who
can write to at least one namespace the PAT reaches. Lease and cluster queries
(`lease timetolive`, `lease list`, `endpoint status`, `alarm list`,
`member list`) are open to any PAT. `endpoint hashkv`, `user list`/`user get`,
`role list`/`role get` and `snapshot save` need a
[superadmin-capable](../reference/etcd-compatibility.md#superadmin-capable-credentials)
PAT: its owner holds every permission (`*`, `*`, `*` — as members of
`superadmin` do) and its scope does not narrow namespaces.

A lease that holds keys is renewed, revoked or inspected only by a PAT that
may write (renew, revoke) or read (`lease timetolive`) every one of them.

A revoked or expired PAT, or a deactivated owner, is refused on the next call
or stream. A `watch` or lease keep-alive stream that is already open checks
the PAT again every `client.auth.stream_recheck_interval` (default 5 seconds)
and ends within that interval with `etcdserver: invalid auth token`. Removing
the owner from a group takes effect on an open stream at once: a watch stops
delivering events of keys the owner can no longer read, and a keep-alive
refuses to renew a lease on keys the owner can no longer write.

PATs work on the etcd port only. The ConnectRPC API and the UI on `:8080`
use sessions and reject a PAT.

## Managing PATs

The PAT list shows each PAT's name, scope, creation and expiry time, and when
and from where it was last used (updated at most once a minute). Revoking a
PAT takes effect on the next request.

An administrator can list and revoke another user's PATs on the user's detail
page, under the same rule as deactivating that user: user write permission
over them (globally or through a group they manage) **and** holding every
permission the user has. Administrators cannot issue a PAT for another user.

Deactivating or deleting a user, and an administrator resetting their
password, revoke all their PATs together with their sessions. Reactivating
the user does not restore them. Changing your own password does not touch
your PATs.

## Configuration

| Key | Env | Default | Meaning |
|---|---|---|---|
| `client.auth.pat.default_ttl` | `CLIENT_AUTH_PAT_DEFAULT_TTL` | `720h` (30 days) | Expiry of a PAT issued without one |
| `client.auth.pat.max_ttl` | `CLIENT_AUTH_PAT_MAX_TTL` | `8760h` (365 days) | Longest lifetime a PAT may be issued with |

The same limits apply to every user, superadmins included. Startup fails when
the default exceeds the maximum.

## Audit

Every active change of a PAT is recorded in an append-only log: `created`,
`used` (at most once a minute per PAT), `revoked_by_user`,
`revoked_by_admin`, `revoked_cascade` (owner deactivated or deleted). Passive
expiry is not logged; the moment is the PAT's expiry time.
