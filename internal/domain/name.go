package domain

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var canonicalNameRegex = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

const (
	maxCanonicalNameLen = 63 // DNS-1123 label limit (RFC 1123 §2.1)
	maxDisplayNameLen   = 128
)

func ValidateCanonicalName(field, value string) error {
	if value == "" {
		return NewValidationError(field, field+" is required")
	}

	if len(value) > maxCanonicalNameLen {
		return NewValidationError(
			field,
			fmt.Sprintf("%s must be at most %d characters", field, maxCanonicalNameLen),
		)
	}

	if !canonicalNameRegex.MatchString(value) {
		return NewValidationError(
			field,
			field+" must be a valid DNS-1123 label (lowercase alphanumeric and hyphens, starting/ending with alphanumeric)",
		)
	}

	return nil
}

// ValidateNamespaceName checks a value that names a namespace: a namespace's
// own name, a service token's namespaces, a PAT's scope. A namespace is the
// first segment of an etcd key, and etcd clients choose it, so the rule is
// what such a segment can hold rather than a naming style (ADR 0005). Every
// refusal below prevents a concrete failure:
//   - empty, or containing '/': the first '/' of a key ends its namespace, so
//     such a name cannot round-trip through a key (DecodeKey);
//   - containing NUL: storage joins namespace and path with NUL;
//   - invalid UTF-8: names travel as proto3 strings, which must be UTF-8, and
//     one such name would make every namespace listing fail to marshal;
//   - exactly "*": that is DomainAll, the wildcard of every RBAC check;
//   - exactly "." or "..": browsers resolve such URL path segments, even
//     percent-encoded, so the web UI could never open them.
//
// Anything else is a valid name: upper case, spaces (also at the edges),
// punctuation, any Unicode. Names compare byte for byte. The length is bounded
// by the storage backend, not here.
func ValidateNamespaceName(field, value string) error {
	switch {
	case value == "":
		return NewValidationError(field, field+" is required")
	case strings.ContainsRune(value, '/'):
		return NewValidationError(field, field+` must not contain "/"`)
	case strings.IndexByte(value, 0) >= 0:
		return NewValidationError(field, field+" must not contain NUL bytes")
	case !utf8.ValidString(value):
		return NewValidationError(field, field+" must be valid UTF-8")
	case value == DomainAll:
		return NewValidationError(field, field+` must not be "*", which means every namespace`)
	case value == "." || value == "..":
		return NewValidationError(field, field+` must not be "." or ".."`)
	default:
		return nil
	}
}
