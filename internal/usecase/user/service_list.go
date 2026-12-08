package user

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

// List returns users visible to the caller using a two-tier authorization
// model:
//
//  1. User:Read * (global) — full unfiltered list (subject to search/pagination).
//  2. Otherwise — derived through Group:Read: only users who belong to at
//     least one group the caller can read are returned. Unassigned users
//     are invisible in this mode.
//
// An empty result (neither User:Read * nor any Group:Read scope) is not
// an error; pagination returns an empty page.
func (s *Service) List(
	ctx context.Context,
	actor domain.AuthInfo,
	params ListParams,
) (*domain.Page[*domain.User], error) {
	page := params.WithDefaults()
	empty := domain.EmptyPage[*domain.User](page)
	filter := domain.UserFilter{Search: params.Query}

	// Fast path: global User:Read.
	if s.pdp.HasGlobal(actor.UserID, domain.ObjectUser, domain.ActionRead) {
		filter.AnyUser = true
	} else {
		groupScope := s.pdp.EffectiveDomains(actor.UserID, domain.ObjectGroup, domain.ActionRead)
		switch {
		case groupScope.Wildcard:
			filter.AnyUser = true
		case groupScope.IsEmpty():
			return &empty, nil
		default:
			userIDs := s.pap.MembersOfScope(groupScope)
			if len(userIDs) == 0 {
				return &empty, nil
			}
			filter.UserIDs = userIDs
		}
	}

	users, total, err := s.store.List(ctx, filter, page)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}

	return &domain.Page[*domain.User]{
		Items:  users,
		Total:  total,
		Limit:  page.Limit,
		Offset: page.Offset,
	}, nil
}
