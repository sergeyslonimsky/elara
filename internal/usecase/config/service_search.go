package config

import (
	"context"
	"fmt"
	"sort"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/util/sliceutil"
)

func (s *Service) Search(ctx context.Context, params SearchParams) (*domain.Page[*domain.ConfigSummary], error) {
	info, err := authctx.AuthInfoFromContext(ctx)
	if err != nil {
		return nil, domain.ErrUnauthorized
	}

	page := params.WithDefaults()

	scope := s.pdp.EffectiveNamespaces(info.UserID, domain.ActionRead)
	if scope.IsEmpty() {
		empty := domain.EmptyPage[*domain.ConfigSummary](page)

		return &empty, nil
	}

	// Fetch all matching results (bbolt is fast for this).
	results, err := s.storage.SearchByPath(ctx, params.Query, params.Namespace)
	if err != nil {
		return nil, fmt.Errorf("search configs: %w", err)
	}

	// Filter silently by namespace access. Allocate a fresh slice — sharing the
	// backing array of `results` would race with parallel sub-tests where the
	// store mock returns the same slice across calls.
	filtered := make([]*domain.ConfigSummary, 0, len(results))
	for _, r := range results {
		if scope.Contains(r.Namespace) {
			filtered = append(filtered, r)
		}
	}

	results = filtered

	// Sort.
	sortSummaries(results, params.Sort)

	return &domain.Page[*domain.ConfigSummary]{
		Items:  sliceutil.Paginate(results, page.Offset, page.Limit),
		Total:  len(results),
		Limit:  page.Limit,
		Offset: page.Offset,
	}, nil
}

func sortSummaries(summaries []*domain.ConfigSummary, params domain.SortParams) {
	sort.Slice(summaries, func(i, j int) bool {
		a, b := summaries[i], summaries[j]

		var less bool

		switch params.Field {
		case "modified":
			less = a.UpdatedAt.Before(b.UpdatedAt)
		default: // "name" or empty
			less = a.Path < b.Path
		}

		if params.Desc {
			return !less
		}

		return less
	})
}
