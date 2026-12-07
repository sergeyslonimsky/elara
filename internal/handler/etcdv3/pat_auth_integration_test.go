//go:build integration

package etcdv3_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/usecase/token"
	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// The PAT owner every test here seeds, and the group their rights come from.
const (
	patOwnerEmail = "pat-owner@example.com"
	patOwnerGroup = "pat-owners"
)

var readWrite = []domain.Action{domain.ActionRead, domain.ActionWrite}

// etcdCredential is what an etcd client logs in with (--user/--password).
type etcdCredential struct {
	user     string
	password string
}

// seedPATOwner creates the PAT owner in a group holding perms.
func seedPATOwner(t *testing.T, s *itest.Suite, perms []itest.GroupPerm) {
	t.Helper()

	s.AddPersona(t, patOwnerEmail, patOwnerGroup, perms)
}

// loginClient logs in through Auth.Authenticate with cred and proves the login
// with one request, so a failure surfaces whichever clientv3 version defers it.
func loginClient(t *testing.T, addr string, cred etcdCredential) (*clientv3.Client, error) {
	t.Helper()

	cli, err := newAuthClient(t, clientv3.Config{
		Endpoints: []string{addr},
		Username:  cred.user,
		Password:  cred.password,
	})
	if err != nil {
		return nil, err
	}

	// A refusal of this key still means the login worked.
	_, err = cli.Get(t.Context(), "/prod/api.json", clientv3.WithCountOnly())
	if err != nil && !errors.Is(err, rpctypes.ErrPermissionDenied) {
		return cli, err
	}

	return cli, nil
}

// mustLogin is loginClient that must succeed.
func mustLogin(t *testing.T, addr string, cred etcdCredential) *clientv3.Client {
	t.Helper()

	cli, err := loginClient(t, addr, cred)
	require.NoError(t, err)

	return cli
}

// rawRange reads key over a bare gRPC connection that sends secret as the
// etcd `token` metadata on the call itself. Unlike clientv3 it never logs in
// again, so the error is exactly what the server answers that one call.
func rawRange(t *testing.T, addr, secret, key string) error {
	t.Helper()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	ctx := metadata.AppendToOutgoingContext(t.Context(), rpctypes.TokenFieldNameGRPC, secret)
	_, err = etcdserverpb.NewKVClient(conn).Range(ctx, &etcdserverpb.RangeRequest{Key: []byte(key)})

	return err
}

// watchErr opens a watch on key and returns the error of its first response:
// nil once the watch is created, the cancel reason when it is refused.
func watchErr(ctx context.Context, cli *clientv3.Client, key string, opts ...clientv3.OpOption) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	opts = append(opts, clientv3.WithCreatedNotify())
	for resp := range cli.Watch(ctx, key, opts...) {
		return resp.Err()
	}

	return ctx.Err()
}

