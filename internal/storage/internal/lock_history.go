package internal

import (
	"time"
	"unicode/utf8"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// LockHistoryEntry is the per-resource lock event row stored in the
// lock_history bucket. Keyed by (namespace, path, seq).
type LockHistoryEntry struct {
	Type      int       `json:"type"`
	Timestamp time.Time `json:"timestamp"`
}

// ChangelogEntry is the global changelog row stored in lock_changelog
// (and content changelog) buckets. Keyed by sequence revision.
//
// Path and Namespace are JSON strings, which replace bytes that are not valid
// UTF-8 with U+FFFD, so two distinct etcd keys can share them. RawPath and
// RawNamespace hold the exact bytes for such a key; see SetKey and Key.
type ChangelogEntry struct {
	Type      int       `json:"type"`
	Path      string    `json:"path"`
	Namespace string    `json:"namespace"`
	Version   int64     `json:"version"`
	Timestamp time.Time `json:"timestamp"`

	RawPath      []byte `json:"raw_path,omitempty"`
	RawNamespace []byte `json:"raw_namespace,omitempty"`
}

// SetKey names ref as the key the entry records, keeping its exact bytes
// when the JSON strings cannot.
func (e *ChangelogEntry) SetKey(ref domain.KeyRef) {
	e.Namespace, e.Path = ref.Namespace, ref.Path
	e.RawNamespace, e.RawPath = nil, nil

	if !utf8.ValidString(ref.Namespace) {
		e.RawNamespace = []byte(ref.Namespace)
	}

	if !utf8.ValidString(ref.Path) {
		e.RawPath = []byte(ref.Path)
	}
}

// Key returns the key the entry records, byte for byte when SetKey kept the
// exact bytes. An entry written before the raw fields existed returns its
// strings, which may have lost bytes; callers that act on the key must check
// it names a record that exists.
func (e *ChangelogEntry) Key() domain.KeyRef {
	ref := domain.KeyRef{Namespace: e.Namespace, Path: e.Path}

	if e.RawNamespace != nil {
		ref.Namespace = string(e.RawNamespace)
	}

	if e.RawPath != nil {
		ref.Path = string(e.RawPath)
	}

	return ref
}
