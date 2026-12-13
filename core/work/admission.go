package work

import (
	"encoding/base64"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net/netip"
	"path"
	"slices"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/hostport"
	"github.com/Kaikei-e/Nayutar/core/node"
)

const (
	MaxDataEntries            = 256
	MaxDataSpecCanonicalBytes = 1008 << 10
	MaxUnitHostPorts          = 16
	DefaultHostIP             = "127.0.0.1"

	emptyLKALJSON = `{"$lkal":"0.1"}`
)

var (
	ErrInvalidDataSpec       = errors.New("work: invalid data spec")
	ErrInvalidProjectionSpec = errors.New("work: invalid projection spec")
	ErrInvalidPortSpec       = errors.New("work: invalid port spec")
	ErrInvalidMountSpec      = errors.New("work: invalid mount spec")
	ErrInvalidOwnerSpec      = errors.New("work: invalid owner spec")
)

type admissionError struct {
	sentinel error
	path     string
	detail   string
}

func (e *admissionError) Error() string {
	return e.detail
}

func (e *admissionError) Unwrap() error {
	return e.sentinel
}

func (e *admissionError) ValidationPath() string {
	return e.path
}

// ValidateSecretSpec enforces semantic admission rules on a core/secret spec:
// canonical padded RFC 4648 Base64 in spec/binaryData, no key overlap between
// spec/data and spec/binaryData, combined entry count <= MaxDataEntries, and
// canonical compact LKAL-JSON spec size <= MaxDataSpecCanonicalBytes.
func ValidateSecretSpec(spec lkal.Record) error {
	return validateDataSpec(spec)
}

// ValidateConfigMapSpec enforces semantic admission rules on a core/configmap spec:
// canonical padded RFC 4648 Base64 in spec/binaryData, no key overlap between
// spec/data and spec/binaryData, combined entry count <= MaxDataEntries, and
// canonical compact LKAL-JSON spec size <= MaxDataSpecCanonicalBytes.
func ValidateConfigMapSpec(spec lkal.Record) error {
	return validateDataSpec(spec)
}

func validateDataSpec(spec lkal.Record) error {
	var (
		dataKeys   map[string]struct{}
		dataCount  int
		binCount   int
		hasData    bool
		hasBinData bool
		binRec     lkal.Record
	)

	for _, fld := range sortedFields(spec.Fields) {
		switch fld.Key {
		case "data":
			rec, ok := fld.Value.(lkal.Record)
			if !ok {
				return &admissionError{
					sentinel: ErrInvalidDataSpec,
					path:     "spec/data",
					detail:   "spec/data must be a record",
				}
			}
			hasData = true
			dataCount = len(rec.Fields)
			dataKeys = make(map[string]struct{}, len(rec.Fields))
			for _, df := range sortedFields(rec.Fields) {
				if _, ok := df.Value.(lkal.String); !ok {
					return &admissionError{
						sentinel: ErrInvalidDataSpec,
						path:     "spec/data/" + df.Key,
						detail:   fmt.Sprintf("spec/data/%s must be a string", df.Key),
					}
				}
				dataKeys[df.Key] = struct{}{}
			}
		case "binaryData":
			rec, ok := fld.Value.(lkal.Record)
			if !ok {
				return &admissionError{
					sentinel: ErrInvalidDataSpec,
					path:     "spec/binaryData",
					detail:   "spec/binaryData must be a record",
				}
			}
			hasBinData = true
			binRec = rec
			binCount = len(rec.Fields)
		}
	}

	if hasBinData {
		for _, bf := range sortedFields(binRec.Fields) {
			s, ok := bf.Value.(lkal.String)
			if !ok {
				return &admissionError{
					sentinel: ErrInvalidDataSpec,
					path:     "spec/binaryData/" + bf.Key,
					detail:   fmt.Sprintf("spec/binaryData/%s must be a string", bf.Key),
				}
			}
			if hasData {
				if _, dup := dataKeys[bf.Key]; dup {
					return &admissionError{
						sentinel: ErrInvalidDataSpec,
						path:     "spec/binaryData/" + bf.Key,
						detail:   fmt.Sprintf("binaryData key %q duplicates spec/data key", bf.Key),
					}
				}
			}
			if !isValidCanonicalBase64(string(s)) {
				return &admissionError{
					sentinel: ErrInvalidDataSpec,
					path:     "spec/binaryData/" + bf.Key,
					detail:   fmt.Sprintf("binaryData key %q must be canonical padded RFC 4648 base64", bf.Key),
				}
			}
		}
	}

	if total := dataCount + binCount; total > MaxDataEntries {
		return &admissionError{
			sentinel: ErrInvalidDataSpec,
			path:     "spec",
			detail:   fmt.Sprintf("combined data and binaryData entry count %d exceeds %d", total, MaxDataEntries),
		}
	}

	size, err := canonicalSpecJSONLen(spec)
	if err != nil {
		return &admissionError{
			sentinel: ErrInvalidDataSpec,
			path:     "spec",
			detail:   fmt.Sprintf("encode canonical spec JSON: %v", err),
		}
	}
	if size > MaxDataSpecCanonicalBytes {
		return &admissionError{
			sentinel: ErrInvalidDataSpec,
			path:     "spec",
			detail:   fmt.Sprintf("canonical spec LKAL-JSON size %d exceeds %d bytes", size, MaxDataSpecCanonicalBytes),
		}
	}
	return nil
}