// TestIntegration_EtcdPAT_SameFlowAsToken runs one etcd flow with a service
// Token and with a PAT whose owner holds the same rights (read/write on
// "prod"): both log in with --user/--password, both may use prod through
// every API, and both are refused another namespace the same way.
func TestIntegration_EtcdPAT_SameFlowAsToken(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		seed func(t *testing.T, s *itest.Suite) etcdCredential
	}{
		{
			name: "service token scoped to prod",
			seed: func(t *testing.T, s *itest.Suite) etcdCredential {
				t.Helper()

				user, raw := seedProdToken(t, s)

				return etcdCredential{user: user, password: raw}
			},
		},
		{
			name: "pat of an owner who writes prod",
			seed: func(t *testing.T, s *itest.Suite) etcdCredential {
				t.Helper()

				seedPATOwner(t, s, itest.NamespacePerms(patOwnerGroup, readWrite, "prod"))

				pat := s.IssuePAT(t, patOwnerEmail, domain.PATScope{})

				return etcdCredential{user: patOwnerEmail, password: pat.Secret}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			addr := s.StartEtcdWithAuth(t)
			cli := mustLogin(t, addr, tt.seed(t, s))

			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			t.Cleanup(cancel)

			const key = "/prod/flow.json"

			// Watch first, so the writes below show up on it.
			wch := cli.Watch(ctx, key, clientv3.WithCreatedNotify())
			created := <-wch
			require.NoError(t, created.Err())
			require.True(t, created.Created)

			_, err := cli.Put(ctx, key, `{"v":1}`)
			require.NoError(t, err)

			got, err := cli.Get(ctx, key)
			require.NoError(t, err)
			require.Len(t, got.Kvs, 1)
			assert.JSONEq(t, `{"v":1}`, string(got.Kvs[0].GetValue()))

			txn, err := cli.Txn(ctx).
				If(clientv3.Compare(clientv3.Version(key), ">", 0)).
				Then(clientv3.OpPut(key, `{"v":2}`), clientv3.OpGet(key)).
				Commit()
			require.NoError(t, err)
			assert.True(t, txn.Succeeded)

			select {
			case ev := <-wch:
				require.NoError(t, ev.Err())
				require.Len(t, ev.Events, 1)
				assert.JSONEq(t, `{"v":1}`, string(ev.Events[0].GetKv().GetValue()))
			case <-ctx.Done():
				t.Fatal("watch saw no event for the put")
			}

			lease, err := cli.Grant(ctx, 60)
			require.NoError(t, err)

			_, err = cli.Put(ctx, "/prod/leased.json", `{"l":1}`, clientv3.WithLease(lease.ID))
			require.NoError(t, err)

			_, err = cli.KeepAliveOnce(ctx, lease.ID)
			require.NoError(t, err)

			_, err = cli.Revoke(ctx, lease.ID)
			require.NoError(t, err)

			del, err := cli.Delete(ctx, key)
			require.NoError(t, err)
			assert.EqualValues(t, 1, del.Deleted)

			// Another namespace: the same refusal for both credentials.
			_, err = cli.Get(ctx, "/staging/api.json")
			require.ErrorIs(t, err, rpctypes.ErrPermissionDenied)

			_, err = cli.Put(ctx, "/staging/api.json", `{}`)
			require.ErrorIs(t, err, rpctypes.ErrPermissionDenied)

			_, err = cli.Delete(ctx, "/staging/api.json")
			require.ErrorIs(t, err, rpctypes.ErrPermissionDenied)

			_, err = cli.Txn(ctx).Then(clientv3.OpPut("/staging/api.json", `{}`)).Commit()
			require.ErrorIs(t, err, rpctypes.ErrPermissionDenied)

			require.ErrorIs(t, watchErr(ctx, cli, "/staging/api.json"), rpctypes.ErrPermissionDenied)
		})
	}
}

// etcdOp is one etcd call against namespace ns, made by the client under test.
// leaseID is a live lease granted by someone else, for keep-alive and revoke.
type etcdOp struct {
	name string
	call func(ctx context.Context, cli *clientv3.Client, ns string, leaseID clientv3.LeaseID) error
}

var patScopeOps = []etcdOp{
	{name: "range", call: func(ctx context.Context, cli *clientv3.Client, ns string, _ clientv3.LeaseID) error {
		_, err := cli.Get(ctx, "/"+ns+"/", clientv3.WithPrefix())

		return err
	}},
	{name: "put", call: func(ctx context.Context, cli *clientv3.Client, ns string, _ clientv3.LeaseID) error {
		_, err := cli.Put(ctx, "/"+ns+"/scope.json", `{"s":1}`)

		return err
	}},
	{name: "delete range", call: func(ctx context.Context, cli *clientv3.Client, ns string, _ clientv3.LeaseID) error {
		_, err := cli.Delete(ctx, "/"+ns+"/db.json")

		return err
	}},
	{name: "txn read", call: func(ctx context.Context, cli *clientv3.Client, ns string, _ clientv3.LeaseID) error {
		_, err := cli.Txn(ctx).Then(clientv3.OpGet("/" + ns + "/api.json")).Commit()

		return err
	}},
	{name: "txn write", call: func(ctx context.Context, cli *clientv3.Client, ns string, _ clientv3.LeaseID) error {
		_, err := cli.Txn(ctx).
			If(clientv3.Compare(clientv3.Version("/"+ns+"/api.json"), ">", 0)).
			Then(clientv3.OpPut("/"+ns+"/api.json", `{"t":1}`)).
			Commit()

		return err
	}},
	{name: "watch", call: func(ctx context.Context, cli *clientv3.Client, ns string, _ clientv3.LeaseID) error {
		return watchErr(ctx, cli, "/"+ns+"/", clientv3.WithPrefix())
	}},
	{name: "lease grant", call: func(ctx context.Context, cli *clientv3.Client, _ string, _ clientv3.LeaseID) error {
		_, err := cli.Grant(ctx, 60)

		return err
	}},
	{
		name: "lease keepalive",
		call: func(ctx context.Context, cli *clientv3.Client, _ string, id clientv3.LeaseID) error {
			_, err := cli.KeepAliveOnce(ctx, id)

			return err
		},
	},
	{name: "lease revoke", call: func(ctx context.Context, cli *clientv3.Client, _ string, id clientv3.LeaseID) error {
		_, err := cli.Revoke(ctx, id)

		return err
	}},
	{
		name: "full keyspace range",
		call: func(ctx context.Context, cli *clientv3.Client, _ string, _ clientv3.LeaseID) error {
			_, err := cli.Get(ctx, "", clientv3.WithPrefix())

			return err
		},
	},
}

