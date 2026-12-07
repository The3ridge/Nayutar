package k8smap

import (
	"encoding/base64"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/orderedset"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

var (
	compiledKindSchemas map[ResourceKind]*resource.KindSchema

	defaultRuntimeClass   string
	defaultBackoffBaseMs  int64
	defaultBackoffMaxMs   int64
	defaultBackoffResetMs int64
	defaultMountType      string
)

func init() {
	netpolKS, err := netpol.KindSchema()
	if err != nil {
		panic("k8smap: load networkpolicy kind schema: " + err.Error())
	}
	compiledKindSchemas = map[ResourceKind]*resource.KindSchema{
		KindWorkload:      work.WorkloadSchema(),
		KindUnit:          work.UnitSchema(),
		KindSecret:        work.SecretSchema(),
		KindConfigMap:     work.ConfigMapSchema(),
		KindNetworkPolicy: netpolKS,
	}

	unitSchema := work.UnitSchema().Schema()
	defaultRuntimeClass = mustDefaultString(unitSchema, "spec/runtimeClass")
	defaultBackoffBaseMs = mustDefaultInt(unitSchema, "spec/backoffBaseMs")
	defaultBackoffMaxMs = mustDefaultInt(unitSchema, "spec/backoffMaxMs")
	defaultBackoffResetMs = mustDefaultInt(unitSchema, "spec/backoffResetMs")
	defaultMountType = mustDefaultString(unitSchema, "spec/containers/c/mounts/m/type")
}

func mustDefaultInt(s interface {
	Default(string) (lkal.Value, bool)
}, path string) int64 {
	v, ok := s.Default(path)
	if !ok {
		panic("k8smap: missing schema default for " + path)
	}
	n, ok := v.(lkal.Int)
	if !ok {
		panic("k8smap: non-int schema default for " + path)
	}
	return int64(n)
}

func mustDefaultString(s interface {
	Default(string) (lkal.Value, bool)
}, path string) string {
	v, ok := s.Default(path)
	if !ok {
		panic("k8smap: missing schema default for " + path)
	}
	str, ok := v.(lkal.String)
	if !ok {
		panic("k8smap: non-string schema default for " + path)
	}
	return string(str)
}

func schemaForKind(k ResourceKind) *resource.KindSchema {
	return compiledKindSchemas[k]
}

// buildKindSchemaDoc extracts spec and kind-specific status fields (stripping meta and
// envelope-owned status/observedGeneration and status/condition, which are validated
// separately by envelope.CheckShape) so the compiled KindSchema can validate the rest.
func buildKindSchemaDoc(doc lkal.Record) lkal.Record {
	fields := make([]lkal.Field, 0, 2)
	if sv, ok := getLKALField(doc, "spec"); ok {
		fields = append(fields, lkal.Field{Key: "spec", Value: sv})
	}
	if stv, ok := getLKALField(doc, "status"); ok {
		if stRec, isRec := stv.(lkal.Record); isRec {
			kindStatusFields := make([]lkal.Field, 0, len(stRec.Fields))
			for _, f := range stRec.Fields {
				if f.Key == "observedGeneration" || f.Key == "condition" {
					continue
				}
				kindStatusFields = append(kindStatusFields, f)
			}
			fields = append(fields, lkal.Field{Key: "status", Value: lkal.Record{Fields: kindStatusFields}})
		} else {
			fields = append(fields, lkal.Field{Key: "status", Value: stv})
		}
	}
	return lkal.Record{Fields: fields}
}

func validateKindSchema(k ResourceKind, doc lkal.Record) error {
	ks := schemaForKind(k)
	if ks == nil || ks.Schema() == nil {
		return &Error{Kind: ErrUnsupportedKind, Path: "meta/kind", Detail: "missing compiled schema"}
	}
	schemaDoc := buildKindSchemaDoc(doc)
	err := ks.Schema().ValidateValue(schemaDoc)
	if err == nil {
		return nil
	}
	var el *lkal.ErrorList
	if !errors.As(err, &el) || len(el.Errors) == 0 {
		return &Error{Kind: ErrMalformed, Detail: err.Error()}
	}
	for _, item := range el.Errors {
		if item.Code != "L508" {
			detail := item.Code + " " + item.Msg
			if item.Hint != "" {
				detail += ": " + item.Hint
			}
			return &Error{Kind: ErrMalformed, Path: item.Path, Detail: detail}
		}
	}
	// All schema errors are L508 (reference target kind mismatch). Distinguish syntactically
	// invalid refs (ErrMalformed) from syntactically valid refs pointing at the wrong kind (ErrRefTarget).
	for _, occ := range refs.Occurrences(doc) {
		if _, parseErr := refs.Parse(occ.Ref); parseErr != nil {
			return &Error{Kind: ErrMalformed, Path: occ.Path, Detail: parseErr.Error()}
		}
	}
	first := el.Errors[0]
	return &Error{Kind: ErrRefTarget, Path: first.Path, Detail: first.Code + " " + first.Msg}
}

func completeKindSchema(k ResourceKind, doc lkal.Record) (lkal.Record, error) {
	ks := schemaForKind(k)
	if ks == nil || ks.Schema() == nil {
		return lkal.Record{}, &Error{Kind: ErrUnsupportedKind, Path: "meta/kind", Detail: "missing compiled schema"}
	}
	specVal, hasSpec := getLKALField(doc, "spec")
	if !hasSpec {
		return doc, nil
	}
	wrapper := lkal.Record{Fields: []lkal.Field{{Key: "spec", Value: specVal}}}
	completedVal, err := ks.Schema().Complete(wrapper)
	if err != nil {
		return lkal.Record{}, &Error{Kind: ErrMalformed, Path: "spec", Detail: err.Error()}
	}
	completedWrapper, ok := completedVal.(lkal.Record)
	if !ok {
		return lkal.Record{}, &Error{Kind: ErrMalformed, Path: "spec", Detail: "schema completion did not return a record"}
	}
	completedSpec, hasCompletedSpec := getLKALField(completedWrapper, "spec")
	if !hasCompletedSpec {
		return doc, nil
	}
	outFields := make([]lkal.Field, len(doc.Fields))
	for i, f := range doc.Fields {
		if f.Key == "spec" {
			outFields[i] = lkal.Field{Key: "spec", Value: completedSpec}
		} else {
			outFields[i] = f
		}
	}
	return CanonRecord(lkal.Record{Fields: outFields}), nil
}

func isValidTenantName(s string) bool {
	return keyspace.ValidateTenant(s) == nil
}

func isValidNodeSubdomain(s string) bool {
	return keyspace.ValidateNode(s) == nil
}

func isValidObjectName(k ResourceKind, name string) bool {
	group, hasGroup := kindGroup(k)
	if !hasGroup {
		group = keyspace.CoreGroup
	}
	_, err := (keyspace.Key{
		Family: keyspace.FamilyObject,
		Tenant: "t",
		Object: keyspace.Object{Group: group, Kind: kindName(k), Name: name},
	}).Rel()
	return err == nil
}

func isCanonicalWorkloadLabels(obj KrmObject, name string) bool {
	if len(obj.Fields) != 1 {
		return false
	}
	f := obj.Fields[0]
	if f.Key != workloadSelectorLabelKey {
		return false
	}
	s, ok := f.Value.(KrmString)
	return ok && string(s) == name
}

// decodeStrictCanonicalBase64 validates and decodes a canonical RFC 4648 standard
// base64 string (Kubernetes v1.37 core/v1 Secret.data wire encoding: A-Za-z0-9+/ with
// canonical = padding, no whitespace/newlines, and zero unused trailing bits).
func decodeStrictCanonicalBase64(s string) ([]byte, bool) {
	if len(s)%4 != 0 {
		return nil, false
	}
	for i := range len(s) {
		b := s[i]
		if (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '+' || b == '/' || b == '=' {
			continue
		}
		return nil, false
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil {
		return nil, false
	}
	if base64.StdEncoding.EncodeToString(raw) != s {
		return nil, false
	}
	return raw, true
}

func encodeCanonicalBase64(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(s))
}

func isUpperASCII(b byte) bool {
	return b >= 'A' && b <= 'Z'
}

func isLowerASCII(b byte) bool {
	return b >= 'a' && b <= 'z'
}

func isDigitASCII(b byte) bool {
	return b >= '0' && b <= '9'
}

func isAlphaASCII(b byte) bool {
	return isUpperASCII(b) || isLowerASCII(b)
}

func isAlphaNumASCII(b byte) bool {
	return isAlphaASCII(b) || isDigitASCII(b)
}

func isHexLowerASCII(b byte) bool {
	return isDigitASCII(b) || (b >= 'a' && b <= 'f')
}

func isEnvKey(s string) bool {
	if len(s) == 0 {
		return false
	}
	if !isAlphaASCII(s[0]) && s[0] != '_' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isAlphaNumASCII(s[i]) && s[i] != '_' {
			return false
		}
	}
	return true
}

func isDataKeyChar(b byte) bool {
	return isAlphaNumASCII(b) || b == '.' || b == '_' || b == '-'
}

func isDataKey(s string) bool {
	if len(s) < 1 || len(s) > 253 {
		return false
	}
	for i := range len(s) {
		if !isDataKeyChar(s[i]) {
			return false
		}
	}
	return true
}

func isMountKey(s string) bool {
	if len(s) < 1 || len(s) > 63 {
		return false
	}
	for i := range len(s) {
		if !isDataKeyChar(s[i]) {
			return false
		}
	}
	return true
}

func isUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if b != '-' {
				return false
			}
			continue
		}
		if !isHexLowerASCII(b) {
			return false
		}
	}
	return true
}