func isValidCanonicalBase64(s string) bool {
	if len(s)%4 != 0 {
		return false
	}
	// Reject whitespace such as CR/LF that encoding/base64 Strict mode ignores.
	for i := range len(s) {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '=' {
			continue
		}
		return false
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil {
		return false
	}
	return base64.StdEncoding.EncodeToString(decoded) == s
}

func canonicalSpecJSONLen(spec lkal.Record) (int, error) {
	f, err := lkal.FromJSON([]byte(emptyLKALJSON))
	if err != nil {
		return 0, err
	}
	for _, fld := range sortedFields(spec.Fields) {
		if err := f.Set(fld.Key, fld.Value); err != nil {
			return 0, err
		}
	}
	raw, err := lkal.ToJSON(f, false)
	if err != nil {
		return 0, err
	}
	v := jsontext.Value(raw)
	if err := v.Compact(); err != nil {
		return 0, err
	}
	return len(v), nil
}

// ValidateUnitSpec enforces semantic admission rules on a completed work.nayutar/unit spec:
// spec/owner and spec/ownerUid co-presence/co-absence, container envRefs/projectedMounts/mounts/ports
// invariants, timeSliced container counts <= maxClients, and placement device allocation forNode
// matching spec/placement/node.
func ValidateUnitSpec(spec lkal.Record) error {
	if err := validateUnitOwnerPairing(spec); err != nil {
		return err
	}
	if err := validateUnitTemplateSpec(spec, "spec"); err != nil {
		return err
	}
	if placementRec, ok := recordField(spec, "placement"); ok {
		if err := validatePlacementDeviceNodes(placementRec); err != nil {
			return err
		}
	}
	return nil
}

func validateUnitOwnerPairing(spec lkal.Record) error {
	_, hasOwner := lookupField(spec, "owner")
	ownerUIDVal, hasOwnerUID := lookupField(spec, "ownerUid")
	if hasOwner && !hasOwnerUID {
		return &admissionError{
			sentinel: ErrInvalidOwnerSpec,
			path:     "spec/ownerUid",
			detail:   "spec/ownerUid is required when spec/owner is set",
		}
	}
	if !hasOwner && hasOwnerUID {
		return &admissionError{
			sentinel: ErrInvalidOwnerSpec,
			path:     "spec/owner",
			detail:   "spec/owner is required when spec/ownerUid is set",
		}
	}
	if hasOwnerUID {
		s, ok := ownerUIDVal.(lkal.String)
		if !ok || !isValidUUIDv4(string(s)) {
			return &admissionError{
				sentinel: ErrInvalidOwnerSpec,
				path:     "spec/ownerUid",
				detail:   "spec/ownerUid must be a canonical lowercase UUIDv4 string",
			}
		}
	}
	return nil
}

// ValidateUnitSpecTransition enforces post-creation immutability of spec/owner and
// spec/ownerUid across all existing-object EntranceSpec mutations on work.nayutar/unit.
func ValidateUnitSpecTransition(oldSpec, nextSpec lkal.Record) error {
	oldOwner, oldHasOwner := lookupField(oldSpec, "owner")
	nextOwner, nextHasOwner := lookupField(nextSpec, "owner")
	if oldHasOwner != nextHasOwner || (oldHasOwner && !lkal.Equal(oldOwner, nextOwner)) {
		return &admissionError{
			sentinel: ErrInvalidOwnerSpec,
			path:     "spec/owner",
			detail:   "spec/owner is immutable after creation",
		}
	}
	oldUID, oldHasUID := lookupField(oldSpec, "ownerUid")
	nextUID, nextHasUID := lookupField(nextSpec, "ownerUid")
	if oldHasUID != nextHasUID || (oldHasUID && !lkal.Equal(oldUID, nextUID)) {
		return &admissionError{
			sentinel: ErrInvalidOwnerSpec,
			path:     "spec/ownerUid",
			detail:   "spec/ownerUid is immutable after creation",
		}
	}
	return nil
}

func isValidUUIDv4(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		case 14:
			if c != '4' {
				return false
			}
		case 19:
			if c != '8' && c != '9' && c != 'a' && c != 'b' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				return false
			}
		}
	}
	return true
}

