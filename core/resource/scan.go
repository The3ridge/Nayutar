package resource

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
)

// ScanCodeUnregisteredKind is reported in ScanViolation.Code when a stored object's
// qualified kind is not registered in the Schemas map passed to ScanStoredSpecs.
const ScanCodeUnregisteredKind = "UNREGISTERED_KIND"

// ScanCodeUncompletedDefault is reported in ScanViolation.Code when a stored object's
// spec is schema-valid before and after completion but differs from its completed form.
const ScanCodeUncompletedDefault = "UNCOMPLETED_DEFAULT"

// ScanViolation describes one stored object whose spec fails compiled spec sub-schema
// validation, is missing schema defaults, or whose qualified kind is not registered in Schemas.
type ScanViolation struct {
	Tenant string
	Kind   string
	Name   string
	Code   string
	Path   string
	Detail string
}

var scanSpecValidator = validateStoredSpec

type scanIssue struct {
	code   string
	path   string
	detail string
}

// ScanStoredSpecs walks every registered tenant's stored objects at a single snapshot
// revision using read-only store operations and returns every spec schema violation,
// uncompleted-default finding, and unregistered-kind finding in deterministic order.
func ScanStoredSpecs(ctx context.Context, st store.Store, schemas Schemas) ([]ScanViolation, error) {
	if st == nil {
		return nil, errors.New("resource: nil store")
	}
	cloned := maps.Clone(schemas)
	if _, err := validateSchemasMap(cloned); err != nil {
		return nil, err
	}

	tenants, snapRev, err := tenant.NewRegistry(st).List(ctx)
	if err != nil {
		return nil, fmt.Errorf("resource: scan list tenants: %w", err)
	}

	var violations []ScanViolation
	for _, tRec := range tenants {
		tPrefix, err := keyspace.TenantPrefix(tRec.Name)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid tenant %q: %v", ErrCorrupt, tRec.Name, err)
		}
		objPrefix := tPrefix + "o/"
		cont := ""
		for {
			page, _, next, err := st.Range(ctx, objPrefix, snapRev, defaultListPageSize, cont)
			if err != nil {
				return nil, fmt.Errorf("resource: scan range %s: %w", objPrefix, err)
			}
			for _, kv := range page {
				parsed, err := keyspace.Parse(kv.Key)
				if err != nil || parsed.Family != keyspace.FamilyObject || parsed.Tenant != tRec.Name {
					return nil, fmt.Errorf("%w: unexpected key %q under prefix %q", ErrCorrupt, kv.Key, objPrefix)
				}
				doc, err := DecodeObject(parsed.Object, kv.Value, kv.ModRev)
				if err != nil {
					return nil, err
				}
				qkind, err := keyspace.QualifiedKind(parsed.Object.Group, parsed.Object.Kind)
				if err != nil {
					return nil, fmt.Errorf("%w: %s: %v", ErrCorrupt, kv.Key, err)
				}
				ks := cloned[qkind]
				if ks == nil {
					violations = append(violations, ScanViolation{
						Tenant: parsed.Tenant,
						Kind:   qkind,
						Name:   parsed.Object.Name,
						Code:   ScanCodeUnregisteredKind,
						Path:   "meta/kind",
						Detail: fmt.Sprintf("unknown resource kind %q", qkind),
					})
					continue
				}
				for _, issue := range scanSpecValidator(ks, doc) {
					violations = append(violations, ScanViolation{
						Tenant: parsed.Tenant,
						Kind:   qkind,
						Name:   parsed.Object.Name,
						Code:   issue.code,
						Path:   issue.path,
						Detail: issue.detail,
					})
				}
			}
			if next == "" {
				break
			}
			cont = next
		}
	}

	slices.SortFunc(violations, compareScanViolation)
	return violations, nil
}

func validateStoredSpec(ks *KindSchema, doc lkal.Record) []scanIssue {
	var wrapper lkal.Record
	if specVal, ok := findValue(doc, "spec"); ok {
		wrapper = lkal.Record{Fields: []lkal.Field{{Key: "spec", Value: specVal}}}
	}
	if err := ks.specSchema.ValidateValue(wrapper); err != nil {
		return extractScanIssues(err)
	}
	// Complete fills defaults so one-sided constraints (such as non-decreasing with a defaulted bound)
	// are caught the same way Objects write paths evaluate them.
	completed, err := ks.specSchema.Complete(wrapper)
	if err != nil {
		return extractScanIssues(err)
	}
	if err := ks.specSchema.ValidateValue(completed); err != nil {
		return extractScanIssues(err)
	}
	if !lkal.Equal(wrapper, completed) {
		return []scanIssue{{
			code:   ScanCodeUncompletedDefault,
			path:   "spec",
			detail: "stored spec is missing schema default values",
		}}
	}
	return nil
}

func extractScanIssues(err error) []scanIssue {
	var el *lkal.ErrorList
	if errors.As(err, &el) && len(el.Errors) > 0 {
		out := make([]scanIssue, 0, len(el.Errors))
		for _, e := range el.Errors {
			detail := e.Code + " " + e.Msg
			if e.Hint != "" {
				detail += ": " + e.Hint
			}
			out = append(out, scanIssue{
				code:   e.Code,
				path:   e.Path,
				detail: detail,
			})
		}
		return out
	}
	return []scanIssue{{detail: err.Error()}}
}

func compareScanViolation(a, b ScanViolation) int {
	if c := strings.Compare(a.Tenant, b.Tenant); c != 0 {
		return c
	}
	if c := strings.Compare(a.Kind, b.Kind); c != 0 {
		return c
	}
	if c := strings.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	if c := strings.Compare(a.Path, b.Path); c != 0 {
		return c
	}
	if c := strings.Compare(a.Code, b.Code); c != 0 {
		return c
	}
	return strings.Compare(a.Detail, b.Detail)
}
