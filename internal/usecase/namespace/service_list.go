package namespace

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
)

type ListParams struct {
	domain.PageParams

	Query string
}

// List returns namespaces the authenticated caller can read, with per-item
// CanRead/CanWrite flags for the UI.
//
// Filtering happens at the repository: the caller's effective namespace set
// (from PDP.EffectiveDomains) is translated into a NamespaceFilter — no
// post-fetch pdp.Has loop. An empty effective set returns an empty list, not
// an error (EL-4 §7 acceptance: empty responses → empty list, not 403).
func (s *Service) List(ctx context.Context, params ListParams) (*domain.Page[*domain.Namespace], error) {
	info, err := authctx.AuthInfoFromContext(ctx)
	if err != nil {
		return nil, domain.ErrUnauthorized
	}

	page := params.WithDefaults()

	scope := s.pdp.EffectiveNamespaces(info.UserID, domain.ActionRead)
	if scope.IsEmpty() {
		empty := domain.EmptyPage[*domain.Namespace](page)

		return &empty, nil
	}

	filter := domain.NamespaceFilter{
		Names:    scope.Explicit,
		Wildcard: scope.Wildcard,
		Search:   params.Query,
	}

	namespaces, total, err := s.store.List(ctx, filter, page)
	if err != nil {
		return nil, fmt.Errorf("list namespaces: %w", err)
	}

	if err := s.populateConfigCounts(ctx, namespaces); err != nil {
		return nil, err
	}

	s.annotatePermissions(info.UserID, namespaces)

	return &domain.Page[*domain.Namespace]{
		Items:  namespaces,
		Total:  total,
		Limit:  page.Limit,
		Offset: page.Offset,
	}, nil
}

// annotatePermissions fills CanRead/CanWrite from the caller's perspective.
// CanRead is implicitly true (the list is already scoped to readable
// namespaces); CanWrite gates the "Import here" action and requires
// config/write on the namespace.
func (s *Service) annotatePermissions(callerID string, namespaces []*domain.Namespace) {
	for _, ns := range namespaces {
		ns.CanRead = true
		ns.CanWrite = s.pdp.HasNamespace(callerID, ns.Name, domain.ActionWrite)
	}
}