// ValidateWorkloadSpec enforces semantic admission rules on a completed work.nayutar/workload spec:
// template container envRefs/projectedMounts/mounts/ports invariants and timeSliced container counts <= maxClients.
func ValidateWorkloadSpec(spec lkal.Record) error {
	tmplRec, ok := recordField(spec, "template")
	if !ok {
		return nil
	}
	return validateUnitTemplateSpec(tmplRec, "spec/template")
}

func validateUnitTemplateSpec(tmpl lkal.Record, basePath string) error {
	pv := newUnitPortValidator()
	for _, fieldName := range []string{"containers", "initContainers"} {
		ctrsRec, ok := recordField(tmpl, fieldName)
		if !ok {
			continue
		}
		if err := validateContainersAdmission(ctrsRec, basePath+"/"+fieldName, pv); err != nil {
			return err
		}
	}
	if devicesRec, ok := recordField(tmpl, "devices"); ok {
		if err := validateDevicesTimeSliced(devicesRec, basePath+"/devices"); err != nil {
			return err
		}
	}
	return nil
}

func validateContainersAdmission(ctrsRec lkal.Record, basePath string, pv *unitPortValidator) error {
	for _, cf := range sortedFields(ctrsRec.Fields) {
		ctrRec, ok := cf.Value.(lkal.Record)
		if !ok {
			continue
		}
		ctrPath := basePath + "/" + cf.Key
		if err := validateContainerEnvRefs(cf.Key, ctrRec, ctrPath); err != nil {
			return err
		}
		if err := validateContainerProjectedMounts(cf.Key, ctrRec, ctrPath); err != nil {
			return err
		}
		if err := validateContainerMounts(cf.Key, ctrRec, ctrPath); err != nil {
			return err
		}
		if err := pv.validateContainerPorts(cf.Key, ctrRec, ctrPath); err != nil {
			return err
		}
	}
	return nil
}

func validateContainerEnvRefs(ctrName string, ctrRec lkal.Record, ctrPath string) error {
	envRefsRec, ok := recordField(ctrRec, "envRefs")
	if !ok {
		return nil
	}
	envRec, hasEnv := recordField(ctrRec, "env")
	if !hasEnv {
		return nil
	}
	envKeys := make(map[string]struct{}, len(envRec.Fields))
	for _, ef := range envRec.Fields {
		envKeys[ef.Key] = struct{}{}
	}
	for _, erf := range sortedFields(envRefsRec.Fields) {
		if _, dup := envKeys[erf.Key]; dup {
			return &admissionError{
				sentinel: ErrInvalidProjectionSpec,
				path:     ctrPath + "/envRefs/" + erf.Key,
				detail:   fmt.Sprintf("container %q declares environment variable %q in both env and envRefs", ctrName, erf.Key),
			}
		}
	}
	return nil
}

