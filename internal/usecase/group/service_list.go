package group

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// ListParams carries pagination, sort, and search options accepted by List.
type ListParams struct {
	domain.PageParams

	Query string
}

// List returns groups the authenticated caller can read.
//
// Filtering happens at the repository: the caller's effective group set
// (from PDP.EffectiveDomains for object=group action=read) is translated
// into a GroupFilter — no post-fetch pdp.Has loop. An empty effective set
// returns an empty list, not an error (EL-4 §7 acceptance: empty
// responses → empty list, not 403).
func (s *Service) List(
	ctx context.Context,
	user domain.AuthInfo,
	params ListParams,
) (*domain.Page[*domain.Group], error) {
	page := params.WithDefaults()

	scope := s.pdp.EffectiveDomains(user.UserID, domain.ObjectGroup, domain.ActionRead)
	if scope.IsEmpty() {
		empty := domain.EmptyPage[*domain.Group](page)

		return &empty, nil
	}

	filter := domain.GroupFilter{
		Names:    s.pap.GroupNamesFromScope(scope),
		Wildcard: scope.Wildcard,
		Search:   params.Query,
	}

	groups, total, err := s.store.List(ctx, filter, page)
	if err != nil {
		return nil, fmt.Errorf("list groups: %w", err)
	}

	// Members and permissions are not enriched on List — the response is the
	// metadata view only. Callers needing the full composed view fetch
	// individual groups through Get.

	return &domain.Page[*domain.Group]{
		Items:  groups,
		Total:  total,
		Limit:  page.Limit,
		Offset: page.Offset,
	}, nil
}