func isConditionType(s string) bool {
	if len(s) < 1 || len(s) > 63 {
		return false
	}
	if !isUpperASCII(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isAlphaNumASCII(s[i]) {
			return false
		}
	}
	return true
}

func isReason(s string) bool {
	if len(s) < 1 || len(s) > 1024 {
		return false
	}
	if !isAlphaASCII(s[0]) {
		return false
	}
	last := s[len(s)-1]
	if !isAlphaNumASCII(last) && last != '_' {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if !isAlphaNumASCII(b) && b != '_' && b != ',' && b != ':' {
			return false
		}
	}
	return true
}

func isTimestamp(s string) bool {
	if len(s) != 20 {
		return false
	}
	if s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' || s[19] != 'Z' {
		return false
	}
	for _, idx := range []int{0, 1, 2, 3, 5, 6, 8, 9, 11, 12, 14, 15, 17, 18} {
		if !isDigitASCII(s[idx]) {
			return false
		}
	}
	two := func(hi, lo byte) int { return int(hi-'0')*10 + int(lo-'0') }
	month := two(s[5], s[6])
	day := two(s[8], s[9])
	hour := two(s[11], s[12])
	minute := two(s[14], s[15])
	second := two(s[17], s[18])
	return month >= 1 && month <= 12 &&
		day >= 1 && day <= 31 &&
		hour >= 0 && hour <= 23 &&
		minute >= 0 && minute <= 59 &&
		second >= 0 && second <= 59
}

