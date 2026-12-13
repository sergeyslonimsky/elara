# CLI Reference

The `elara` binary runs the server and is also its command-line client. There
is no separate client binary — the same executable serves the UI, the
ConnectRPC API, and the etcd-compatible gRPC API, and logs a terminal in to a
server with `elara auth`.

## `elara`

Runs the server. Equivalent to `elara serve`.

Running bare is the supported default, not a shorthand: the container image's
`ENTRYPOINT` is `["/bin/elara"]` and the Helm chart passes no arguments, so
the no-subcommand form is what every packaged deployment actually invokes.

## `elara serve`

The same thing, named explicitly. Use it when a process supervisor or
container spec reads better with the verb spelled out.

All configuration comes from environment variables or a config file — there
are no server flags. See [Configuration](../deployment/configuration.md).

## `elara version`

Prints build and platform information:

```console
$ elara version
elara v0.5.0
  commit:     3f2a1c9e4b7d8a6f5c2e1b0d9a8f7e6c5d4b3a29
  built:      2026-09-23T11:04:17Z
  go version: go1.26.3
  platform:   linux/amd64
```

`version`, `commit`, and `built` are stamped at link time. A binary built
without those flags — a plain `go build`, or `go run ./cmd/service` during
development — reports `dev` / `none` / `unknown` instead. Release archives and
the published container images always carry real values, so this is the fastest
way to confirm which build a running instance came from.

The same version is used as the default for `SERVICE_VERSION` in logs and
metrics when you do not set it explicitly.

## Logging in from the CLI

`elara auth` logs the CLI in to an Elara server's ConnectRPC API. It needs a
server with UI auth enabled (`basic-auth` or `oidc`).

### `elara auth login [--server URL]`

```console
$ elara auth login --server https://elara.example.com
Opening the browser to approve this login. If it does not open, visit:

  https://elara.example.com/auth/cli?challenge=…&state=…&redirect_uri=http%3A%2F%2F127.0.0.1%3A53124%2Fcallback

Waiting for the approval in the browser (Ctrl-C to cancel)...
Logged in to https://elara.example.com as alice@example.com. The session expires Mon, 11 Jan 2027 10:02:13 UTC.
```

1. The CLI starts a listener on `127.0.0.1` on a random port and opens the
   browser on the server's consent page. On a machine without a browser, open
   the printed URL anywhere that can reach both the server and this machine's
   loopback — normally that means the same machine.
2. If the browser is not signed in to Elara, it goes through the normal login
   first and comes back to the consent page.
3. **Approve** sends the browser back to the CLI's listener with a one-time
   code; **Deny** sends it back with an error and the CLI exits.
4. The CLI exchanges the code, with its PKCE verifier, for a CLI session and
   stores it.

The CLI waits up to 5 minutes for the browser. The server is taken from
`--server`, then `$ELARA_SERVER`, then the current login, then
`http://localhost:8080`.

The session lasts 30 days (absolute, not extended by use) and shows up as a
**CLI** session under Sessions in your profile, where you can revoke it like any
other. CLI sessions are not personal access tokens: for `etcdctl` and scripts on
the etcd port, issue a PAT — see
[Sessions & Tokens](../auth/sessions-tokens.md#cli-sessions-and-personal-access-tokens).

The login is stored in `~/.elara/credentials` as JSON (`server`, `session_id`),
mode `0600` in a `0700` directory, replaced atomically. The session id is a
bearer credential: anyone who reads the file can act as you until the session
expires or is revoked. The CLI warns when the file is readable by other users.

### `elara auth status`

Prints the server and the user the stored session belongs to. Exits non-zero
when there is no login or the server rejects the session (expired, revoked, or
the user deactivated).

### `elara auth logout`

Revokes the session on the server and deletes `~/.elara/credentials`. The file is
deleted even when the server cannot be reached; the command then reports the
failure and exits non-zero, and the session stays valid on the server until it
expires or is revoked from the profile.

## Installing

See [Install](../getting-started/install.md) for the three supported routes:
container image, release archive, and Helm.

!!! warning "`go install` is not supported"
    `go install github.com/sergeyslonimsky/elara/cmd/service@latest` produces a
    binary that fails to build. `web/embed.go` embeds the compiled frontend
    with `//go:embed all:dist`, and `web/dist` is a build artifact that is not
    committed to the repository — so the embed directive cannot be satisfied
    from module source alone. Building from a checkout requires
    `cd web && npm run build` first.

    Use a release archive or the container image instead.