func validateContainerProjectedMounts(ctrName string, ctrRec lkal.Record, ctrPath string) error {
	pmRec, ok := recordField(ctrRec, "projectedMounts")
	if !ok {
		return nil
	}

	otherDests := make(map[string]string)
	for _, mountField := range []string{"mounts", "volumeMounts"} {
		mRec, ok := recordField(ctrRec, mountField)
		if !ok {
			continue
		}
		for _, mf := range sortedFields(mRec.Fields) {
			entry, ok := mf.Value.(lkal.Record)
			if !ok {
				continue
			}
			destVal, ok := lookupField(entry, "destination")
			if !ok {
				continue
			}
			destStr, ok := destVal.(lkal.String)
			if !ok {
				continue
			}
			dest := string(destStr)
			otherDests[dest] = mountField + "/" + mf.Key
			if strings.HasPrefix(dest, "/") {
				otherDests[path.Clean(dest)] = mountField + "/" + mf.Key
			}
		}
	}

	seenProjDests := make(map[string]string, len(pmRec.Fields))
	for _, pmf := range sortedFields(pmRec.Fields) {
		pmEntry, ok := pmf.Value.(lkal.Record)
		if !ok {
			continue
		}
		pmPath := ctrPath + "/projectedMounts/" + pmf.Key

		destVal, hasDest := lookupField(pmEntry, "destination")
		destStr, okStr := destVal.(lkal.String)
		dest := string(destStr)
		if !hasDest || !okStr || !isCleanAbsNonRootPath(dest) {
			return &admissionError{
				sentinel: ErrInvalidProjectionSpec,
				path:     pmPath + "/destination",
				detail:   fmt.Sprintf("container %q projectedMount %q destination %q must be a clean non-root absolute path", ctrName, pmf.Key, dest),
			}
		}
		if other, dup := otherDests[dest]; dup {
			return &admissionError{
				sentinel: ErrInvalidProjectionSpec,
				path:     pmPath + "/destination",
				detail:   fmt.Sprintf("container %q projectedMount %q destination %q duplicates %s", ctrName, pmf.Key, dest, other),
			}
		}
		if prev, dup := seenProjDests[dest]; dup {
			return &admissionError{
				sentinel: ErrInvalidProjectionSpec,
				path:     pmPath + "/destination",
				detail:   fmt.Sprintf("container %q projectedMount %q destination %q duplicates projectedMounts/%s", ctrName, pmf.Key, dest, prev),
			}
		}
		seenProjDests[dest] = pmf.Key

		itemsRec, ok := recordField(pmEntry, "items")
		if !ok {
			continue
		}
		type itemEntry struct {
			key  string
			path string
		}
		seenItems := make([]itemEntry, 0, len(itemsRec.Fields))
		for _, itf := range sortedFields(itemsRec.Fields) {
			itemRec, ok := itf.Value.(lkal.Record)
			if !ok {
				continue
			}
			pVal, hasP := lookupField(itemRec, "path")
			pStr, okP := pVal.(lkal.String)
			p := string(pStr)
			if !hasP || !okP || !isValidProjectedItemPath(p) {
				return &admissionError{
					sentinel: ErrInvalidProjectionSpec,
					path:     pmPath + "/items/" + itf.Key + "/path",
					detail:   fmt.Sprintf("container %q projectedMount %q item %q has invalid path %q", ctrName, pmf.Key, itf.Key, p),
				}
			}
			for _, prev := range seenItems {
				if p == prev.path || strings.HasPrefix(p, prev.path+"/") || strings.HasPrefix(prev.path, p+"/") {
					return &admissionError{
						sentinel: ErrInvalidProjectionSpec,
						path:     pmPath + "/items/" + itf.Key + "/path",
						detail:   fmt.Sprintf("container %q projectedMount %q item %q path %q overlaps with item %q path %q", ctrName, pmf.Key, itf.Key, p, prev.key, prev.path),
					}
				}
			}
			seenItems = append(seenItems, itemEntry{key: itf.Key, path: p})
		}
	}
	return nil
}

