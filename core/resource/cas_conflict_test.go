package resource_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
)

func TestIsTransientCASConflict(t *testing.T) {
	yes := []struct {
		name string
		err  error
	}{
		{"envelope conflict on meta/revision", &envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision", Detail: "concurrent modification"}},
		{"wrapped envelope conflict on meta/revision", fmt.Errorf("txn: %w", &envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision", Detail: "revision mismatch"})},
		{"patch conflict on meta/revision", &patch.Error{Kind: patch.Conflict, Path: "meta/revision", Detail: "test value mismatch"}},
		{"wrapped patch conflict on meta/revision", fmt.Errorf("patchStatus: %w", &patch.Error{Kind: patch.Conflict, Path: "meta/revision", Detail: "test value mismatch"})},
	}
	for _, tc := range yes {
		t.Run("true/"+tc.name, func(t *testing.T) {
			if !resource.IsTransientCASConflict(tc.err) {
				t.Fatalf("IsTransientCASConflict(%v) = false, want true", tc.err)
			}
		})
	}

	no := []struct {
		name string
		err  error
	}{
		{"nil", nil},
		{"plain error", errors.New("conflict")},
		{"envelope conflict without path", &envelope.Error{Kind: envelope.ErrConflict, Detail: "no path"}},
		{"envelope conflict wrong path", &envelope.Error{Kind: envelope.ErrConflict, Path: "spec/replicas"}},
		{"envelope forbidden", &envelope.Error{Kind: envelope.ErrForbidden, Path: "meta/revision"}},
		{"envelope malformed", &envelope.Error{Kind: envelope.ErrMalformed, Path: "meta/revision"}},
		{"patch conflict on spec field", &patch.Error{Kind: patch.Conflict, Path: "spec/replicas", Detail: "test value mismatch"}},
		{"patch conflict on status field", &patch.Error{Kind: patch.Conflict, Path: "status/phase", Detail: "test value mismatch"}},
		{"patch forbidden on meta/revision", &patch.Error{Kind: patch.Forbidden, Path: "meta/revision"}},
		{"ownership K201", &ownership.Error{Code: ownership.CodeOwnershipConflict, Path: "spec/template/image"}},
		{"ownership K202", &ownership.Error{Code: ownership.CodeStructureConflict, Path: "spec/template"}},
		{"ownership K203", &ownership.Error{Code: ownership.CodeExternalDrift}},
		{"ownership K204", &ownership.Error{Code: ownership.CodeMigrationRequired}},
		{"ownership K206", &ownership.Error{Code: ownership.CodeUnownedValueConflict}},
		{"ownership K401", &ownership.Error{Code: ownership.CodePolicyDenied}},
		{"ownership K101", &ownership.Error{Code: ownership.CodeInvalidInput}},
		{"ownership K102", &ownership.Error{Code: ownership.CodeEmptyRecordNotSupported}},
		{"ownership K502", &ownership.Error{Code: ownership.CodeIndeterminateOutcome}},
		{"resource ErrExists", resource.ErrExists},
		{"resource ErrNotFound", resource.ErrNotFound},
		{"tenant ErrTerminating", tenant.ErrTerminating},
		{"tenant ErrFenced", tenant.ErrFenced},
		{"refs ErrKind", &refs.Error{Kind: refs.ErrKind}},
		{"refs ErrNotFound", &refs.Error{Kind: refs.ErrNotFound}},
	}
	for _, tc := range no {
		t.Run("false/"+tc.name, func(t *testing.T) {
			if resource.IsTransientCASConflict(tc.err) {
				t.Fatalf("IsTransientCASConflict(%v) = true, want false", tc.err)
			}
		})
	}
}
