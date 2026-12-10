//go:build drt

package drt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/identity"
)

type identityCase struct {
	ID            int
	Op            string
	Raw           string
	TD            string
	ExpectedTD    string
	Kind          string
	Tenant        string
	Unit          string
	Name          string
	PrincipalType string
	PrincipalID   string
	Zero          bool
	TargetTenant  string
}

func (c identityCase) MarshalJSON() ([]byte, error) {
	switch c.Op {
	case "parse_trust_domain":
		return json.Marshal(struct {
			ID  int    `json:"id"`
			Op  string `json:"op"`
			Raw string `json:"raw"`
		}{c.ID, c.Op, c.Raw})
	case "new_gate", "new_controller", "new_scheduler", "new_live", "new_node", "new_user":
		return json.Marshal(struct {
			ID   int    `json:"id"`
			Op   string `json:"op"`
			TD   string `json:"td"`
			Name string `json:"name"`
		}{c.ID, c.Op, c.TD, c.Name})
	case "new_unit":
		return json.Marshal(struct {
			ID     int    `json:"id"`
			Op     string `json:"op"`
			TD     string `json:"td"`
			Tenant string `json:"tenant"`
			Unit   string `json:"unit"`
		}{c.ID, c.Op, c.TD, c.Tenant, c.Unit})
	case "parse":
		return json.Marshal(struct {
			ID         int    `json:"id"`
			Op         string `json:"op"`
			Raw        string `json:"raw"`
			ExpectedTD string `json:"expected_td"`
		}{c.ID, c.Op, c.Raw, c.ExpectedTD})
	case "from_principal":
		return json.Marshal(struct {
			ID            int    `json:"id"`
			Op            string `json:"op"`
			PrincipalType string `json:"principal_type"`
			PrincipalID   string `json:"principal_id"`
			ExpectedTD    string `json:"expected_td"`
		}{c.ID, c.Op, c.PrincipalType, c.PrincipalID, c.ExpectedTD})
	case "check_tenant":
		return json.Marshal(struct {
			ID           int    `json:"id"`
			Op           string `json:"op"`
			Zero         bool   `json:"zero"`
			Kind         string `json:"kind"`
			TD           string `json:"td"`
			Tenant       string `json:"tenant"`
			Unit         string `json:"unit"`
			Name         string `json:"name"`
			TargetTenant string `json:"target_tenant"`
		}{c.ID, c.Op, c.Zero, c.Kind, c.TD, c.Tenant, c.Unit, c.Name, c.TargetTenant})
	default:
		return nil, fmt.Errorf("unknown identity op %q", c.Op)
	}
}

type identityResult struct {
	ID            int    `json:"id"`
	OK            bool   `json:"ok"`
	Error         string `json:"error"`
	TrustDomain   string `json:"trust_domain"`
	Kind          string `json:"kind"`
	Tenant        string `json:"tenant"`
	Unit          string `json:"unit"`
	Instance      string `json:"instance"`
	Controller    string `json:"controller"`
	Scheduler     string `json:"scheduler"`
	Node          string `json:"node"`
	User          string `json:"user"`
	Path          string `json:"path"`
	Canonical     string `json:"canonical"`
	ActorID       string `json:"actor_id"`
	PrincipalType string `json:"principal_type"`
	PrincipalID   string `json:"principal_id"`
	TenantScoped  bool   `json:"tenant_scoped"`
}

var (
	identityOps = []string{
		"parse_trust_domain",
		"new_gate",
		"new_controller",
		"new_scheduler",
		"new_live",
		"new_node",
		"new_user",
		"new_unit",
		"parse",
		"from_principal",
		"check_tenant",
	}

	identityKinds = []string{
		"gate",
		"controller",
		"scheduler",
		"live",
		"node",
		"user",
		"unit",
	}

	identityPrincipalTypes = []string{
		identity.PrincipalTypeGate,
		identity.PrincipalTypeController,
		identity.PrincipalTypeScheduler,
		identity.PrincipalTypeLive,
		identity.PrincipalTypeNode,
		identity.PrincipalTypeUser,
		identity.PrincipalTypeUnit,
	}

	identityErrorCodes = []string{
		"invalid_trust_domain",
		"invalid_syntax",
		"foreign_trust_domain",
		"unknown_kind",
		"invalid_gate",
		"invalid_controller",
		"invalid_scheduler",
		"invalid_live",
		"invalid_node",
		"invalid_user",
		"invalid_tenant",
		"invalid_unit",
		"invalid_principal",
		"tenant_mismatch",
	}

	identityTDChars = "abcdefghijklmnopqrstuvwxyz0123456789._-"

	identityBadTDs = []string{
		"",
		"Cluster.local",
		"CLUSTER.LOCAL",
		"user@cluster.local",
		"cluster.local:443",
		"cluster.local/x",
		"cluster.local?q=1",
		"cluster.local#f",
		"cluster%2elocal",
		"cluster local",
		"cluster\x00local",
		"cluster\x7flocal",
		"clüster.local",
		strings.Repeat("a", 256),
	}

	identityBadLabels = []string{
		"",
		"Acme",
		"a.b",
		"a_b",
		"-acme",
		"acme-",
		"...",
		strings.Repeat("t", 64),
	}

	identityBadSubdomains = []string{
		"",
		"Web",
		"web_0",
		".web",
		"web.",
		"a..b",
		"-web",
		"web-",
		"...",
		strings.Repeat("u", 254),
	}

	identityReservedControllers = []string{
		"unit-placement",
		"live",
	}

	identityNearMissControllers = []string{
		"unit-placement-1",
		"my-unit-placement",
		"live-0",
		"alive",
		"workload",
		"job",
		"endpoints",
		"volume",
		"subnet-ipam",
	}

	identityBadSyntaxPathSegs = []string{
		"",
		".",
		"..",
		"%61",
		"a%2fb",
		"a%2Fb",
		"%2e",
		"web?k=v",
		"web#frag",
		"web@1",
		"web:80",
		"web 0",
		"web\x00",
		"web\x1f",
		"web\x7f",
		"wéb",
		"α",
	}
)