// TestIntegration_EtcdPAT_Scope checks that a PAT gets its owner's current
// rights narrowed by its scope: every etcd API in patScopeOps is called on the
// target namespace, and exactly the listed ones are refused with
// "permission denied".
func TestIntegration_EtcdPAT_Scope(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		perms  []itest.GroupPerm
		scope  domain.PATScope
		target string
		denied []string
	}{
		{
			name:   "unscoped, owner writes the namespace",
			perms:  itest.NamespacePerms(patOwnerGroup, readWrite, "prod"),
			target: "prod",
			denied: []string{"full keyspace range"},
		},
		{
			name:   "unscoped, owner cannot access the namespace",
			perms:  itest.NamespacePerms(patOwnerGroup, readWrite, "dev"),
			target: "prod",
			denied: []string{
				"range", "put", "delete range", "txn read", "txn write", "watch", "full keyspace range",
			},
		},
		{
			name:   "unscoped, owner only reads",
			perms:  itest.NamespacePerms(patOwnerGroup, []domain.Action{domain.ActionRead}, "prod"),
			target: "prod",
			denied: []string{
				"put", "delete range", "txn write",
				"lease grant", "lease keepalive", "lease revoke", "full keyspace range",
			},
		},
		{
			name:   "read-only scope",
			perms:  itest.NamespacePerms(patOwnerGroup, readWrite, "prod"),
			scope:  domain.PATScope{ReadOnly: true},
			target: "prod",
			denied: []string{
				"put", "delete range", "txn write",
				"lease grant", "lease keepalive", "lease revoke", "full keyspace range",
			},
		},
		{
			name:   "scope narrowed to another namespace",
			perms:  itest.NamespacePerms(patOwnerGroup, readWrite, "prod", "dev"),
			scope:  domain.PATScope{Namespaces: []string{"dev"}},
			target: "prod",
			denied: []string{
				"range", "put", "delete range", "txn read", "txn write", "watch", "full keyspace range",
			},
		},
		{
			name:   "scope narrowed to the namespace",
			perms:  itest.NamespacePerms(patOwnerGroup, readWrite, "prod", "dev"),
			scope:  domain.PATScope{Namespaces: []string{"prod"}},
			target: "prod",
			denied: []string{"full keyspace range"},
		},
		{
			name:   "owner writes every namespace, unscoped",
			perms:  itest.NamespacePerms(patOwnerGroup, readWrite, domain.DomainAll),
			target: "prod",
		},
		{
			name:   "owner writes every namespace, scope narrowed",
			perms:  itest.NamespacePerms(patOwnerGroup, readWrite, domain.DomainAll),
			scope:  domain.PATScope{Namespaces: []string{"prod"}},
			target: "prod",
			denied: []string{"full keyspace range"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			addr := s.StartEtcdWithAuth(t)
			seedPATOwner(t, s, tt.perms)
			pat := s.IssuePAT(t, patOwnerEmail, tt.scope)
			_, adminRaw := seedToken(t, s, "ci-admin", "elara_pat-scope-admin", []string{"*"})

			admin, err := newAuthClient(t, clientv3.Config{Endpoints: []string{addr}, Token: adminRaw})
			require.NoError(t, err)

			cli := mustLogin(t, addr, etcdCredential{user: patOwnerEmail, password: pat.Secret})

			denied := make(map[string]bool, len(tt.denied))
			for _, op := range tt.denied {
				denied[op] = true
			}

			for _, op := range patScopeOps {
				// A fresh lease per op: a revoke that is allowed ends it.
				lease, err := admin.Grant(t.Context(), 60)
				require.NoError(t, err)

				err = op.call(t.Context(), cli, tt.target, lease.ID)
				if denied[op.name] {
					require.ErrorIsf(t, err, rpctypes.ErrPermissionDenied, "op %q", op.name)

					continue
				}

				require.NoErrorf(t, err, "op %q", op.name)
			}
		})
	}
}