// isRFC3339Timestamp checks whether s is a syntactically valid RFC 3339 timestamp
// (YYYY-MM-DDTHH:MM:SS with optional .digits fractional seconds and Z or ±HH:MM offset).
func isRFC3339Timestamp(s string) bool {
	if len(s) < 20 {
		return false
	}
	if s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' {
		return false
	}
	for _, idx := range []int{0, 1, 2, 3, 5, 6, 8, 9, 11, 12, 14, 15, 17, 18} {
		if !isDigitASCII(s[idx]) {
			return false
		}
	}
	two := func(hi, lo byte) int { return int(hi-'0')*10 + int(lo-'0') }
	month := two(s[5], s[6])
	day := two(s[8], s[9])
	hour := two(s[11], s[12])
	minute := two(s[14], s[15])
	second := two(s[17], s[18])
	if month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || minute > 59 || second > 59 {
		return false
	}
	i := 19
	if i < len(s) && s[i] == '.' {
		i++
		fracStart := i
		for i < len(s) && isDigitASCII(s[i]) {
			i++
		}
		if i == fracStart {
			return false
		}
	}
	if i == len(s)-1 && s[i] == 'Z' {
		return true
	}
	if i+6 == len(s) && (s[i] == '+' || s[i] == '-') &&
		isDigitASCII(s[i+1]) && isDigitASCII(s[i+2]) && s[i+3] == ':' &&
		isDigitASCII(s[i+4]) && isDigitASCII(s[i+5]) {
		tzHour := two(s[i+1], s[i+2])
		tzMin := two(s[i+4], s[i+5])
		return tzHour <= 23 && tzMin <= 59
	}
	return false
}