func genIdentityTD(rng *rand.Rand) string {
	r := rng.IntN(100)
	switch {
	case r < 12:
		return string([]byte{identityTDChars[rng.IntN(len(identityTDChars))]})
	case r < 22:
		return strings.Repeat("d", 255)
	case r < 32:
		return pick(rng, []string{".", "..", "_", "-", "prod_1.us-east.example.org"})
	default:
		n := 2 + rng.IntN(20)
		b := make([]byte, n)
		for i := range n {
			b[i] = identityTDChars[rng.IntN(len(identityTDChars))]
		}
		return string(b)
	}
}

func genDifferentTD(rng *rand.Rand, td string) string {
	for {
		other := genIdentityTD(rng)
		if other != td {
			return other
		}
	}
}

func genDifferentTenant(rng *rand.Rand, tenant string) string {
	for {
		other := genKeyspaceLabel(rng)
		if other != tenant {
			return other
		}
	}
}

func genIdentityLabel(rng *rand.Rand) string {
	r := rng.IntN(100)
	switch {
	case r < 15:
		return pick(rng, identityReservedControllers)
	case r < 30:
		return pick(rng, identityNearMissControllers)
	case r < 40:
		return genKeyspaceLabelLen(rng, 63)
	default:
		return genKeyspaceLabel(rng)
	}
}

func genValidControllerName(rng *rand.Rand) string {
	if chance(rng, 45) {
		return pick(rng, identityNearMissControllers)
	}
	for {
		s := genKeyspaceLabel(rng)
		if s != "unit-placement" && s != "live" {
			return s
		}
	}
}

func genBadControllerName(rng *rand.Rand) string {
	if chance(rng, 55) {
		return pick(rng, identityReservedControllers)
	}
	return pick(rng, identityBadLabels)
}

func genIdentitySubdomain(rng *rand.Rand) string {
	r := rng.IntN(100)
	switch {
	case r < 15:
		return genKeyspaceLabelLen(rng, 59) + "-999"
	case r < 25:
		return pick(rng, identityReservedControllers)
	default:
		return genKeyspaceSubdomain(rng, 1)
	}
}

type generatedIDSpec struct {
	kind          string
	principalType string
	tenant        string
	unit          string
	name          string
	uri           string
}

func genValidIDForKind(rng *rand.Rand, td, kind string) generatedIDSpec {
	switch kind {
	case "gate":
		name := genIdentityLabel(rng)
		return generatedIDSpec{
			kind:          "gate",
			principalType: identity.PrincipalTypeGate,
			name:          name,
			uri:           "spiffe://" + td + "/gate/" + name,
		}
	case "controller":
		name := genValidControllerName(rng)
		return generatedIDSpec{
			kind:          "controller",
			principalType: identity.PrincipalTypeController,
			name:          name,
			uri:           "spiffe://" + td + "/controller/" + name,
		}
	case "scheduler":
		name := genIdentityLabel(rng)
		if chance(rng, 35) {
			name = "default"
		}
		return generatedIDSpec{
			kind:          "scheduler",
			principalType: identity.PrincipalTypeScheduler,
			name:          name,
			uri:           "spiffe://" + td + "/scheduler/" + name,
		}
	case "live":
		name := genIdentityLabel(rng)
		return generatedIDSpec{
			kind:          "live",
			principalType: identity.PrincipalTypeLive,
			name:          name,
			uri:           "spiffe://" + td + "/live/" + name,
		}
	case "node":
		name := genIdentityLabel(rng)
		return generatedIDSpec{
			kind:          "node",
			principalType: identity.PrincipalTypeNode,
			name:          name,
			uri:           "spiffe://" + td + "/node/" + name,
		}
	case "user":
		name := genIdentitySubdomain(rng)
		return generatedIDSpec{
			kind:          "user",
			principalType: identity.PrincipalTypeUser,
			name:          name,
			uri:           "spiffe://" + td + "/user/" + name,
		}
	default:
		tenant := genKeyspaceLabel(rng)
		unit := genIdentitySubdomain(rng)
		return generatedIDSpec{
			kind:          "unit",
			principalType: identity.PrincipalTypeUnit,
			tenant:        tenant,
			unit:          unit,
			uri:           "spiffe://" + td + "/tenant/" + tenant + "/unit/" + unit,
		}
	}
}

func nonEmptyBadLabel(rng *rand.Rand) string {
	s := pick(rng, identityBadLabels)
	if s == "" {
		return "Acme"
	}
	return s
}

func nonEmptyBadSubdomain(rng *rand.Rand) string {
	s := pick(rng, identityBadSubdomains)
	if s == "" {
		return "Web"
	}
	return s
}