func isCleanAbsNonRootPath(p string) bool {
	if p == "" || p == "/" || len(p) > node.MaxMountPathLen || !strings.HasPrefix(p, "/") {
		return false
	}
	if strings.ContainsRune(p, 0) {
		return false
	}
	return path.Clean(p) == p
}

func isValidProjectedItemPath(p string) bool {
	if len(p) == 0 || len(p) > 253 || p[0] == '/' || p[len(p)-1] == '/' {
		return false
	}
	for seg := range strings.SplitSeq(p, "/") {
		if len(seg) == 0 || seg == "." || strings.HasPrefix(seg, "..") {
			return false
		}
		for i := range len(seg) {
			c := seg[i]
			if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
				continue
			}
			return false
		}
	}
	return true
}

// controlPlaneTmpfsPolicy bounds control-plane tmpfs validation to the tightest
// range achievable by any valid node mountPolicy (1 MiB minimum default, 64 GiB hard cap).
var controlPlaneTmpfsPolicy = &node.MountPolicy{
	AllowTmpfs:            true,
	AllowTmpfsExec:        true,
	DefaultTmpfsSizeBytes: node.MinTmpfsSizeBytes,
	MaxTmpfsSizeBytes:     node.MaxTmpfsSizeBytes,
}

const syntheticControlPlaneTenant = "a"

