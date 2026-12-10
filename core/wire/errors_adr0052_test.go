package wire

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"

	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
)

func TestMapBackendErrorReadFailedAndPriorityPreservation(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantKind   ErrorKind
		wantCode   ownership.Code
	}{
		{
			name:       "ErrReadFailed wraps timeout -> 503 no code",
			err:        fmt.Errorf("%w: get o/core/workload/web: %w", resource.ErrReadFailed, rpctypes.ErrTimeout),
			wantStatus: http.StatusServiceUnavailable,
			wantKind:   KindUnavailable,
		},
		{
			name:       "ErrReadFailed wraps DeadlineExceeded -> 503 no code",
			err:        fmt.Errorf("%w: get o/core/workload/web: %w", resource.ErrReadFailed, context.DeadlineExceeded),
			wantStatus: http.StatusServiceUnavailable,
			wantKind:   KindUnavailable,
		},
		{
			name:       "ErrReadFailed wraps ErrCompacted (internal snapshot race) -> 503 no code",
			err:        fmt.Errorf("%w: get own/core/workload/web: %w", resource.ErrReadFailed, store.ErrCompacted),
			wantStatus: http.StatusServiceUnavailable,
			wantKind:   KindUnavailable,
		},
		{
			name:       "ErrReadFailed wraps ErrFutureRev -> 503 no code",
			err:        fmt.Errorf("%w: get o/core/workload/web: %w", resource.ErrReadFailed, store.ErrFutureRev),
			wantStatus: http.StatusServiceUnavailable,
			wantKind:   KindUnavailable,
		},
		{
			name:       "ErrReadFailed wraps ErrInvalidArgument -> 503 no code",
			err:        fmt.Errorf("%w: get o/core/workload/web: %w", resource.ErrReadFailed, store.ErrInvalidArgument),
			wantStatus: http.StatusServiceUnavailable,
			wantKind:   KindUnavailable,
		},
		{
			name:       "ErrReadFailed wraps ErrTooLarge (pre-Txn read) -> 503 no code",
			err:        fmt.Errorf("%w: get o/core/workload/web: %w", resource.ErrReadFailed, store.ErrTooLarge),
			wantStatus: http.StatusServiceUnavailable,
			wantKind:   KindUnavailable,
		},
		{
			name:       "unwrapped ErrCompacted (caller revision) -> 410",
			err:        fmt.Errorf("get o/core/workload/web: %w", store.ErrCompacted),
			wantStatus: http.StatusGone,
			wantKind:   KindGone,
		},
		{
			name:       "unwrapped ErrFutureRev (caller revision) -> 422",
			err:        fmt.Errorf("get o/core/workload/web: %w", store.ErrFutureRev),
			wantStatus: http.StatusUnprocessableEntity,
			wantKind:   KindUnprocessable,
		},
		{
			name:       "unwrapped ErrInvalidArgument (Txn exclusion / validation) -> 400",
			err:        store.ErrInvalidArgument,
			wantStatus: http.StatusBadRequest,
			wantKind:   KindBadRequest,
		},
		{
			name:       "unwrapped ErrTooLarge (Txn exclusion) -> 413",
			err:        store.ErrTooLarge,
			wantStatus: http.StatusRequestEntityTooLarge,
			wantKind:   KindTooLarge,
		},
		{
			name:       "watchcache.ErrTooOld beats ErrReadFailed -> 410",
			err:        fmt.Errorf("%w: %w", resource.ErrReadFailed, watchcache.ErrTooOld),
			wantStatus: http.StatusGone,
			wantKind:   KindGone,
		},
		{
			name:       "resource.ErrCorrupt beats ErrReadFailed -> 500",
			err:        fmt.Errorf("%w: %w", resource.ErrReadFailed, resource.ErrCorrupt),
			wantStatus: http.StatusInternalServerError,
			wantKind:   KindInternal,
		},
		{
			name:       "tenant.ErrCorruptRecord beats ErrReadFailed -> 500",
			err:        fmt.Errorf("%w: %w", resource.ErrReadFailed, tenant.ErrCorruptRecord),
			wantStatus: http.StatusInternalServerError,
			wantKind:   KindInternal,
		},
		{
			name:       "resource.ErrNotFound beats ErrReadFailed -> 404",
			err:        fmt.Errorf("%w: %w", resource.ErrReadFailed, resource.ErrNotFound),
			wantStatus: http.StatusNotFound,
			wantKind:   KindNotFound,
		},
		{
			name:       "tenant.ErrInvalidName beats ErrReadFailed -> 400",
			err:        fmt.Errorf("%w: %w", resource.ErrReadFailed, tenant.ErrInvalidName),
			wantStatus: http.StatusBadRequest,
			wantKind:   KindBadRequest,
		},
		{
			name:       "tenant.ErrNotRegistered beats ErrReadFailed -> 404",
			err:        fmt.Errorf("%w: %w", resource.ErrReadFailed, tenant.ErrNotRegistered),
			wantStatus: http.StatusNotFound,
			wantKind:   KindNotFound,
		},
		{
			name:       "tenant.ErrTerminating beats ErrReadFailed -> 409 conflict",
			err:        fmt.Errorf("%w: %w", resource.ErrReadFailed, tenant.ErrTerminating),
			wantStatus: http.StatusConflict,
			wantKind:   KindConflict,
		},
		{
			name:       "tenant.ErrFenced beats ErrReadFailed -> 409 conflict",
			err:        fmt.Errorf("%w: %w", resource.ErrReadFailed, tenant.ErrFenced),
			wantStatus: http.StatusConflict,
			wantKind:   KindConflict,
		},
		{
			name: "K502 with cause maps to 503 with K502",
			err: &ownership.Error{
				Code:   ownership.CodeIndeterminateOutcome,
				Detail: "indeterminate transaction outcome",
				Cause:  rpctypes.ErrLeaderChanged,
			},
			wantStatus: http.StatusServiceUnavailable,
			wantKind:   KindUnavailable,
			wantCode:   ownership.CodeIndeterminateOutcome,
		},
		{
			name: "K502 beats wrapped sentinel cause",
			err: &ownership.Error{
				Code:   ownership.CodeIndeterminateOutcome,
				Detail: "indeterminate transaction outcome",
				Cause:  store.ErrCompacted,
			},
			wantStatus: http.StatusServiceUnavailable,
			wantKind:   KindUnavailable,
			wantCode:   ownership.CodeIndeterminateOutcome,
		},
		{
			name:       "K202 maps to 409 KindConflict",
			err:        &ownership.Error{Code: ownership.CodeStructureConflict, Detail: "structure conflict"},
			wantStatus: http.StatusConflict,
			wantKind:   KindConflict,
			wantCode:   ownership.CodeStructureConflict,
		},
		{
			name:       "K204 maps to 409 KindConflict",
			err:        &ownership.Error{Code: ownership.CodeMigrationRequired, Detail: "migration required"},
			wantStatus: http.StatusConflict,
			wantKind:   KindConflict,
			wantCode:   ownership.CodeMigrationRequired,
		},
		{
			name:       "tenant.ErrFenced maps to 409 KindConflict",
			err:        tenant.ErrFenced,
			wantStatus: http.StatusConflict,
			wantKind:   KindConflict,
		},
		{
			name:       "leader.ErrStaleTerm maps to 412 KindStaleTerm",
			err:        leader.ErrStaleTerm,
			wantStatus: http.StatusPreconditionFailed,
			wantKind:   KindStaleTerm,
		},
		{
			name:       "leader.ErrStaleTerm beats ErrReadFailed -> 412 KindStaleTerm",
			err:        fmt.Errorf("%w: %w", resource.ErrReadFailed, leader.ErrStaleTerm),
			wantStatus: http.StatusPreconditionFailed,
			wantKind:   KindStaleTerm,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			we := mapBackendError(tc.err)
			if we == nil {
				t.Fatal("mapBackendError returned nil")
			}
			if we.Status != tc.wantStatus || we.Kind != tc.wantKind || we.Code != tc.wantCode {
				t.Fatalf("got (status=%d kind=%s code=%q), want (status=%d kind=%s code=%q)",
					we.Status, we.Kind, we.Code, tc.wantStatus, tc.wantKind, tc.wantCode)
			}
			if tc.wantKind == KindConflict && IsCasConflict(we) {
				t.Fatalf("KindConflict must not match IsCasConflict: %+v", we)
			}
		})
	}
}