// parsePosIntStr parses a canonical positive decimal integer ("1".."9223372036854775807") with no leading zeros.
func parsePosIntStr(s string) (int64, bool) {
	if len(s) == 0 || s[0] < '1' || s[0] > '9' {
		return 0, false
	}
	for i := 1; i < len(s); i++ {
		if !isDigitASCII(s[i]) {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

func posIntToStr(n int64) string {
	return strconv.FormatInt(n, 10)
}

func parseCanonNat(s string, maxVal int) (int, bool) {
	if len(s) == 0 {
		return 0, false
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	acc := 0
	for i := range len(s) {
		if !isDigitASCII(s[i]) {
			return 0, false
		}
		acc = acc*10 + int(s[i]-'0')
		if acc > maxVal {
			return 0, false
		}
	}
	return acc, true
}

func parseHex16(s string) (uint16, bool) {
	if len(s) < 1 || len(s) > 4 {
		return 0, false
	}
	var acc uint16
	for i := range len(s) {
		b := s[i]
		var d uint16
		switch {
		case b >= '0' && b <= '9':
			d = uint16(b - '0')
		case b >= 'a' && b <= 'f':
			d = uint16(b-'a') + 10
		default:
			return 0, false
		}
		acc = acc*16 + d
	}
	return acc, true
}

// parseCIDR validates a canonical IPv4 or IPv6 CIDR string matching spec/Nayutar/K8sMap.lean
// and returns the corresponding netpol.Prefix with zero host bits verified.
func parseCIDR(s string) (netpol.Prefix, bool) {
	addrStr, bitsStr, ok := strings.Cut(s, "/")
	if !ok || strings.Contains(bitsStr, "/") {
		return netpol.Prefix{}, false
	}
	if strings.Contains(addrStr, ":") {
		return parseIPv6CIDR(addrStr, bitsStr)
	}
	return parseIPv4CIDR(addrStr, bitsStr)
}

func parseIPv4CIDR(addrStr, bitsStr string) (netpol.Prefix, bool) {
	parts := strings.Split(addrStr, ".")
	if len(parts) != 4 {
		return netpol.Prefix{}, false
	}
	var addr uint64
	for _, p := range parts {
		oct, ok := parseCanonNat(p, 255)
		if !ok {
			return netpol.Prefix{}, false
		}
		addr = (addr << 8) | uint64(oct)
	}
	bits, ok := parseCanonNat(bitsStr, 32)
	if !ok {
		return netpol.Prefix{}, false
	}
	pfx := netpol.Prefix{
		Family: netpol.FamilyIPv4,
		Hi:     0,
		Lo:     addr,
		Bits:   bits,
	}
	if !pfx.Valid() {
		return netpol.Prefix{}, false
	}
	return pfx, true
}

func parseIPv6CIDR(addrStr, bitsStr string) (netpol.Prefix, bool) {
	if len(addrStr) == 0 {
		return netpol.Prefix{}, false
	}
	bits, ok := parseCanonNat(bitsStr, 128)
	if !ok {
		return netpol.Prefix{}, false
	}
	var groups [8]uint16
	if left, right, hasDC := strings.Cut(addrStr, "::"); hasDC {
		if strings.Contains(right, "::") {
			return netpol.Prefix{}, false
		}
		var leftParts, rightParts []string
		if left != "" {
			leftParts = strings.Split(left, ":")
		}
		if right != "" {
			rightParts = strings.Split(right, ":")
		}
		if len(leftParts)+len(rightParts) >= 8 {
			return netpol.Prefix{}, false
		}
		for i, lp := range leftParts {
			v, ok := parseHex16(lp)
			if !ok {
				return netpol.Prefix{}, false
			}
			groups[i] = v
		}
		offset := 8 - len(rightParts)
		for i, rp := range rightParts {
			v, ok := parseHex16(rp)
			if !ok {
				return netpol.Prefix{}, false
			}
			groups[offset+i] = v
		}
	} else {
		parts := strings.Split(addrStr, ":")
		if len(parts) != 8 {
			return netpol.Prefix{}, false
		}
		for i, p := range parts {
			v, ok := parseHex16(p)
			if !ok {
				return netpol.Prefix{}, false
			}
			groups[i] = v
		}
	}
	var hi, lo uint64
	for i := range 4 {
		hi = (hi << 16) | uint64(groups[i])
	}
	for i := 4; i < 8; i++ {
		lo = (lo << 16) | uint64(groups[i])
	}
	pfx := netpol.Prefix{
		Family: netpol.FamilyIPv6,
		Hi:     hi,
		Lo:     lo,
		Bits:   bits,
	}
	if !pfx.Valid() {
		return netpol.Prefix{}, false
	}
	return pfx, true
}

func uniqueLKALValue(v lkal.Value) bool {
	switch val := v.(type) {
	case lkal.String, lkal.Int, lkal.Decimal, lkal.Bool, lkal.Enum, lkal.Quantity, lkal.Ref:
		return true
	case lkal.List:
		for _, elem := range val {
			if !uniqueLKALValue(elem) {
				return false
			}
		}
		return true
	case lkal.Record:
		seen := make(map[string]struct{}, len(val.Fields))
		for _, f := range val.Fields {
			if _, dup := seen[f.Key]; dup {
				return false
			}
			seen[f.Key] = struct{}{}
			if !uniqueLKALValue(f.Value) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func refsValidInTenant(doc lkal.Record) bool {
	occs := refs.Occurrences(doc)
	targetSet := map[keyspace.Object]struct{}{}
	for _, occ := range occs {
		segs := strings.Split(occ.Path, "/")
		if len(segs) < 2 || segs[0] != "spec" {
			return false
		}
		for _, s := range segs {
			if s == "" {
				return false
			}
		}
		parsed, err := refs.Parse(occ.Ref)
		if err != nil {
			return false
		}
		qkind, err := keyspace.QualifiedKind(parsed.Object.Group, parsed.Object.Kind)
		if err != nil {
			return false
		}
		switch {
		case len(segs) == 2 && segs[1] == "owner":
			if qkind != "workload.work.nayutar" || len(parsed.Leaf) != 0 {
				return false
			}
		case len(segs) == 3 && segs[1] == "refs":
			if qkind != "secret" && qkind != "configmap" {
				return false
			}
			if len(parsed.Leaf) != 0 && (len(parsed.Leaf) != 3 || parsed.Leaf[0] != "spec" || parsed.Leaf[1] != "data") {
				return false
			}
		default:
			return false
		}
		targetSet[parsed.Object] = struct{}{}
	}
	return len(targetSet) <= refs.MaxTargets
}

func countDistinctTargets(owner string, hasOwner bool, refList []refIR) int {
	type targetKey struct {
		qkind string
		name  string
	}
	seen := make(map[targetKey]struct{}, len(refList)+1)
	if hasOwner {
		seen[targetKey{qkind: "workload.work.nayutar", name: owner}] = struct{}{}
	}
	for _, r := range refList {
		seen[targetKey{qkind: r.targetKind.qkind(), name: r.targetName}] = struct{}{}
	}
	return len(seen)
}

// IsCanonicalDoc reports whether doc is a valid Nayutar envelope accepted by ToKRM
// in canonical fixed-point normal form (omitted empty optional containers, explicit
// runtimeClass, restart, and stopGraceMs, no redundant backoff defaults or mount
// type="bind", unit placement epoch == 1, explicit networkpolicy intraTenant and
// rule protocols, and canonical Step=10 container and rule orders).
func IsCanonicalDoc(doc lkal.Record) bool {
	if !uniqueLKALValue(doc) {
		return false
	}
	canon := CanonRecord(doc)
	ir, err := decodeEnvelope(canon)
	if err != nil {
		return false
	}
	encoded := encodeEnvelope(ir)
	return lkal.Equal(encoded, canon)
}

func checkCanonicalNetpolRules(rules []netpolRuleIR, es []orderedset.Entry) error {
	for i, e := range es {
		wantOrder := orderedset.Step * int64(i+1)
		if e.Order != wantOrder {
			return &Error{Kind: ErrUnsupportedFeature, Path: "spec/rules/" + e.Key + "/order", Detail: "networkpolicy rule orders must be sequential Step=10"}
		}
	}
	sawEgress := false
	ingIdx := 0
	egrIdx := 0
	for _, r := range rules {
		if r.direction == netpol.DirectionIngress {
			if sawEgress {
				return &Error{Kind: ErrUnsupportedFeature, Path: "spec/rules/" + r.key, Detail: "ingress rules must precede egress rules in KRM"}
			}
			wantKey := "ingress-" + strconv.Itoa(ingIdx)
			if r.key != wantKey {
				return &Error{Kind: ErrUnsupportedFeature, Path: "spec/rules/" + r.key, Detail: "networkpolicy rule key must be " + wantKey}
			}
			ingIdx++
		} else {
			sawEgress = true
			wantKey := "egress-" + strconv.Itoa(egrIdx)
			if r.key != wantKey {
				return &Error{Kind: ErrUnsupportedFeature, Path: "spec/rules/" + r.key, Detail: "networkpolicy rule key must be " + wantKey}
			}
			egrIdx++
		}
	}
	return nil
}

func sortStringsUnique(xs []string) []string {
	if len(xs) == 0 {
		return nil
	}
	out := slices.Clone(xs)
	slices.Sort(out)
	return slices.Compact(out)
}