func genMutatedParseInput(rng *rand.Rand, expectedTD string) (raw, expTD string) {
	spec := genValidIDForKind(rng, expectedTD, pick(rng, identityKinds))
	tenant := genKeyspaceLabel(rng)
	unit := genIdentitySubdomain(rng)

	r := rng.IntN(100)
	switch {
	case r < 8:
		badTD := pick(rng, identityBadTDs)
		if chance(rng, 50) {
			return spec.uri, badTD
		}
		return "SPIFFE://bad/controller/unit-placement?q=1", badTD
	case r < 26:
		tdPart := expectedTD
		if chance(rng, 25) {
			tdPart = genDifferentTD(rng, expectedTD)
		}
		pathPart := strings.TrimPrefix(spec.uri, "spiffe://"+expectedTD)
		switch rng.IntN(10) {
		case 0:
			return pick(rng, []string{"", "spiffe://", "spiffe:/" + tdPart + pathPart, "SPIFFE://" + tdPart + pathPart, "Spiffe://" + tdPart + pathPart, "http://" + tdPart + pathPart}), expectedTD
		case 1:
			return "spiffe://" + pick(rng, identityBadTDs) + pathPart, expectedTD
		case 2:
			return "spiffe://" + tdPart + pathPart + "/", expectedTD
		case 3:
			return "spiffe://" + tdPart + "/", expectedTD
		case 4:
			return "spiffe://" + tdPart + "/" + pathPart, expectedTD
		case 5:
			return "spiffe://" + tdPart + "/node//" + genKeyspaceLabel(rng), expectedTD
		case 6:
			return "spiffe://" + tdPart + "/tenant/" + pick(rng, identityBadSyntaxPathSegs) + "/unit/" + unit, expectedTD
		case 7:
			kindSeg := pick(rng, []string{"gate", "controller", "scheduler", "live", "node", "user"})
			return "spiffe://" + tdPart + "/" + kindSeg + "/" + pick(rng, identityBadSyntaxPathSegs), expectedTD
		case 8:
			prefix := "spiffe://" + tdPart + "/"
			return prefix + strings.Repeat("a", identity.MaxIDLen+1-len(prefix)), expectedTD
		default:
			return " " + spec.uri, expectedTD
		}
	case r < 40:
		foreignTD := genDifferentTD(rng, expectedTD)
		switch rng.IntN(6) {
		case 0:
			return genValidIDForKind(rng, foreignTD, pick(rng, identityKinds)).uri, expectedTD
		case 1:
			return "spiffe://" + foreignTD, expectedTD
		case 2:
			return "spiffe://" + foreignTD + "/controller/unit-placement", expectedTD
		case 3:
			return "spiffe://" + foreignTD + "/controller/live", expectedTD
		case 4:
			return "spiffe://" + foreignTD + "/tenant/Acme/unit/Bad_Unit", expectedTD
		default:
			prefix := "spiffe://" + foreignTD + "/"
			return prefix + strings.Repeat("a", identity.MaxIDLen-len(prefix)), expectedTD
		}
	case r < 58:
		switch rng.IntN(13) {
		case 0:
			return "spiffe://" + expectedTD, expectedTD
		case 1:
			return "spiffe://" + expectedTD + "/system/admin", expectedTD
		case 2:
			return "spiffe://" + expectedTD + "/unit/" + unit, expectedTD
		case 3:
			upper := pick(rng, []string{"Gate", "Controller", "Scheduler", "Live", "Node", "User"})
			return "spiffe://" + expectedTD + "/" + upper + "/" + genKeyspaceLabel(rng), expectedTD
		case 4:
			only := pick(rng, []string{"gate", "controller", "scheduler", "live", "node", "user", "tenant"})
			return "spiffe://" + expectedTD + "/" + only, expectedTD
		case 5:
			k := pick(rng, []string{"gate", "controller", "scheduler", "live", "node", "user"})
			return "spiffe://" + expectedTD + "/" + k + "/" + genKeyspaceLabel(rng) + "/extra", expectedTD
		case 6:
			sub := pick(rng, []string{"controller", "node", "user", "gate", "live", "scheduler"})
			return "spiffe://" + expectedTD + "/tenant/" + tenant + "/" + sub + "/x", expectedTD
		case 7:
			return "spiffe://" + expectedTD + "/tenant/Acme/controller/x", expectedTD
		case 8:
			return "spiffe://" + expectedTD + "/tenant/" + tenant, expectedTD
		case 9:
			return "spiffe://" + expectedTD + "/tenant/" + tenant + "/unit/" + unit + "/extra", expectedTD
		case 10:
			return "spiffe://" + expectedTD + "/Tenant/" + tenant + "/unit/" + unit, expectedTD
		case 11:
			return "spiffe://" + expectedTD + "/tenant/" + tenant + "/Unit/" + unit, expectedTD
		default:
			prefix := "spiffe://" + expectedTD + "/"
			return prefix + strings.Repeat("a", identity.MaxIDLen-len(prefix)), expectedTD
		}
	default:
		switch rng.IntN(8) {
		case 0:
			return "spiffe://" + expectedTD + "/gate/" + nonEmptyBadLabel(rng), expectedTD
		case 1:
			bad := genBadControllerName(rng)
			if bad == "" {
				bad = "unit-placement"
			}
			return "spiffe://" + expectedTD + "/controller/" + bad, expectedTD
		case 2:
			return "spiffe://" + expectedTD + "/scheduler/" + nonEmptyBadLabel(rng), expectedTD
		case 3:
			return "spiffe://" + expectedTD + "/live/" + nonEmptyBadLabel(rng), expectedTD
		case 4:
			return "spiffe://" + expectedTD + "/node/" + nonEmptyBadLabel(rng), expectedTD
		case 5:
			return "spiffe://" + expectedTD + "/user/" + nonEmptyBadSubdomain(rng), expectedTD
		case 6:
			u := unit
			if chance(rng, 40) {
				u = "Bad_Unit"
			}
			return "spiffe://" + expectedTD + "/tenant/" + nonEmptyBadLabel(rng) + "/unit/" + u, expectedTD
		default:
			return "spiffe://" + expectedTD + "/tenant/" + tenant + "/unit/" + nonEmptyBadSubdomain(rng), expectedTD
		}
	}
}