func validateContainerMounts(ctrName string, ctrRec lkal.Record, ctrPath string) error {
	mountsRec, ok := recordField(ctrRec, "mounts")
	if !ok || len(mountsRec.Fields) == 0 {
		return nil
	}
	if len(mountsRec.Fields) > node.MaxContainerMounts {
		return &admissionError{
			sentinel: ErrInvalidMountSpec,
			path:     ctrPath + "/mounts",
			detail:   fmt.Sprintf("container %q mount count %d exceeds %d", ctrName, len(mountsRec.Fields), node.MaxContainerMounts),
		}
	}

	var reservedDests []string
	for _, otherField := range []string{"projectedMounts", "volumeMounts"} {
		otherRec, ok := recordField(ctrRec, otherField)
		if !ok {
			continue
		}
		for _, of := range sortedFields(otherRec.Fields) {
			entry, ok := of.Value.(lkal.Record)
			if !ok {
				continue
			}
			destVal, hasDest := lookupField(entry, "destination")
			destStr, okStr := destVal.(lkal.String)
			dest := string(destStr)
			if !hasDest || !okStr || !isCleanAbsNonRootPath(dest) {
				return &admissionError{
					sentinel: ErrInvalidMountSpec,
					path:     ctrPath + "/" + otherField + "/" + of.Key + "/destination",
					detail:   fmt.Sprintf("container %q %s %q destination %q must be a clean non-root absolute path of at most %d bytes", ctrName, otherField, of.Key, dest, node.MaxMountPathLen),
				}
			}
			reservedDests = append(reservedDests, dest)
		}
	}

	allMounts := make([]node.Mount, 0, len(mountsRec.Fields))
	seenDests := make([]string, 0, len(mountsRec.Fields))
	bindSources := make(map[string]struct{})

	for _, mf := range sortedFields(mountsRec.Fields) {
		mPath := ctrPath + "/mounts/" + mf.Key
		entry, ok := mf.Value.(lkal.Record)
		if !ok {
			return &admissionError{
				sentinel: ErrInvalidMountSpec,
				path:     mPath,
				detail:   fmt.Sprintf("container %q mount %q must be a record", ctrName, mf.Key),
			}
		}

		mType := "bind"
		if tv, hasType := lookupField(entry, "type"); hasType {
			ts, ok := tv.(lkal.String)
			if !ok {
				return &admissionError{
					sentinel: ErrInvalidMountSpec,
					path:     mPath + "/type",
					detail:   fmt.Sprintf("container %q mount %q type must be a string", ctrName, mf.Key),
				}
			}
			mType = string(ts)
		}
		if mType != "bind" && mType != "tmpfs" {
			return &admissionError{
				sentinel: ErrInvalidMountSpec,
				path:     mPath + "/type",
				detail:   fmt.Sprintf("container %q mount %q unsupported mount type %q", ctrName, mf.Key, mType),
			}
		}

		destVal, hasDest := lookupField(entry, "destination")
		destStr, okDest := destVal.(lkal.String)
		dest := string(destStr)
		if !hasDest || !okDest {
			return &admissionError{
				sentinel: ErrInvalidMountSpec,
				path:     mPath + "/destination",
				detail:   fmt.Sprintf("container %q mount %q destination must be a string", ctrName, mf.Key),
			}
		}
		probe := []node.Mount{{Source: "tmpfs", Destination: dest, Type: "tmpfs"}}
		if _, err := node.EvaluateMounts(controlPlaneTmpfsPolicy, "", probe, slices.Concat(seenDests, reservedDests)...); err != nil {
			return &admissionError{
				sentinel: ErrInvalidMountSpec,
				path:     mPath + "/destination",
				detail:   fmt.Sprintf("container %q mount %q: %v", ctrName, mf.Key, err),
			}
		}
		seenDests = append(seenDests, dest)

		srcVal, hasSrc := lookupField(entry, "source")
		srcStr, okSrc := srcVal.(lkal.String)
		src := string(srcStr)
		if !hasSrc || !okSrc {
			return &admissionError{
				sentinel: ErrInvalidMountSpec,
				path:     mPath + "/source",
				detail:   fmt.Sprintf("container %q mount %q source must be a string", ctrName, mf.Key),
			}
		}

		var opts []string
		if optVal, hasOpts := lookupField(entry, "options"); hasOpts {
			list, ok := optVal.(lkal.List)
			if !ok {
				return &admissionError{
					sentinel: ErrInvalidMountSpec,
					path:     mPath + "/options",
					detail:   fmt.Sprintf("container %q mount %q options must be a list", ctrName, mf.Key),
				}
			}
			opts = make([]string, len(list))
			for i, item := range list {
				s, ok := item.(lkal.String)
				if !ok {
					return &admissionError{
						sentinel: ErrInvalidMountSpec,
						path:     mPath + "/options",
						detail:   fmt.Sprintf("container %q mount %q options[%d] must be a string", ctrName, mf.Key, i),
					}
				}
				opts[i] = string(s)
			}
		}

		m := node.Mount{
			Source:      src,
			Destination: dest,
			Type:        mType,
			Options:     opts,
		}

		if mType == "tmpfs" {
			if src != "tmpfs" {
				return &admissionError{
					sentinel: ErrInvalidMountSpec,
					path:     mPath + "/source",
					detail:   fmt.Sprintf("container %q mount %q tmpfs source %q must be \"tmpfs\"", ctrName, mf.Key, src),
				}
			}
			if _, err := node.EvaluateMounts(controlPlaneTmpfsPolicy, "", []node.Mount{m}); err != nil {
				return &admissionError{
					sentinel: ErrInvalidMountSpec,
					path:     mPath + "/options",
					detail:   fmt.Sprintf("container %q mount %q: %v", ctrName, mf.Key, err),
				}
			}
		} else {
			singleBindPolicy := &node.MountPolicy{
				AllowedHostPaths: map[string]node.AllowedHostPath{
					"p": {
						PathPrefix: src,
						Tenant:     syntheticControlPlaneTenant,
						ReadOnly:   false,
						AllowExec:  true,
					},
				},
			}
			if err := node.ValidateMountPolicy(singleBindPolicy); err != nil {
				return &admissionError{
					sentinel: ErrInvalidMountSpec,
					path:     mPath + "/source",
					detail:   fmt.Sprintf("container %q mount %q bind source %q: %v", ctrName, mf.Key, src, err),
				}
			}
			if _, err := node.EvaluateMounts(singleBindPolicy, syntheticControlPlaneTenant, []node.Mount{m}); err != nil {
				return &admissionError{
					sentinel: ErrInvalidMountSpec,
					path:     mPath + "/options",
					detail:   fmt.Sprintf("container %q mount %q: %v", ctrName, mf.Key, err),
				}
			}
			bindSources[src] = struct{}{}
		}

		allMounts = append(allMounts, m)
	}

	containerPolicy := node.CloneMountPolicy(controlPlaneTmpfsPolicy)
	if len(bindSources) > 0 {
		containerPolicy.AllowedHostPaths = make(map[string]node.AllowedHostPath, len(bindSources))
		for i, src := range sortedKeys(bindSources) {
			containerPolicy.AllowedHostPaths[fmt.Sprintf("p%d", i)] = node.AllowedHostPath{
				PathPrefix: src,
				Tenant:     syntheticControlPlaneTenant,
				ReadOnly:   false,
				AllowExec:  true,
			}
		}
	}
	if _, err := node.EvaluateMounts(containerPolicy, syntheticControlPlaneTenant, allMounts, reservedDests...); err != nil {
		return &admissionError{
			sentinel: ErrInvalidMountSpec,
			path:     ctrPath + "/mounts",
			detail:   fmt.Sprintf("container %q mounts: %v", ctrName, err),
		}
	}
	return nil
}