// TestIntegration_EtcdPAT_Lifecycle checks that a PAT follows its owner while
// a service Token issued by the same owner does not: after each change the
// PAT's next request fails as listed, and the token keeps working.
func TestIntegration_EtcdPAT_Lifecycle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(t *testing.T, s *itest.Suite, pat itest.IssuedPAT)
		// errIs is what the logged-in PAT client gets on its next request.
		errIs error
		// rawErrIs is what one call carrying the PAT as its token gets. It
		// pins the per-call answer: clientv3 logs in again after an invalid
		// token, so errIs shows the re-login's result instead.
		rawErrIs error
		// loginErrIs is what a fresh PAT login gets; nil means it logs in.
		loginErrIs error
	}{
		{
			name: "owner removed from the group: rights shrink",
			change: func(t *testing.T, s *itest.Suite, _ itest.IssuedPAT) {
				t.Helper()

				s.RemoveFromGroup(t, patOwnerEmail, patOwnerGroup)
			},
			errIs:    rpctypes.ErrPermissionDenied,
			rawErrIs: rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name: "pat revoked by its owner",
			change: func(t *testing.T, s *itest.Suite, pat itest.IssuedPAT) {
				t.Helper()

				require.NoError(t, s.Services.PAT.RevokeMine(t.Context(), s.UserInfo(t, patOwnerEmail), pat.ID))
			},
			errIs:      rpctypes.ErrAuthFailed,
			rawErrIs:   rpctypes.ErrGRPCInvalidAuthToken,
			loginErrIs: rpctypes.ErrAuthFailed,
		},
		{
			name: "owner deactivated",
			change: func(t *testing.T, s *itest.Suite, _ itest.IssuedPAT) {
				t.Helper()

				owner := s.UserInfo(t, patOwnerEmail)
				_, err := s.Services.User.Deactivate(
					t.Context(),
					s.UserInfo(t, itest.DefaultPersonas["admin"].Email),
					uuid.MustParse(owner.UserID),
				)
				require.NoError(t, err)
			},
			errIs:      rpctypes.ErrAuthFailed,
			rawErrIs:   rpctypes.ErrGRPCInvalidAuthToken,
			loginErrIs: rpctypes.ErrAuthFailed,
		},
		{
			// Deactivate above also revokes the owner's PATs. This case leaves
			// the PAT live and changes only the status, so the per-request
			// owner check is what refuses it.
			name: "owner status deactivated without the revoke cascade",
			change: func(t *testing.T, s *itest.Suite, _ itest.IssuedPAT) {
				t.Helper()

				owner, err := s.Adapters.AuthUsers.GetByEmail(t.Context(), patOwnerEmail)
				require.NoError(t, err)

				owner.Status = domain.UserStatusDeactivated
				require.NoError(t, s.Adapters.AuthUsers.Update(t.Context(), owner))
			},
			errIs:      rpctypes.ErrAuthFailed,
			rawErrIs:   rpctypes.ErrGRPCInvalidAuthToken,
			loginErrIs: rpctypes.ErrAuthFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			addr := s.StartEtcdWithAuth(t)
			seedPATOwner(t, s, itest.NamespacePerms(patOwnerGroup, readWrite, "prod"))
			pat := s.IssuePAT(t, patOwnerEmail, domain.PATScope{})
			tokenUser, tokenRaw := seedIssuedToken(t, s, patOwnerEmail)

			patCli := mustLogin(t, addr, etcdCredential{user: patOwnerEmail, password: pat.Secret})
			tokenCli := mustLogin(t, addr, etcdCredential{user: tokenUser, password: tokenRaw})

			_, err := patCli.Get(t.Context(), "/prod/api.json")
			require.NoError(t, err)
			require.NoError(t, rawRange(t, addr, pat.Secret, "/prod/api.json"))

			tt.change(t, s, pat)

			require.ErrorIs(t, rawRange(t, addr, pat.Secret, "/prod/api.json"), tt.rawErrIs)

			_, err = patCli.Get(t.Context(), "/prod/api.json")
			require.ErrorIs(t, err, tt.errIs)

			_, err = loginClient(t, addr, etcdCredential{user: patOwnerEmail, password: pat.Secret})
			if tt.loginErrIs != nil {
				require.ErrorIs(t, err, tt.loginErrIs)
			} else {
				require.NoError(t, err)
			}

			// The owner's service token is not the owner's: it keeps working.
			_, err = tokenCli.Put(t.Context(), "/prod/api.json", `{"token":"alive"}`)
			require.NoError(t, err)
		})
	}
}

