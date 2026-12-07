package etcdauth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// RolePermissions returns the key permissions of the role (group) name: one
// per namespace the group can read or write, plus one for the whole key space
// when it holds a permission on every namespace. A write permission is
// READWRITE and absorbs a read on the same keys. Permissions on anything but
// namespaces (users, groups, tokens, …) have no etcd equivalent and are left
// out. An unknown group fails with domain.ErrNotFound.
func (s *Service) RolePermissions(ctx context.Context, name string) ([]RolePermission, error) {
	err := s.txm.WithReadTx(ctx, func(ctx context.Context) error {
		_, err := s.groups.Get(ctx, name)

		return err
	})
	if errors.Is(err, storage.ErrResourceNotFound) || errors.Is(err, domain.ErrNotFound) {
		return nil, fmt.Errorf("etcd auth: role %q: %w", name, domain.ErrNotFound)
	}

	if err != nil {
		return nil, fmt.Errorf("etcd auth: get group: %w", err)
	}

	// The rules live in Casbin, outside the read transaction: a group deleted
	// after the check above answers no permissions rather than NotFound. The
	// window is harmless for a read-only view, so it is left open.
	return keyPermissions(s.access.GroupPermissions(name)), nil
}

// keyPermissions maps group permission rules to etcd key permissions, merged
// per key range and sorted: the whole key space first, then by namespace.
func keyPermissions(rules []domain.Permission) []RolePermission {
	// Keyed by the range alone (Write always false); the value is whether any
	// rule on that range writes.
	byRange := make(map[RolePermission]bool)

	for _, rule := range rules {
		perm, ok := keyPermission(rule)
		if !ok {
			continue
		}

		key := RolePermission{Namespace: perm.Namespace, AllNamespaces: perm.AllNamespaces}
		byRange[key] = byRange[key] || perm.Write
	}

	out := make([]RolePermission, 0, len(byRange))
	for perm, write := range byRange {
		perm.Write = write
		out = append(out, perm)
	}

	slices.SortFunc(out, func(a, b RolePermission) int {
		if a.AllNamespaces != b.AllNamespaces {
			if a.AllNamespaces {
				return -1
			}

			return 1
		}

		return strings.Compare(a.Namespace, b.Namespace)
	})

	return out
}

// keyPermission maps one rule, reporting false for a rule with no etcd key
// equivalent. Object and action matching are domain.ObjectGrants and
// domain.ActionGrants — the rules Casbin enforces with — so the role
// describes exactly what the group can do.
func keyPermission(rule domain.Permission) (RolePermission, bool) {
	if !domain.ObjectGrants(rule.Object, domain.ObjectNamespace) {
		return RolePermission{}, false
	}

	var perm RolePermission

	switch {
	case domain.ActionGrants(rule.Action, domain.ActionWrite):
		perm.Write = true
	case domain.ActionGrants(rule.Action, domain.ActionRead):
	default:
		return RolePermission{}, false
	}

	if rule.Domain == domain.DomainAll {
		perm.AllNamespaces = true

		return perm, true
	}

	ns, ok := domain.NamespaceFromResource(rule.Domain)
	if !ok {
		return RolePermission{}, false
	}

	perm.Namespace = ns

	return perm, true
}