type hostPortFamilyKey struct {
	protocol string
	hostPort int64
	isV6     bool
}

type unitPortValidator struct {
	totalHostPorts int
	bindings       map[hostPortFamilyKey][]netip.Addr
}

func newUnitPortValidator() *unitPortValidator {
	return &unitPortValidator{
		bindings: make(map[hostPortFamilyKey][]netip.Addr),
	}
}

func (v *unitPortValidator) validateContainerPorts(ctrName string, ctrRec lkal.Record, ctrPath string) error {
	portsRec, ok := recordField(ctrRec, "ports")
	if !ok {
		return nil
	}
	for _, pf := range sortedFields(portsRec.Fields) {
		portRec, ok := pf.Value.(lkal.Record)
		if !ok {
			continue
		}
		portPath := ctrPath + "/ports/" + pf.Key

		hostPortVal, hasHostPort := lookupField(portRec, "hostPort")
		hostIPVal, hasHostIP := lookupField(portRec, "hostIP")

		if hasHostIP && !hasHostPort {
			return &admissionError{
				sentinel: ErrInvalidPortSpec,
				path:     portPath + "/hostIP",
				detail:   fmt.Sprintf("container %q port %q specifies hostIP without hostPort", ctrName, pf.Key),
			}
		}
		if !hasHostPort {
			continue
		}

		hpInt, okHP := hostPortVal.(lkal.Int)
		hostPort := int64(hpInt)
		if !okHP || hostPort < 1 || hostPort > 65535 {
			return &admissionError{
				sentinel: ErrInvalidPortSpec,
				path:     portPath + "/hostPort",
				detail:   fmt.Sprintf("container %q port %q hostPort must be an int in 1..65535", ctrName, pf.Key),
			}
		}

		v.totalHostPorts++
		if v.totalHostPorts > MaxUnitHostPorts {
			return &admissionError{
				sentinel: ErrInvalidPortSpec,
				path:     portPath + "/hostPort",
				detail:   fmt.Sprintf("unit declares more than %d hostPorts", MaxUnitHostPorts),
			}
		}

		proto := "tcp"
		if protoVal, hasProto := lookupField(portRec, "protocol"); hasProto {
			pe, okProto := protoVal.(lkal.Enum)
			if !okProto || (string(pe) != "tcp" && string(pe) != "udp") {
				return &admissionError{
					sentinel: ErrInvalidPortSpec,
					path:     portPath + "/protocol",
					detail:   fmt.Sprintf("container %q port %q has invalid protocol", ctrName, pf.Key),
				}
			}
			proto = string(pe)
		}

		hostIPStr := DefaultHostIP
		if hasHostIP {
			hs, okStr := hostIPVal.(lkal.String)
			if !okStr {
				return &admissionError{
					sentinel: ErrInvalidPortSpec,
					path:     portPath + "/hostIP",
					detail:   fmt.Sprintf("container %q port %q hostIP must be a string", ctrName, pf.Key),
				}
			}
			hostIPStr = string(hs)
		}

		addr, err := hostport.ValidateHostIP(hostIPStr)
		if err != nil {
			return &admissionError{
				sentinel: ErrInvalidPortSpec,
				path:     portPath + "/hostIP",
				detail:   fmt.Sprintf("container %q port %q invalid hostIP %q: %v", ctrName, pf.Key, hostIPStr, err),
			}
		}

		key := hostPortFamilyKey{
			protocol: proto,
			hostPort: hostPort,
			isV6:     addr.Is6(),
		}
		for _, prev := range v.bindings[key] {
			if prev == addr || prev.IsUnspecified() || addr.IsUnspecified() {
				return &admissionError{
					sentinel: ErrInvalidPortSpec,
					path:     portPath + "/hostPort",
					detail:   fmt.Sprintf("container %q port %q hostPort %d/%s on %s conflicts with %s", ctrName, pf.Key, hostPort, proto, addr, prev),
				}
			}
		}
		v.bindings[key] = append(v.bindings[key], addr)
	}
	return nil
}