// seedIssuedToken stores a writer token on prod issued by issuer and returns
// its Username and raw secret.
func seedIssuedToken(t *testing.T, s *itest.Suite, issuer string) (string, string) {
	t.Helper()

	const raw = "elara_pat-lifecycle-token"

	tok := &domain.Token{
		ID:         uuid.New().String(),
		IssuedBy:   issuer,
		Name:       "issued-by-pat-owner",
		Username:   "ci-issued",
		TokenHash:  token.HashRawToken(raw),
		Namespaces: []string{"prod"},
		Role:       domain.RoleWriter,
		CreatedAt:  time.Now().UTC(),
	}
	require.NoError(t, tok.Validate())
	require.NoError(t, s.Adapters.AuthTokens.Create(t.Context(), tok))

	return tok.Username, raw
}

// TestIntegration_EtcdPAT_Login checks the user name and password pair of a
// PAT login. Each case first logs in with the right pair, so the PAT is shown
// to work before the case's own pair is tried.
func TestIntegration_EtcdPAT_Login(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		cred  func(t *testing.T, s *itest.Suite, secret string) etcdCredential
		errIs error
	}{
		{
			name: "owner email in another letter case",
			cred: func(_ *testing.T, _ *itest.Suite, secret string) etcdCredential {
				return etcdCredential{user: "PAT-Owner@Example.COM", password: secret}
			},
		},
		{
			name: "another user's email",
			cred: func(_ *testing.T, _ *itest.Suite, secret string) etcdCredential {
				return etcdCredential{user: itest.DefaultPersonas["devops"].Email, password: secret}
			},
			errIs: rpctypes.ErrAuthFailed,
		},
		{
			name: "unknown pat",
			cred: func(t *testing.T, _ *itest.Suite, _ string) etcdCredential {
				t.Helper()

				raw, _, err := domain.NewPATSecret()
				require.NoError(t, err)

				return etcdCredential{user: patOwnerEmail, password: raw}
			},
			errIs: rpctypes.ErrAuthFailed,
		},
		{
			name: "expired pat",
			cred: func(t *testing.T, s *itest.Suite, _ string) etcdCredential {
				t.Helper()

				return etcdCredential{user: patOwnerEmail, password: s.StoreExpiredPAT(t, patOwnerEmail)}
			},
			errIs: rpctypes.ErrAuthFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			addr := s.StartEtcdWithAuth(t)
			seedPATOwner(t, s, itest.NamespacePerms(patOwnerGroup, readWrite, "prod"))
			secret := s.IssuePAT(t, patOwnerEmail, domain.PATScope{}).Secret

			mustLogin(t, addr, etcdCredential{user: patOwnerEmail, password: secret})

			cli, err := loginClient(t, addr, tt.cred(t, s, secret))
			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			require.NoError(t, err)

			_, err = cli.Put(t.Context(), "/prod/login.json", `{"ok":true}`)
			require.NoError(t, err)
		})
	}
}

// TestIntegration_EtcdPAT_DisabledByConfig boots the etcd port from a
// configuration in which users cannot issue PATs although client auth is on.
// A PAT issued earlier is then refused at Login and on every call, while a
// service token keeps working.
func TestIntegration_EtcdPAT_DisabledByConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		uiEnabled bool
		uiType    domain.AuthType
	}{
		{name: "ui auth type none", uiEnabled: true, uiType: domain.AuthTypeNone},
		{name: "ui auth disabled", uiEnabled: false, uiType: domain.AuthTypeBasicAuth},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			seedPATOwner(t, s, itest.NamespacePerms(patOwnerGroup, readWrite, "prod"))
			secret := s.IssuePAT(t, patOwnerEmail, domain.PATScope{}).Secret
			tokenUser, tokenRaw := seedIssuedToken(t, s, patOwnerEmail)

			addr := s.StartEtcdWithUIAuth(t, tt.uiEnabled, tt.uiType)

			_, err := loginClient(t, addr, etcdCredential{user: patOwnerEmail, password: secret})
			require.ErrorIs(t, err, rpctypes.ErrAuthFailed)

			require.ErrorIs(t, rawRange(t, addr, secret, "/prod/api.json"), rpctypes.ErrGRPCInvalidAuthToken)

			tokenCli := mustLogin(t, addr, etcdCredential{user: tokenUser, password: tokenRaw})
			_, err = tokenCli.Get(t.Context(), "/prod/api.json")
			require.NoError(t, err)
		})
	}
}