func generateIdentityCases(seed uint64, n int) []identityCase {
	rng := rand.New(rand.NewPCG(seed, 0x6964656e74697479))
	cases := make([]identityCase, n)
	for i := range n {
		op := pick(rng, identityOps)
		tc := identityCase{ID: i, Op: op}
		td := genIdentityTD(rng)
		tenant := genKeyspaceLabel(rng)
		unit := genIdentitySubdomain(rng)

		switch op {
		case "parse_trust_domain":
			if chance(rng, 45) {
				tc.Raw = td
			} else {
				tc.Raw = pick(rng, identityBadTDs)
			}
		case "new_gate", "new_scheduler", "new_live", "new_node":
			if chance(rng, 45) {
				tc.TD = td
				tc.Name = genIdentityLabel(rng)
			} else if chance(rng, 35) {
				tc.TD = pick(rng, identityBadTDs)
				tc.Name = pick(rng, identityBadLabels)
			} else {
				tc.TD = td
				tc.Name = pick(rng, identityBadLabels)
			}
		case "new_controller":
			if chance(rng, 45) {
				tc.TD = td
				tc.Name = genValidControllerName(rng)
			} else if chance(rng, 30) {
				tc.TD = pick(rng, identityBadTDs)
				tc.Name = genBadControllerName(rng)
			} else {
				tc.TD = td
				tc.Name = genBadControllerName(rng)
			}
		case "new_user":
			if chance(rng, 45) {
				tc.TD = td
				tc.Name = genIdentitySubdomain(rng)
			} else if chance(rng, 35) {
				tc.TD = pick(rng, identityBadTDs)
				tc.Name = pick(rng, identityBadSubdomains)
			} else {
				tc.TD = td
				tc.Name = pick(rng, identityBadSubdomains)
			}
		case "new_unit":
			if chance(rng, 45) {
				tc.TD = td
				tc.Tenant = tenant
				tc.Unit = unit
			} else {
				switch rng.IntN(3) {
				case 0:
					tc.TD = pick(rng, identityBadTDs)
					tc.Tenant = pick(rng, identityBadLabels)
					tc.Unit = pick(rng, identityBadSubdomains)
				case 1:
					tc.TD = td
					tc.Tenant = pick(rng, identityBadLabels)
					if chance(rng, 50) {
						tc.Unit = pick(rng, identityBadSubdomains)
					} else {
						tc.Unit = unit
					}
				default:
					tc.TD = td
					tc.Tenant = tenant
					tc.Unit = pick(rng, identityBadSubdomains)
				}
			}
		case "parse":
			if chance(rng, 42) {
				tc.ExpectedTD = td
				tc.Raw = genValidIDForKind(rng, td, pick(rng, identityKinds)).uri
			} else {
				tc.Raw, tc.ExpectedTD = genMutatedParseInput(rng, td)
			}
		case "from_principal":
			if chance(rng, 40) {
				spec := genValidIDForKind(rng, td, pick(rng, identityKinds))
				tc.ExpectedTD = td
				tc.PrincipalType = spec.principalType
				tc.PrincipalID = spec.uri
			} else {
				r := rng.IntN(100)
				switch {
				case r < 12:
					tc.ExpectedTD = pick(rng, identityBadTDs)
					tc.PrincipalType = ""
					tc.PrincipalID = ""
				case r < 26:
					tc.ExpectedTD = td
					switch rng.IntN(3) {
					case 0:
						tc.PrincipalType = ""
						tc.PrincipalID = genValidIDForKind(rng, td, pick(rng, identityKinds)).uri
					case 1:
						tc.PrincipalType = pick(rng, identityPrincipalTypes)
						tc.PrincipalID = ""
					default:
						tc.PrincipalType = "Nayutar::Group"
						tc.PrincipalID = ""
					}
				case r < 40:
					tc.ExpectedTD = td
					tc.PrincipalType = pick(rng, []string{"Nayutar::Group", "Nayutar::Tenant", "nayutar::unit", "Nayutar::Admin", "Other::Type"})
					tc.PrincipalID = genValidIDForKind(rng, td, pick(rng, identityKinds)).uri
				case r < 62:
					// Valid principal type paired with a valid SPIFFE ID of a different kind -> invalid_principal.
					spec := genValidIDForKind(rng, td, pick(rng, identityKinds))
					otherType := spec.principalType
					for otherType == spec.principalType {
						otherType = pick(rng, identityPrincipalTypes)
					}
					tc.ExpectedTD = td
					tc.PrincipalType = otherType
					tc.PrincipalID = spec.uri
				default:
					tc.PrincipalType = pick(rng, identityPrincipalTypes)
					tc.PrincipalID, tc.ExpectedTD = genMutatedParseInput(rng, td)
				}
			}
		case "check_tenant":
			kind := pick(rng, identityKinds)
			spec := genValidIDForKind(rng, td, kind)
			tc.Kind = kind
			tc.TD = td
			tc.Tenant = spec.tenant
			tc.Unit = spec.unit
			tc.Name = spec.name
			if chance(rng, 45) {
				tc.Zero = false
				if kind == "unit" {
					tc.TargetTenant = spec.tenant
				} else {
					tc.TargetTenant = tenant
				}
			} else {
				switch rng.IntN(3) {
				case 0:
					tc.Zero = true
					if chance(rng, 50) {
						tc.TargetTenant = tenant
					} else {
						tc.TargetTenant = pick(rng, identityBadLabels)
					}
				case 1:
					tc.Zero = false
					tc.TargetTenant = pick(rng, identityBadLabels)
				default:
					tc.Zero = false
					tc.Kind = "unit"
					tc.Tenant = tenant
					tc.Unit = unit
					tc.Name = ""
					tc.TargetTenant = genDifferentTenant(rng, tenant)
				}
			}
		}
		cases[i] = tc
	}
	return cases
}