func validateDevicesTimeSliced(devicesRec lkal.Record, basePath string) error {
	reqFields := sortedFields(devicesRec.Fields)
	for _, rf := range reqFields {
		reqRec, ok := rf.Value.(lkal.Record)
		if !ok {
			continue
		}
		tsRec, ok := recordField(reqRec, "timeSliced")
		if !ok {
			continue
		}
		maxClientsVal, hasMax := lookupField(tsRec, "maxClients")
		containersVal, hasContainers := lookupField(tsRec, "containers")
		if !hasMax || !hasContainers {
			continue
		}
		maxClients, okMax := maxClientsVal.(lkal.Int)
		containers, okList := containersVal.(lkal.List)
		if !okMax || !okList {
			continue
		}
		if int64(len(containers)) > int64(maxClients) {
			return &admissionError{
				sentinel: ErrInvalidDeviceSpec,
				path:     basePath + "/" + rf.Key + "/timeSliced/containers",
				detail:   fmt.Sprintf("timeSliced request %q lists %d containers, exceeding maxClients %d", rf.Key, len(containers), maxClients),
			}
		}
	}
	return nil
}

func validatePlacementDeviceNodes(placementRec lkal.Record) error {
	devicesRec, ok := recordField(placementRec, "devices")
	if !ok {
		return nil
	}
	nodeVal, _ := lookupField(placementRec, "node")
	nodeName, _ := nodeVal.(lkal.String)

	allocFields := sortedFields(devicesRec.Fields)
	for _, af := range allocFields {
		allocRec, ok := af.Value.(lkal.Record)
		if !ok {
			continue
		}
		forNodeVal, hasForNode := lookupField(allocRec, "forNode")
		forNode, okStr := forNodeVal.(lkal.String)
		if !hasForNode || !okStr || forNode != nodeName {
			return &admissionError{
				sentinel: ErrDeviceAllocationNodeMismatch,
				path:     "spec/placement/devices/" + af.Key + "/forNode",
				detail:   fmt.Sprintf("device allocation %q forNode %q does not match placement node %q", af.Key, string(forNode), string(nodeName)),
			}
		}
	}
	return nil
}

func lookupField(rec lkal.Record, key string) (lkal.Value, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

func sortedFields(fields []lkal.Field) []lkal.Field {
	out := slices.Clone(fields)
	slices.SortFunc(out, func(a, b lkal.Field) int {
		if a.Key < b.Key {
			return -1
		}
		if a.Key > b.Key {
			return 1
		}
		return 0
	})
	return out
}
