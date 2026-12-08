//go:build integration

package integration_test

import (
	"context"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/sergeyslonimsky/elara/internal/di/service"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/usecase/token" //nolint:depguard // test seeding: a service token stored as the UI issues it
	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// TestIntegration_EtcdSnapshot_RestoresIntoFreshElara takes a snapshot the way
// etcdctl snapshot save does, with a superadmin's unscoped PAT, and restores it
// as Elara documents: the file less its 32-byte checksum becomes the database
// of a fresh Elara, which serves the key written before the snapshot.
//
// The save mirrors snapshot.SaveWithVersion (client/v3/snapshot), which is not
// vendored: SnapshotWithVersion copied to a file, accepted only when its size
// leaves the 32-byte checksum after whole 512-byte blocks.
func TestIntegration_EtcdSnapshot_RestoresIntoFreshElara(t *testing.T) {
	t.Parallel()

	const (
		key   = "/prod/snapshot.json"
		value = `{"restored":true}`
	)

	s := itest.New(t)
	addr := s.StartEtcdWithAuth(t)

	superadmin := itest.DefaultPersonas["admin"].Email
	cfg := clientv3.Config{
		Endpoints:   []string{addr},
		Username:    superadmin,
		Password:    s.IssuePAT(t, superadmin, domain.PATScope{}).Secret,
		DialTimeout: 5 * time.Second,
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)

	cli := newEtcdClient(t, cfg)
	_, err := cli.Put(ctx, key, value)
	require.NoError(t, err)

	resp, err := cli.SnapshotWithVersion(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Snapshot.Close() })
	assert.NotEmpty(t, resp.Version, "the stream carries the storage version")

	raw, err := io.ReadAll(resp.Snapshot)
	require.NoError(t, err)
	require.Greater(t, len(raw), sha256.Size)
	require.Equal(t, sha256.Size, len(raw)%512, "etcdctl accepts only size %% 512 == 32")

	db, checksum := raw[:len(raw)-sha256.Size], raw[len(raw)-sha256.Size:]
	sum := sha256.Sum256(db)
	require.Equal(t, sum[:], checksum, "the last 32 bytes are the sha256 of the rest")

	restoredDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(restoredDir, "elara.db"), db, 0o600))

	restored := startRestoredEtcd(t, s, restoredDir)

	got, err := restored.Get(ctx, key)
	require.NoError(t, err)
	require.Len(t, got.Kvs, 1)
	assert.Equal(t, value, string(got.Kvs[0].GetValue()))
}

// TestIntegration_EtcdSnapshot_Denied checks that every credential short of a
// superadmin's unscoped PAT is refused the snapshot.
func TestIntegration_EtcdSnapshot_Denied(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// seed returns the user and password the client logs in with.
		seed func(t *testing.T, s *itest.Suite) (string, string)
	}{
		{
			name: "service token writing every namespace",
			seed: func(t *testing.T, s *itest.Suite) (string, string) {
				t.Helper()

				const raw = "elara_snapshot-wildcard-secret"

				tok := &domain.Token{
					ID:         uuid.New().String(),
					IssuedBy:   itest.DefaultPersonas["admin"].Email,
					Name:       "ci",
					Username:   "ci-snapshot",
					TokenHash:  token.HashRawToken(raw),
					Namespaces: []string{"*"},
					Role:       domain.RoleWriter,
					CreatedAt:  time.Now().UTC(),
				}
				require.NoError(t, tok.Validate())
				require.NoError(t, s.Adapters.AuthTokens.Create(t.Context(), tok))

				return tok.Username, raw
			},
		},
		{
			name: "superadmin owner, namespace-narrowed pat",
			seed: func(t *testing.T, s *itest.Suite) (string, string) {
				t.Helper()

				email := itest.DefaultPersonas["admin"].Email

				return email, s.IssuePAT(t, email, domain.PATScope{Namespaces: []string{"prod"}}).Secret
			},
		},
		{
			name: "owner outside the superadmin group",
			seed: func(t *testing.T, s *itest.Suite) (string, string) {
				t.Helper()

				const (
					email = "snapshot-owner@example.com"
					group = "snapshot-owners"
				)

				s.AddPersona(t, email, group, itest.NamespacePerms(
					group, []domain.Action{domain.ActionRead, domain.ActionWrite}, "*",
				))

				return email, s.IssuePAT(t, email, domain.PATScope{}).Secret
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			addr := s.StartEtcdWithAuth(t)
			user, password := tt.seed(t, s)

			cli := newEtcdClient(t, clientv3.Config{
				Endpoints:   []string{addr},
				Username:    user,
				Password:    password,
				DialTimeout: 5 * time.Second,
			})

			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			t.Cleanup(cancel)

			// The login itself works: the refusal is the snapshot's.
			_, err := cli.Get(ctx, "/prod/api.json", clientv3.WithCountOnly())
			require.NoError(t, err)

			rc, err := cli.Snapshot(ctx)
			require.NoError(t, err)
			t.Cleanup(func() { _ = rc.Close() })

			n, err := io.Copy(io.Discard, rc)
			require.ErrorIs(t, err, rpctypes.ErrPermissionDenied)
			assert.Zero(t, n, "no byte of the database is sent")
		})
	}
}

// newEtcdClient connects with cfg and closes the client with the test.
func newEtcdClient(t *testing.T, cfg clientv3.Config) *clientv3.Client {
	t.Helper()

	cli, err := clientv3.New(cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })

	return cli
}

// startRestoredEtcd boots a fresh Elara on the database already in dataPath,
// with s's config otherwise, and returns a client of its etcd port. Unlike
// itest.New it seeds nothing: everything it serves comes from the file.
func startRestoredEtcd(t *testing.T, s *itest.Suite, dataPath string) *clientv3.Client {
	t.Helper()

	cfg := s.Config
	cfg.DataPath = dataPath

	ctx, cancel := context.WithCancel(t.Context())

	adapters, err := service.NewAdapters(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() {
		cancel()
		_ = adapters.Store.Close()
	})

	managers, err := service.NewManagers(ctx, cfg, adapters)
	require.NoError(t, err)

	services, err := service.NewServices(ctx, adapters, cfg, managers.Enforcer, managers.Sessions)
	require.NoError(t, err)

	restored := &itest.Suite{Adapters: adapters, Managers: managers, Services: services, Config: cfg}

	return restored.StartEtcd(t)
}