func encodeIdentityCases(t *testing.T, cases []identityCase) [][]byte {
	t.Helper()
	encoded := make([][]byte, len(cases))
	for i, tc := range cases {
		assertValidUTF8(t, tc.ID, "raw", tc.Raw)
		assertValidUTF8(t, tc.ID, "td", tc.TD)
		assertValidUTF8(t, tc.ID, "expected_td", tc.ExpectedTD)
		assertValidUTF8(t, tc.ID, "kind", tc.Kind)
		assertValidUTF8(t, tc.ID, "tenant", tc.Tenant)
		assertValidUTF8(t, tc.ID, "unit", tc.Unit)
		assertValidUTF8(t, tc.ID, "name", tc.Name)
		assertValidUTF8(t, tc.ID, "principal_type", tc.PrincipalType)
		assertValidUTF8(t, tc.ID, "principal_id", tc.PrincipalID)
		assertValidUTF8(t, tc.ID, "target_tenant", tc.TargetTenant)
		b, err := json.Marshal(tc)
		if err != nil {
			t.Fatal(err)
		}
		encoded[i] = b
	}
	return encoded
}

func identityErrorCode(err error) (string, error) {
	switch {
	case err == nil:
		return "", nil
	case errors.Is(err, identity.ErrInvalidTrustDomain):
		return "invalid_trust_domain", nil
	case errors.Is(err, identity.ErrInvalidSyntax):
		return "invalid_syntax", nil
	case errors.Is(err, identity.ErrForeignTrustDomain):
		return "foreign_trust_domain", nil
	case errors.Is(err, identity.ErrUnknownKind):
		return "unknown_kind", nil
	case errors.Is(err, identity.ErrInvalidGate):
		return "invalid_gate", nil
	case errors.Is(err, identity.ErrInvalidController):
		return "invalid_controller", nil
	case errors.Is(err, identity.ErrInvalidScheduler):
		return "invalid_scheduler", nil
	case errors.Is(err, identity.ErrInvalidLive):
		return "invalid_live", nil
	case errors.Is(err, identity.ErrInvalidNode):
		return "invalid_node", nil
	case errors.Is(err, identity.ErrInvalidUser):
		return "invalid_user", nil
	case errors.Is(err, identity.ErrInvalidTenant):
		return "invalid_tenant", nil
	case errors.Is(err, identity.ErrInvalidUnit):
		return "invalid_unit", nil
	case errors.Is(err, identity.ErrInvalidPrincipal):
		return "invalid_principal", nil
	case errors.Is(err, identity.ErrTenantMismatch):
		return "tenant_mismatch", nil
	default:
		return "", fmt.Errorf("unclassified error: %v", err)
	}
}

func identityOKResult(caseID int, id identity.ID) identityResult {
	p := id.Principal()
	return identityResult{
		ID:            caseID,
		OK:            true,
		TrustDomain:   id.TrustDomain().String(),
		Kind:          id.Kind().String(),
		Tenant:        id.Tenant(),
		Unit:          id.Unit(),
		Instance:      id.Instance(),
		Controller:    id.Controller(),
		Scheduler:     id.Scheduler(),
		Node:          id.Node(),
		User:          id.User(),
		Path:          id.Path(),
		Canonical:     id.String(),
		ActorID:       id.ActorID(),
		PrincipalType: p.Type,
		PrincipalID:   p.ID,
		TenantScoped:  id.IsTenantScoped(),
	}
}

func identityErrResult(caseID int, err error) (identityResult, error) {
	code, clsErr := identityErrorCode(err)
	if clsErr != nil {
		return identityResult{}, clsErr
	}
	return identityResult{
		ID:    caseID,
		OK:    false,
		Error: code,
	}, nil
}

func buildIdentityForCheck(tc identityCase) (identity.ID, error) {
	td, _ := identity.ParseTrustDomain(tc.TD)
	switch tc.Kind {
	case "gate":
		return identity.NewGate(td, tc.Name)
	case "controller":
		return identity.NewController(td, tc.Name)
	case "scheduler":
		return identity.NewScheduler(td, tc.Name)
	case "live":
		return identity.NewLive(td, tc.Name)
	case "node":
		return identity.NewNode(td, tc.Name)
	case "user":
		return identity.NewUser(td, tc.Name)
	case "unit":
		return identity.NewUnit(td, tc.Tenant, tc.Unit)
	default:
		return identity.ID{}, identity.ErrUnknownKind
	}
}

