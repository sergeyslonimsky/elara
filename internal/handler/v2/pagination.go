package v2

import (
	"fmt"

	"connectrpc.com/connect"

	"github.com/sergeyslonimsky/elara/internal/domain"
	commonv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/common/v1"
)

const (
	// maxPaginationLimit caps the number of items a single list call can return.
	// Chosen to bound memory/bandwidth for a single response even if the client
	// requests something absurd.
	maxPaginationLimit = 10_000

	// maxPaginationOffset caps the number of items a client can skip. Offsets
	// beyond this point are never useful in practice and typically indicate an
	// application defect or abusive caller.
	maxPaginationOffset = 1_000_000
)

// NormalizeLimit validates and clamps a client-supplied page limit.
//
// Returns an InvalidArgument ConnectRPC error when the limit is negative or
// larger than maxPaginationLimit. Zero is treated as "unspecified" and caller
// decides the default.
func NormalizeLimit(limit int32) (int, error) {
	if limit < 0 {
		return 0, connect.NewError(
			connect.CodeInvalidArgument,
			domain.NewValidationError("limit", "must be non-negative"),
		)
	}

	if limit > maxPaginationLimit {
		return 0, connect.NewError(
			connect.CodeInvalidArgument,
			domain.NewValidationError("limit", "exceeds maximum allowed"),
		)
	}

	return int(limit), nil
}

// NormalizeOffset validates a client-supplied page offset.
func NormalizeOffset(offset int32) (int, error) {
	if offset < 0 {
		return 0, connect.NewError(
			connect.CodeInvalidArgument,
			domain.NewValidationError("offset", "must be non-negative"),
		)
	}

	if offset > maxPaginationOffset {
		return 0, connect.NewError(
			connect.CodeInvalidArgument,
			domain.NewValidationError("offset", "exceeds maximum allowed"),
		)
	}

	return int(offset), nil
}

// PageParams validates the client's pagination window and pairs it with sort.
// A nil p yields a zero window, which the usecase replaces with its defaults.
func PageParams(p *commonv1.PaginationRequest, sort domain.SortParams) (domain.PageParams, error) {
	limit, err := NormalizeLimit(p.GetLimit())
	if err != nil {
		return domain.PageParams{}, fmt.Errorf("normalize limit: %w", err)
	}

	offset, err := NormalizeOffset(p.GetOffset())
	if err != nil {
		return domain.PageParams{}, fmt.Errorf("normalize offset: %w", err)
	}

	return domain.PageParams{Limit: limit, Offset: offset, Sort: sort}, nil
}

// PageResponse describes the window a list response holds.
func PageResponse[T any](p domain.Page[T]) *commonv1.PaginationResponse {
	return &commonv1.PaginationResponse{
		Total:  int32(p.Total),
		Limit:  int32(p.Limit),
		Offset: int32(p.Offset),
	}
}
