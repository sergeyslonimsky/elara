# Client Auth (etcd)

Token enforcement on the etcd gRPC port is gated by `client.auth.enabled`
(env `CLIENT_AUTH_ENABLED`) — independent of UI auth (see
[Auth & Access overview](index.md)):

```bash
CLIENT_AUTH_ENABLED=true   # production: every etcd RPC needs a valid token
```

!!! danger "Never disable in production"
    With `CLIENT_AUTH_ENABLED=false`, the etcd-compatible API requires **no
    token at all** — anyone who can reach port `2379` can read and write **every
    config in every namespace**. This flag exists for local dev/demo only. Leave
    it **`true`** anywhere the port is reachable by anything you don't fully
    trust.

When disabled, the interceptor injects wildcard admin-equivalent claims for
every call (nil claims are treated as "auth disabled → always allowed" in the
per-namespace checks), which is why unauthenticated clients get full access.

When disabled, `Auth.Authenticate` answers `etcdserver: authentication is not
enabled`, which etcd clients treat as "continue without a token" — a client
configured with a user name and password still connects.

When enabled, clients authenticate with a **token**, presented the way any
etcd client presents credentials — user name and password:

```bash
etcdctl --user '<token username>:<raw token>' get /my-namespace/app.yaml
```

See [Sessions & Tokens](sessions-tokens.md#tokens-service-credentials-for-etcd-clients)
for how to issue a token and every way to use it.

A person can instead log in as themselves with a
[personal access token](personal-access-tokens.md): their email as the user
name and the `elp_…` secret as the password. It acts with that person's
current group permissions, optionally narrowed, and needs UI auth with a real
login as well.