func runIdentityCase(tc identityCase) (identityResult, error) {
	switch tc.Op {
	case "parse_trust_domain":
		td, err := identity.ParseTrustDomain(tc.Raw)
		if err != nil {
			return identityErrResult(tc.ID, err)
		}
		return identityResult{
			ID:          tc.ID,
			OK:          true,
			TrustDomain: td.String(),
		}, nil
	case "new_gate":
		td, _ := identity.ParseTrustDomain(tc.TD)
		id, err := identity.NewGate(td, tc.Name)
		if err != nil {
			return identityErrResult(tc.ID, err)
		}
		return identityOKResult(tc.ID, id), nil
	case "new_controller":
		td, _ := identity.ParseTrustDomain(tc.TD)
		id, err := identity.NewController(td, tc.Name)
		if err != nil {
			return identityErrResult(tc.ID, err)
		}
		return identityOKResult(tc.ID, id), nil
	case "new_scheduler":
		td, _ := identity.ParseTrustDomain(tc.TD)
		id, err := identity.NewScheduler(td, tc.Name)
		if err != nil {
			return identityErrResult(tc.ID, err)
		}
		return identityOKResult(tc.ID, id), nil
	case "new_live":
		td, _ := identity.ParseTrustDomain(tc.TD)
		id, err := identity.NewLive(td, tc.Name)
		if err != nil {
			return identityErrResult(tc.ID, err)
		}
		return identityOKResult(tc.ID, id), nil
	case "new_node":
		td, _ := identity.ParseTrustDomain(tc.TD)
		id, err := identity.NewNode(td, tc.Name)
		if err != nil {
			return identityErrResult(tc.ID, err)
		}
		return identityOKResult(tc.ID, id), nil
	case "new_user":
		td, _ := identity.ParseTrustDomain(tc.TD)
		id, err := identity.NewUser(td, tc.Name)
		if err != nil {
			return identityErrResult(tc.ID, err)
		}
		return identityOKResult(tc.ID, id), nil
	case "new_unit":
		td, _ := identity.ParseTrustDomain(tc.TD)
		id, err := identity.NewUnit(td, tc.Tenant, tc.Unit)
		if err != nil {
			return identityErrResult(tc.ID, err)
		}
		return identityOKResult(tc.ID, id), nil
	case "parse":
		expectedTD, _ := identity.ParseTrustDomain(tc.ExpectedTD)
		id, err := identity.Parse(tc.Raw, expectedTD)
		if err != nil {
			return identityErrResult(tc.ID, err)
		}
		return identityOKResult(tc.ID, id), nil
	case "from_principal":
		expectedTD, _ := identity.ParseTrustDomain(tc.ExpectedTD)
		p := identity.Principal{Type: tc.PrincipalType, ID: tc.PrincipalID}
		id, err := identity.FromPrincipal(p, expectedTD)
		if err != nil {
			return identityErrResult(tc.ID, err)
		}
		return identityOKResult(tc.ID, id), nil
	case "check_tenant":
		var id identity.ID
		if !tc.Zero {
			var err error
			id, err = buildIdentityForCheck(tc)
			if err != nil {
				return identityErrResult(tc.ID, err)
			}
		}
		if err := id.CheckTenant(tc.TargetTenant); err != nil {
			return identityErrResult(tc.ID, err)
		}
		return identityResult{ID: tc.ID, OK: true}, nil
	default:
		return identityResult{}, fmt.Errorf("unknown identity op %q", tc.Op)
	}
}

