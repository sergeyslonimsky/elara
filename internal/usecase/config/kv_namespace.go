package config

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// ensureNamespaceRegistered adds namespace to the namespace registry when an
// etcd write is the first to use it.
//
// The etcd wire protocol has no notion of a namespace: any key prefix is
// writable. Elara keeps keys and the namespace registry in separate buckets,
// and the UI lists namespaces from the registry only, so without this step a
// Put to a fresh prefix stores keys every etcd client can read but no operator
// can see. Registering inside the caller's transaction means a failed write
// rolls the registration back with it.
//
// A prefix the registry cannot hold is left unregistered and the write still
// proceeds, since rejecting it would break etcd compatibility: a name the
// domain refuses (see domain.ValidateNamespaceName — "*", "." and "..", invalid
// UTF-8) or one the storage refuses as too long. Every other prefix is
// registered (ADR 0005).
func (s *Service) ensureNamespaceRegistered(ctx context.Context, namespace string) error {
	now := time.Now()
	ns := &domain.Namespace{Name: namespace, CreatedAt: now, UpdatedAt: now}

	if !registrable(ns) {
		return nil
	}

	_, err := s.namespaceProvider.Get(ctx, namespace)
	if err == nil {
		return nil
	}

	if !errors.Is(err, storage.ErrResourceNotFound) {
		return fmt.Errorf("get namespace: %w", err)
	}

	if err := s.namespaceProvider.Create(ctx, ns); err != nil {
		if domain.IsValidationError(err) {
			return nil
		}

		return fmt.Errorf("register namespace: %w", err)
	}

	return nil
}

// registrable reports whether ns can be stored in the namespace registry.
func registrable(ns *domain.Namespace) bool {
	return ns.Validate() == nil
}
