package token

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

type ListParams struct {
	domain.PageParams

	QueryParams []string
	IssuedBy    []string // optional narrow to specific issuers
	Namespaces  []string // optional narrow to tokens granting these namespaces
}

// List returns tokens the authenticated caller can see, scoped by the
// namespaces in which they hold (Token, Read).
//
// Token visibility is gated by Token:Read per namespace (NOT Namespace:Read);
// see EL-4 T9.6.
func (s *Service) List(
	ctx context.Context,
	user domain.AuthInfo,
	params ListParams,
) (*domain.Page[*domain.Token], error) {
	page := params.WithDefaults()

	scope := s.pdp.EffectiveDomains(user.UserID, domain.ObjectToken, domain.ActionRead)
	if scope.IsEmpty() {
		empty := domain.EmptyPage[*domain.Token](page)

		return &empty, nil
	}

	filter := domain.TokenFilter{
		NamespaceScopes: scope.Explicit,
		AnyNamespace:    scope.Wildcard,
		IssuedBy:        params.IssuedBy,
		Namespaces:      params.Namespaces,
		QueryParams:     params.QueryParams,
	}

	tokens, total, err := s.store.List(ctx, filter, page)
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}

	return &domain.Page[*domain.Token]{
		Items:  tokens,
		Total:  total,
		Limit:  page.Limit,
		Offset: page.Offset,
	}, nil
}