func decodeIdentityResult(line []byte) (identityResult, error) {
	trimmed := bytes.TrimSpace(line)
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var rawTop json.RawMessage
	if err := dec.Decode(&rawTop); err != nil {
		return identityResult{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return identityResult{}, fmt.Errorf("unexpected trailing data in result line: %v", err)
	}
	top, err := decodeObject(rawTop,
		"id", "ok", "error", "trust_domain", "kind", "tenant", "unit",
		"instance", "controller", "scheduler", "node", "user",
		"path", "canonical", "actor_id", "principal_type", "principal_id", "tenant_scoped",
	)
	if err != nil {
		return identityResult{}, err
	}
	var r identityResult
	if r.ID, err = decodeNonNegInt(top["id"]); err != nil {
		return identityResult{}, fmt.Errorf("id: %w", err)
	}
	if err := decodeStrictJSON(top["ok"], &r.OK); err != nil {
		return identityResult{}, fmt.Errorf("ok: %w", err)
	}
	if r.Error, err = decodeString(top["error"]); err != nil {
		return identityResult{}, fmt.Errorf("error: %w", err)
	}
	if r.TrustDomain, err = decodeString(top["trust_domain"]); err != nil {
		return identityResult{}, fmt.Errorf("trust_domain: %w", err)
	}
	if r.Kind, err = decodeString(top["kind"]); err != nil {
		return identityResult{}, fmt.Errorf("kind: %w", err)
	}
	if r.Tenant, err = decodeString(top["tenant"]); err != nil {
		return identityResult{}, fmt.Errorf("tenant: %w", err)
	}
	if r.Unit, err = decodeString(top["unit"]); err != nil {
		return identityResult{}, fmt.Errorf("unit: %w", err)
	}
	if r.Instance, err = decodeString(top["instance"]); err != nil {
		return identityResult{}, fmt.Errorf("instance: %w", err)
	}
	if r.Controller, err = decodeString(top["controller"]); err != nil {
		return identityResult{}, fmt.Errorf("controller: %w", err)
	}
	if r.Scheduler, err = decodeString(top["scheduler"]); err != nil {
		return identityResult{}, fmt.Errorf("scheduler: %w", err)
	}
	if r.Node, err = decodeString(top["node"]); err != nil {
		return identityResult{}, fmt.Errorf("node: %w", err)
	}
	if r.User, err = decodeString(top["user"]); err != nil {
		return identityResult{}, fmt.Errorf("user: %w", err)
	}
	if r.Path, err = decodeString(top["path"]); err != nil {
		return identityResult{}, fmt.Errorf("path: %w", err)
	}
	if r.Canonical, err = decodeString(top["canonical"]); err != nil {
		return identityResult{}, fmt.Errorf("canonical: %w", err)
	}
	if r.ActorID, err = decodeString(top["actor_id"]); err != nil {
		return identityResult{}, fmt.Errorf("actor_id: %w", err)
	}
	if r.PrincipalType, err = decodeString(top["principal_type"]); err != nil {
		return identityResult{}, fmt.Errorf("principal_type: %w", err)
	}
	if r.PrincipalID, err = decodeString(top["principal_id"]); err != nil {
		return identityResult{}, fmt.Errorf("principal_id: %w", err)
	}
	if err := decodeStrictJSON(top["tenant_scoped"], &r.TenantScoped); err != nil {
		return identityResult{}, fmt.Errorf("tenant_scoped: %w", err)
	}
	return r, nil
}

func compareIdentityResult(want, got identityResult) string {
	switch {
	case want.ID != got.ID:
		return fmt.Sprintf("id mismatch: lean=%d go=%d", want.ID, got.ID)
	case want.OK != got.OK:
		return fmt.Sprintf("ok mismatch: lean=%v go=%v", want.OK, got.OK)
	case want.Error != got.Error:
		return fmt.Sprintf("error mismatch: lean=%q go=%q", want.Error, got.Error)
	case want.TrustDomain != got.TrustDomain:
		return fmt.Sprintf("trust_domain mismatch: lean=%q go=%q", want.TrustDomain, got.TrustDomain)
	case want.Kind != got.Kind:
		return fmt.Sprintf("kind mismatch: lean=%q go=%q", want.Kind, got.Kind)
	case want.Tenant != got.Tenant:
		return fmt.Sprintf("tenant mismatch: lean=%q go=%q", want.Tenant, got.Tenant)
	case want.Unit != got.Unit:
		return fmt.Sprintf("unit mismatch: lean=%q go=%q", want.Unit, got.Unit)
	case want.Instance != got.Instance:
		return fmt.Sprintf("instance mismatch: lean=%q go=%q", want.Instance, got.Instance)
	case want.Controller != got.Controller:
		return fmt.Sprintf("controller mismatch: lean=%q go=%q", want.Controller, got.Controller)
	case want.Scheduler != got.Scheduler:
		return fmt.Sprintf("scheduler mismatch: lean=%q go=%q", want.Scheduler, got.Scheduler)
	case want.Node != got.Node:
		return fmt.Sprintf("node mismatch: lean=%q go=%q", want.Node, got.Node)
	case want.User != got.User:
		return fmt.Sprintf("user mismatch: lean=%q go=%q", want.User, got.User)
	case want.Path != got.Path:
		return fmt.Sprintf("path mismatch: lean=%q go=%q", want.Path, got.Path)
	case want.Canonical != got.Canonical:
		return fmt.Sprintf("canonical mismatch: lean=%q go=%q", want.Canonical, got.Canonical)
	case want.ActorID != got.ActorID:
		return fmt.Sprintf("actor_id mismatch: lean=%q go=%q", want.ActorID, got.ActorID)
	case want.PrincipalType != got.PrincipalType:
		return fmt.Sprintf("principal_type mismatch: lean=%q go=%q", want.PrincipalType, got.PrincipalType)
	case want.PrincipalID != got.PrincipalID:
		return fmt.Sprintf("principal_id mismatch: lean=%q go=%q", want.PrincipalID, got.PrincipalID)
	case want.TenantScoped != got.TenantScoped:
		return fmt.Sprintf("tenant_scoped mismatch: lean=%v go=%v", want.TenantScoped, got.TenantScoped)
	default:
		return ""
	}
}

func leanIdentityResults(t *testing.T, cases []identityCase) ([][]byte, [][]byte, []identityResult) {
	t.Helper()
	encoded := encodeIdentityCases(t, cases)
	lines, err := RunModel("identity", encoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != len(cases) {
		t.Fatalf("RunModel returned %d lines, want %d", len(lines), len(cases))
	}
	results := make([]identityResult, len(lines))
	for i, line := range lines {
		res, err := decodeIdentityResult(line)
		if err != nil {
			t.Fatalf("id=%d decode error: %v\ncase: %s\nlean: %s", cases[i].ID, err, encoded[i], line)
		}
		results[i] = res
	}
	return encoded, lines, results
}

func TestIdentityMatchesLeanModel(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateIdentityCases(cfg.Seed, cfg.Cases)
	encoded, leanLines, leanResults := leanIdentityResults(t, cases)

	repro := fmt.Sprintf("NAYUTAR_DRT_SEED=%d NAYUTAR_DRT_CASES=%d go test -tags drt -run '^TestIdentityMatchesLeanModel$' ./core/drt/...", cfg.Seed, cfg.Cases)
	accepted := 0
	for i, tc := range cases {
		goRes, err := runIdentityCase(tc)
		if err != nil {
			t.Fatalf("seed=%d id=%d go error: %v\ncase: %s\nlean: %s\nreproduce: %s",
				cfg.Seed, tc.ID, err, encoded[i], leanLines[i], repro)
		}
		if diff := compareIdentityResult(leanResults[i], goRes); diff != "" {
			goJSON, marshalErr := json.Marshal(goRes)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			t.Fatalf("seed=%d id=%d mismatch (%s)\ncase: %s\nlean: %s\ngo:   %s\nreproduce: %s",
				cfg.Seed, tc.ID, diff, encoded[i], leanLines[i], goJSON, repro)
		}
		if goRes.OK {
			accepted++
		}
	}
	t.Logf("compared %d cases (seed=%d, accepted=%d/%d = %.1f%%)", len(cases), cfg.Seed, accepted, len(cases), 100.0*float64(accepted)/float64(len(cases)))
}

func TestIdentityCasesReachEveryOutcome(t *testing.T) {
	cases := generateIdentityCases(1, 4000)
	_, _, results := leanIdentityResults(t, cases)

	seen := map[string]int{}
	for i, tc := range cases {
		res := results[i]
		seen[fmt.Sprintf("%s/ok=%v", tc.Op, res.OK)]++
		if !res.OK {
			seen["error/"+res.Error]++
		} else if res.Kind != "" {
			seen[fmt.Sprintf("%s/kind=%s", tc.Op, res.Kind)]++
		}
	}

	var expected []string
	for _, op := range identityOps {
		expected = append(expected, op+"/ok=true", op+"/ok=false")
	}
	for _, code := range identityErrorCodes {
		expected = append(expected, "error/"+code)
	}
	for _, kind := range identityKinds {
		expected = append(expected, "parse/kind="+kind, "from_principal/kind="+kind)
	}

	var missing []string
	for _, outcome := range expected {
		if seen[outcome] == 0 {
			missing = append(missing, outcome)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("missing outcomes: %s", strings.Join(missing, ", "))
	}
}

func TestGenerateIdentityCasesIsDeterministic(t *testing.T) {
	a := bytes.Join(encodeIdentityCases(t, generateIdentityCases(1, 100)), []byte("\n"))
	b := bytes.Join(encodeIdentityCases(t, generateIdentityCases(1, 100)), []byte("\n"))
	c := bytes.Join(encodeIdentityCases(t, generateIdentityCases(2, 100)), []byte("\n"))

	if !bytes.Equal(a, b) {
		t.Fatal("same seed produced different encoded cases")
	}
	if bytes.Equal(a, c) {
		t.Fatal("different seeds produced identical encoded cases")
	}
}

func TestIdentityComparisonDetectsEveryFieldMutation(t *testing.T) {
	cases := generateIdentityCases(1, 200)
	_, leanLines, results := leanIdentityResults(t, cases)

	applied := map[string]int{}
	assertDetects := func(kind string, orig identityResult, mutate func(r *identityResult)) {
		t.Helper()
		mut := orig
		mutate(&mut)
		applied[kind]++
		if compareIdentityResult(orig, mut) == "" {
			t.Fatalf("mutation %q on case %d was not detected", kind, orig.ID)
		}
	}

	for _, orig := range results {
		assertDetects("id+1", orig, func(r *identityResult) { r.ID++ })
		assertDetects("flip-ok", orig, func(r *identityResult) { r.OK = !r.OK })
		assertDetects("error-changed", orig, func(r *identityResult) { r.Error += "x" })
		assertDetects("td-changed", orig, func(r *identityResult) { r.TrustDomain += "x" })
		assertDetects("kind-changed", orig, func(r *identityResult) { r.Kind += "x" })
		assertDetects("tenant-changed", orig, func(r *identityResult) { r.Tenant += "x" })
		assertDetects("unit-changed", orig, func(r *identityResult) { r.Unit += "x" })
		assertDetects("instance-changed", orig, func(r *identityResult) { r.Instance += "x" })
		assertDetects("controller-changed", orig, func(r *identityResult) { r.Controller += "x" })
		assertDetects("scheduler-changed", orig, func(r *identityResult) { r.Scheduler += "x" })
		assertDetects("node-changed", orig, func(r *identityResult) { r.Node += "x" })
		assertDetects("user-changed", orig, func(r *identityResult) { r.User += "x" })
		assertDetects("path-changed", orig, func(r *identityResult) { r.Path += "x" })
		assertDetects("canonical-changed", orig, func(r *identityResult) { r.Canonical += "x" })
		assertDetects("actor-changed", orig, func(r *identityResult) { r.ActorID += "x" })
		assertDetects("ptype-changed", orig, func(r *identityResult) { r.PrincipalType += "x" })
		assertDetects("pid-changed", orig, func(r *identityResult) { r.PrincipalID += "x" })
		assertDetects("scoped-flipped", orig, func(r *identityResult) { r.TenantScoped = !r.TenantScoped })
	}

	for _, kind := range []string{
		"id+1", "flip-ok", "error-changed", "td-changed", "kind-changed",
		"tenant-changed", "unit-changed", "instance-changed", "controller-changed",
		"scheduler-changed", "node-changed", "user-changed", "path-changed",
		"canonical-changed", "actor-changed", "ptype-changed", "pid-changed", "scoped-flipped",
	} {
		if applied[kind] == 0 {
			t.Errorf("mutation %q was never applicable across %d cases", kind, len(cases))
		}
	}

	var raw map[string]any
	if err := json.Unmarshal(leanLines[0], &raw); err != nil {
		t.Fatal(err)
	}
	raw["extra"] = 1
	withExtra, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	invalidLines := []struct {
		name string
		line string
	}{
		{"unknown top-level field", string(withExtra)},
		{"missing id", `{"ok":false,"error":"invalid_syntax","trust_domain":"","kind":"","tenant":"","unit":"","instance":"","controller":"","scheduler":"","node":"","user":"","path":"","canonical":"","actor_id":"","principal_type":"","principal_id":"","tenant_scoped":false}`},
		{"missing tenant_scoped", `{"id":0,"ok":false,"error":"invalid_syntax","trust_domain":"","kind":"","tenant":"","unit":"","instance":"","controller":"","scheduler":"","node":"","user":"","path":"","canonical":"","actor_id":"","principal_type":"","principal_id":""}`},
		{"trailing object", `{"id":0,"ok":false,"error":"invalid_syntax","trust_domain":"","kind":"","tenant":"","unit":"","instance":"","controller":"","scheduler":"","node":"","user":"","path":"","canonical":"","actor_id":"","principal_type":"","principal_id":"","tenant_scoped":false}{"id":1}`},
		{"non-bool tenant_scoped", `{"id":0,"ok":false,"error":"invalid_syntax","trust_domain":"","kind":"","tenant":"","unit":"","instance":"","controller":"","scheduler":"","node":"","user":"","path":"","canonical":"","actor_id":"","principal_type":"","principal_id":"","tenant_scoped":"false"}`},
	}
	for _, tc := range invalidLines {
		if _, err := decodeIdentityResult([]byte(tc.line)); err == nil {
			t.Errorf("decodeIdentityResult accepted %s: %s", tc.name, tc.line)
		}
	}
}
