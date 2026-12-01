package resource

import (
	"errors"

	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
)

// RevisionPath is the canonical envelope path for optimistic concurrency revision checks.
const RevisionPath = "meta/revision"

// IsTransientCASConflict reports whether err is a transient store CAS revision conflict
// on meta/revision (envelope.ErrConflict or patch.Conflict at path "meta/revision").
// Semantic ownership conflicts (K201-K206), non-revision patch test failures, ErrExists,
// tenant lifecycle errors, and all other errors return false.
func IsTransientCASConflict(err error) bool {
	if err == nil {
		return false
	}
	var ee *envelope.Error
	if errors.As(err, &ee) && ee.Kind == envelope.ErrConflict && ee.Path == RevisionPath {
		return true
	}
	var pe *patch.Error
	if errors.As(err, &pe) && pe.Kind == patch.Conflict && pe.Path == RevisionPath {
		return true
	}
	return false
}
