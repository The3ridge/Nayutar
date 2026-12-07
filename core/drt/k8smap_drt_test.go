//go:build drt

package drt

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/k8smap"
	"github.com/Kaikei-e/Nayutar/core/resource/orderedset"
)

type wireKrmValue struct {
	v k8smap.KrmValue
}

func (w wireKrmValue) MarshalJSON() ([]byte, error) {
	switch val := w.v.(type) {
	case k8smap.KrmNull:
		return json.Marshal(struct {
			Null bool `json:"null"`
		}{true})
	case k8smap.KrmBool:
		return json.Marshal(struct {
			B bool `json:"b"`
		}{bool(val)})
	case k8smap.KrmInt:
		return json.Marshal(struct {
			I string `json:"i"`
		}{strconv.FormatInt(int64(val), 10)})
	case k8smap.KrmString:
		return json.Marshal(struct {
			S string `json:"s"`
		}{string(val)})
	case k8smap.KrmArray:
		items := make([]wireKrmValue, len(val))
		for i, item := range val {
			items[i] = wireKrmValue{item}
		}
		return json.Marshal(struct {
			A []wireKrmValue `json:"a"`
		}{items})
	case k8smap.KrmObject:
		pairs := make([][2]any, len(val.Fields))
		for i, f := range val.Fields {
			pairs[i] = [2]any{f.Key, wireKrmValue{f.Value}}
		}
		return json.Marshal(struct {
			O [][2]any `json:"o"`
		}{pairs})
	default:
		return nil, fmt.Errorf("unsupported krm value type %T", w.v)
	}
}

type k8sMapCase struct {
	ID     int
	Op     string
	Tenant string
	Doc    lkal.Record
	Mode   k8smap.Mode
	Krm    k8smap.KrmObject
}

func (c k8sMapCase) MarshalJSON() ([]byte, error) {
	switch c.Op {
	case "toKRM":
		return json.Marshal(struct {
			ID     int       `json:"id"`
			Op     string    `json:"op"`
			Tenant string    `json:"tenant"`
			Doc    wireValue `json:"doc"`
		}{c.ID, c.Op, c.Tenant, wireValue{c.Doc}})
	case "fromKRM":
		return json.Marshal(struct {
			ID   int          `json:"id"`
			Op   string       `json:"op"`
			Mode string       `json:"mode"`
			Krm  wireKrmValue `json:"krm"`
		}{c.ID, c.Op, c.Mode.String(), wireKrmValue{c.Krm}})
	default:
		return nil, fmt.Errorf("unknown k8smap op %q", c.Op)
	}
}

type k8sMapResult struct {
	ID            int
	Op            string
	OK            bool
	Err           string
	Primary       k8smap.KrmObject
	Baseline      *k8smap.KrmObject
	Tenant        string
	Doc           lkal.Record
	DroppedFields []string
}

var (
	k8sMapErrClasses = []string{
		"malformed",
		"unsupportedKind",
		"unsupportedFeature",
		"tenantBoundary",
		"refTarget",
	}

	k8sMapRequiredBuckets = []string{
		"toKRM/ok",
		"toKRM/malformed",
		"toKRM/unsupportedKind",
		"toKRM/unsupportedFeature",
		"toKRM/tenantBoundary",
		"toKRM/refTarget",
		"fromKRM-strict/ok",
		"fromKRM-strict/malformed",
		"fromKRM-strict/unsupportedKind",
		"fromKRM-strict/unsupportedFeature",
		"fromKRM-strict/tenantBoundary",
		"fromKRM-strict/refTarget",
		"fromKRM-oracleProject/ok",
		"fromKRM-oracleProject/malformed",
		"fromKRM-oracleProject/unsupportedKind",
		"fromKRM-oracleProject/unsupportedFeature",
		"fromKRM-oracleProject/tenantBoundary",
		"fromKRM-oracleProject/refTarget",
	}

	kmTenants               = []string{"alpha", "beta-1", "prod", "t0", "team-west"}
	kmBadTenants            = []string{"", "Bad", "a_b", "-lead", "trail-", "a.b", "a/b"}
	kmObjNames              = []string{"web", "api-v1", "worker-0", "db", "cfg", "allow-web"}
	kmContainerNames        = []string{"app", "web", "sidecar", "worker", "proxy", "api", "metrics", "logger"}
	kmRuntimeClasses        = []string{"kata", "gvisor", "crun"}
	kmDottedRuntimeClasses  = []string{"kata.v2", "runtime.kata.v2", "gvisor.runsc.v1"}
	kmInvalidRuntimeClasses = []string{"Bad_RC!", "kata..v2", "-lead", "trail."}
	kmImages                = []string{"ghcr.io/example/app:1.0", "busybox:1.36", "registry.local/svc@sha256:abcdef"}
	kmCIDRs                 = []string{"10.0.0.0/24", "192.168.1.10/32", "2001:db8::/32", "fd00::1/128"}
	kmBadCIDRs              = []string{"10.0.0.1/24", "10.0.0.0/33", "256.0.0.0/8", "10.0.0.0", "2001:db8::1/64", "2001::db8::/64"}
	kmEnvKeys               = []string{"PORT", "LOG_LEVEL", "APP_ENV", "MODE", "_INTERNAL"}
	kmDataKeys              = []string{"db.url", "token", "app_cfg", "cert-pem", "key1"}
	kmMountKeys             = []string{"data", "cache-dir", "cfg.vol", "logs_0"}
	kmNodes                 = []string{"node-0", "node-1", "worker-a"}
	kmDottedNodes           = []string{"ip-10-0-0-1.ec2.internal", "worker-0.us-east.cluster.local", "k8s.node.1"}
	kmSecretPlain           = []string{"", "secret", "admin", "p@ss!word", "日本語"}
	kmBadBase64             = []string{"hunter2!", "abc", "AB==", "YWRt\naW4=", "===="}
	kmNonUTF8Base64         = []string{"//4=", "gA==", "/+8="}
	kmUIDs                  = []string{
		"01234567-89ab-cdef-0123-456789abcdef",
		"fedcba98-7654-3210-fedc-ba9876543210",
		"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
	}
	kmTimestamps = []string{"2026-01-02T03:04:05Z", "2026-06-15T12:30:45Z", "2026-11-20T16:02:03Z"}
	kmCondTypes  = []string{"Ready", "Available", "Degraded", "Synced"}
	kmReasons    = []string{"Reconciled", "AllReady", "Starting_Up", "ConfigApplied:v1"}
)

func krmObj(fields ...k8smap.KrmField) k8smap.KrmObject {
	return k8smap.KrmObject{Fields: fields}
}

func krmFld(k string, v k8smap.KrmValue) k8smap.KrmField {
	return k8smap.KrmField{Key: k, Value: v}
}

func krmSetField(o k8smap.KrmObject, key string, val k8smap.KrmValue) k8smap.KrmObject {
	out := k8smap.CloneKrmObject(o)
	for i, f := range out.Fields {
		if f.Key == key {
			out.Fields[i].Value = k8smap.CloneKrm(val)
			return out
		}
	}
	out.Fields = append(out.Fields, krmFld(key, k8smap.CloneKrm(val)))
	return out
}

func krmDropField(o k8smap.KrmObject, key string) k8smap.KrmObject {
	out := k8smap.CloneKrmObject(o)
	filtered := out.Fields[:0]
	for _, f := range out.Fields {
		if f.Key != key {
			filtered = append(filtered, f)
		}
	}
	out.Fields = filtered
	return out
}

func krmShuffleValue(rng *rand.Rand, v k8smap.KrmValue) k8smap.KrmValue {
	switch val := v.(type) {
	case k8smap.KrmObject:
		return krmShuffleObject(rng, val)
	case k8smap.KrmArray:
		out := make(k8smap.KrmArray, len(val))
		for i, elem := range val {
			out[i] = krmShuffleValue(rng, elem)
		}
		return out
	default:
		return val
	}
}

func krmShuffleObject(rng *rand.Rand, o k8smap.KrmObject) k8smap.KrmObject {
	fields := make([]k8smap.KrmField, len(o.Fields))
	for i, f := range o.Fields {
		fields[i] = krmFld(f.Key, krmShuffleValue(rng, f.Value))
	}
	rng.Shuffle(len(fields), func(i, j int) {
		fields[i], fields[j] = fields[j], fields[i]
	})
	return k8smap.KrmObject{Fields: fields}
}

func genKMEnvelopeMeta(rng *rand.Rand, group, kind, name string) lkal.Record {
	fields := []lkal.Field{
		envField("kind", lkal.String(kind)),
		envField("name", lkal.String(name)),
	}
	if group != "" {
		fields = append(fields, envField("group", lkal.String(group)))
	}
	if chance(rng, 55) {
		lbls := []lkal.Field{envField("app", lkal.String(name))}
		if chance(rng, 50) {
			lbls = append(lbls, envField("tier", lkal.String(pick(rng, []string{"web", "api", "db"}))))
		}
		fields = append(fields, envField("labels", lkal.Record{Fields: lbls}))
	}
	if chance(rng, 45) {
		fields = append(fields, envField("uid", lkal.String(pick(rng, kmUIDs))))
	}
	if chance(rng, 45) {
		fields = append(fields, envField("generation", lkal.Int(int64(1+rng.IntN(5)))))
	}
	if chance(rng, 40) {
		fields = append(fields, envField("revision", lkal.Int(int64(1+rng.IntN(200)))))
	}
	return envShuffleRecord(rng, lkal.Record{Fields: fields})
}

func genKMConditions(rng *rand.Rand) lkal.Record {
	n := 1 + rng.IntN(2)
	types := slices.Clone(kmCondTypes)
	rng.Shuffle(len(types), func(i, j int) { types[i], types[j] = types[j], types[i] })
	fields := make([]lkal.Field, 0, n)
	for i := range n {
		cf := []lkal.Field{
			envField("state", lkal.Enum(pick(rng, []string{"true", "false", "unknown"}))),
			envField("reason", lkal.String(pick(rng, kmReasons))),
		}
		if chance(rng, 60) {
			cf = append(cf, envField("since", lkal.String(pick(rng, kmTimestamps))))
		}
		fields = append(fields, envField(types[i], envShuffleRecord(rng, lkal.Record{Fields: cf})))
	}
	return envShuffleRecord(rng, lkal.Record{Fields: fields})
}

func genKMContainerNames(rng *rand.Rand, n int) []string {
	if n > len(kmContainerNames) {
		names := make([]string, n)
		for i := range n {
			names[i] = fmt.Sprintf("peer-%02d", n-i)
		}
		return names
	}
	pool := slices.Clone(kmContainerNames)
	rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	return pool[:n]
}

func genKMUnitTemplateAndRefs(rng *rand.Rand, requireAlwaysRestart bool) ([]lkal.Field, lkal.Record, bool, []string) {
	n := 1 + rng.IntN(4)
	if chance(rng, 4) {
		n = 32
	}
	cNames := genKMContainerNames(rng, n)
	shareVol := n >= 2 && n <= 4 && chance(rng, 55)

	cFields := make([]lkal.Field, 0, n)
	usedEnv0 := map[string]bool{}
	for i, cName := range cNames {
		cf := []lkal.Field{
			envField("order", lkal.Int(orderedset.Step*int64(i+1))),
			envField("image", lkal.String(pick(rng, kmImages))),
		}
		if n <= 4 {
			if chance(rng, 35) {
				cf = append(cf, envField("command", lkal.List{lkal.String("/bin/app")}))
			}
			if chance(rng, 35) {
				cf = append(cf, envField("args", lkal.List{lkal.String("--serve"), lkal.String("8080")}))
			}
			if chance(rng, 55) {
				ne := 1 + rng.IntN(2)
				keys := slices.Clone(kmEnvKeys)
				rng.Shuffle(len(keys), func(a, b int) { keys[a], keys[b] = keys[b], keys[a] })
				ef := make([]lkal.Field, 0, ne)
				for j := range ne {
					if i == 0 {
						usedEnv0[keys[j]] = true
					}
					ef = append(ef, envField(keys[j], lkal.String(pick(rng, []string{"8080", "info", "prod", ""}))))
				}
				cf = append(cf, envField("env", envShuffleRecord(rng, lkal.Record{Fields: ef})))
			}
			var mf []lkal.Field
			if shareVol && (i == 0 || i == 1) {
				mRec := []lkal.Field{
					envField("source", lkal.String("/var/lib/shared")),
					envField("destination", lkal.String(fmt.Sprintf("/mnt/shared-%d", i))),
				}
				if i == 1 {
					mRec = append(mRec, envField("options", lkal.List{lkal.String("ro")}))
				}
				mf = append(mf, envField("shared-vol", envShuffleRecord(rng, lkal.Record{Fields: mRec})))
			}
			if chance(rng, 45) {
				nm := 1 + rng.IntN(2)
				mkeys := slices.Clone(kmMountKeys)
				rng.Shuffle(len(mkeys), func(a, b int) { mkeys[a], mkeys[b] = mkeys[b], mkeys[a] })
				for j := range nm {
					mk := fmt.Sprintf("%s-%d", mkeys[j], i)
					mRec := []lkal.Field{
						envField("source", lkal.String(fmt.Sprintf("/var/lib/%s", mk))),
						envField("destination", lkal.String(fmt.Sprintf("/mnt/%s", mk))),
					}
					if chance(rng, 30) {
						mRec = append(mRec, envField("type", lkal.String("bind")))
					}
					if chance(rng, 50) {
						mRec = append(mRec, envField("options", lkal.List{lkal.String("ro")}))
					}
					mf = append(mf, envField(mk, envShuffleRecord(rng, lkal.Record{Fields: mRec})))
				}
			}
			if len(mf) > 0 {
				cf = append(cf, envField("mounts", envShuffleRecord(rng, lkal.Record{Fields: mf})))
			}
			if chance(rng, 30) {
				cf = append(cf, envField("workingDir", lkal.String("/app")))
			}
		}
		cFields = append(cFields, envField(cName, envShuffleRecord(rng, lkal.Record{Fields: cf})))
	}

	tf := []lkal.Field{
		envField("containers", envShuffleRecord(rng, lkal.Record{Fields: cFields})),
	}
	switch rng.IntN(3) {
	case 0:
		tf = append(tf, envField("runtimeClass", lkal.String("runc")))
	case 1:
		tf = append(tf, envField("runtimeClass", lkal.String(pick(rng, kmRuntimeClasses))))
	}
	if requireAlwaysRestart {
		tf = append(tf, envField("restart", lkal.Enum("always")))
	} else if chance(rng, 65) {
		tf = append(tf, envField("restart", lkal.Enum(pick(rng, []string{"never", "onFailure", "always"}))))
	}
	if chance(rng, 65) {
		tf = append(tf, envField("stopGraceMs", lkal.Int(int64((1+rng.IntN(5))*1000))))
	}
	if chance(rng, 25) {
		tf = append(tf, envField("backoffBaseMs", lkal.Int(1000)))
	}
	if chance(rng, 25) {
		tf = append(tf, envField("backoffMaxMs", lkal.Int(300000)))
	}
	if chance(rng, 25) {
		tf = append(tf, envField("backoffResetMs", lkal.Int(60000)))
	}

	var refsRec lkal.Record
	hasRefs := false
	if n == 1 && chance(rng, 65) {
		rfields := []lkal.Field{}
		if !usedEnv0["DB_PASS"] {
			rfields = append(rfields, envField("DB_PASS", lkal.Ref{"secret", "db-creds", "spec", "data", "password"}))
		}
		if chance(rng, 65) && !usedEnv0["APP_CONF"] {
			rfields = append(rfields, envField("APP_CONF", lkal.Ref{"configmap", "app-cfg", "spec", "data", "mode"}))
		}
		if chance(rng, 60) {
			tk := pick(rng, []string{"secret", "configmap"})
			rfields = append(rfields, envField("bulk_env", lkal.Ref{tk, "shared-cfg"}))
		}
		if len(rfields) > 0 {
			refsRec = envShuffleRecord(rng, lkal.Record{Fields: rfields})
			hasRefs = true
		}
	}
	return tf, refsRec, hasRefs, cNames
}

func genValidEnvelope(rng *rand.Rand, kind k8smap.ResourceKind) lkal.Record {
	name := pick(rng, kmObjNames)
	switch kind {
	case k8smap.KindWorkload:
		tf, refsRec, hasRefs, _ := genKMUnitTemplateAndRefs(rng, true)
		sf := []lkal.Field{
			envField("replicas", lkal.Int(int64(rng.IntN(5)))),
			envField("template", envShuffleRecord(rng, lkal.Record{Fields: tf})),
		}
		if hasRefs {
			sf = append(sf, envField("refs", refsRec))
		}
		top := []lkal.Field{
			envField("meta", genKMEnvelopeMeta(rng, "work.nayutar", "workload", name)),
			envField("spec", envShuffleRecord(rng, lkal.Record{Fields: sf})),
		}
		if chance(rng, 55) {
			stf := []lkal.Field{
				envField("observedGeneration", lkal.Int(1)),
				envField("currentUnits", lkal.Int(2)),
				envField("readyUnits", lkal.Int(1)),
			}
			if chance(rng, 60) {
				stf = append(stf, envField("condition", genKMConditions(rng)))
			}
			top = append(top, envField("status", envShuffleRecord(rng, lkal.Record{Fields: stf})))
		}
		return envShuffleRecord(rng, lkal.Record{Fields: top})

	case k8smap.KindUnit:
		sf, refsRec, hasRefs, cNames := genKMUnitTemplateAndRefs(rng, false)
		if hasRefs {
			sf = append(sf, envField("refs", refsRec))
		}
		if chance(rng, 55) {
			sf = append(sf, envField("placement", envShuffleRecord(rng, envRec(
				envField("node", lkal.String(pick(rng, kmNodes))),
				envField("epoch", lkal.Int(1)),
			))))
		}
		top := []lkal.Field{
			envField("meta", genKMEnvelopeMeta(rng, "work.nayutar", "unit", name)),
			envField("spec", envShuffleRecord(rng, lkal.Record{Fields: sf})),
		}
		if chance(rng, 65) {
			stf := []lkal.Field{}
			phase := ""
			if chance(rng, 85) {
				phase = pick(rng, []string{"pending", "running", "succeeded", "failed"})
				stf = append(stf, envField("phase", lkal.Enum(phase)))
			}
			if chance(rng, 50) {
				stf = append(stf, envField("observedGeneration", lkal.Int(1)))
			}
			if chance(rng, 75) {
				m := min(len(cNames), 4)
				csFields := make([]lkal.Field, 0, m)
				allZeroExited := true
				var singleExit int64
				singleHasExit := false
				forceAllZero := phase == "succeeded" && m > 1 && chance(rng, 60)
				for i := range m {
					if forceAllZero {
						csFields = append(csFields, envField(cNames[i], envShuffleRecord(rng, envRec(
							envField("state", lkal.Enum("exited")),
							envField("lastExitCode", lkal.Int(0)),
						))))
						continue
					}
					st := pick(rng, []string{"pending", "running", "exited"})
					cf := []lkal.Field{envField("state", lkal.Enum(st))}
					hasCode := false
					var code int64
					if st == "exited" {
						hasCode = true
						code = int64(rng.IntN(3))
						cf = append(cf, envField("lastExitCode", lkal.Int(code)))
					} else if chance(rng, 45) {
						hasCode = true
						code = int64(1 + rng.IntN(3))
						cf = append(cf, envField("lastExitCode", lkal.Int(code)))
					}
					if st != "exited" || !hasCode || code != 0 {
						allZeroExited = false
					}
					if m == 1 {
						singleHasExit = hasCode
						singleExit = code
					}
					csFields = append(csFields, envField(cNames[i], envShuffleRecord(rng, lkal.Record{Fields: cf})))
				}
				stf = append(stf, envField("containers", envShuffleRecord(rng, lkal.Record{Fields: csFields})))
				if chance(rng, 60) {
					stf = append(stf, envField("restartCount", lkal.Int(int64(rng.IntN(4)))))
				}
				if m == 1 {
					if singleHasExit {
						stf = append(stf, envField("lastExitCode", lkal.Int(singleExit)))
					}
				} else if phase == "succeeded" && allZeroExited {
					stf = append(stf, envField("lastExitCode", lkal.Int(0)))
				}
			}
			if chance(rng, 50) {
				stf = append(stf, envField("condition", genKMConditions(rng)))
			}
			if len(stf) > 0 {
				top = append(top, envField("status", envShuffleRecord(rng, lkal.Record{Fields: stf})))
			}
		}
		return envShuffleRecord(rng, lkal.Record{Fields: top})

	case k8smap.KindSecret, k8smap.KindConfigMap:
		kindStr := "secret"
		if kind == k8smap.KindConfigMap {
			kindStr = "configmap"
		}
		top := []lkal.Field{envField("meta", genKMEnvelopeMeta(rng, "", kindStr, name))}
		if chance(rng, 75) {
			n := 1 + rng.IntN(2)
			keys := slices.Clone(kmDataKeys)
			rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
			df := make([]lkal.Field, 0, n)
			for i := range n {
				val := fmt.Sprintf("val-%d", i)
				if kind == k8smap.KindSecret {
					val = pick(rng, kmSecretPlain)
				}
				df = append(df, envField(keys[i], lkal.String(val)))
			}
			top = append(top, envField("spec", envRec(envField("data", envShuffleRecord(rng, lkal.Record{Fields: df})))))
		}
		return envShuffleRecord(rng, lkal.Record{Fields: top})

	default:
		sf := []lkal.Field{}
		if chance(rng, 75) {
			sf = append(sf, envField("intraTenant", lkal.Enum(pick(rng, []string{"allow", "deny"}))))
		}
		if chance(rng, 80) {
			nIng := rng.IntN(3)
			nEgr := rng.IntN(3)
			if nIng == 0 && nEgr == 0 {
				nIng = 1
			}
			var rfields []lkal.Field
			ord := int64(orderedset.Step)
			addRule := func(key, dir string) {
				rf := []lkal.Field{
					envField("order", lkal.Int(ord)),
					envField("direction", lkal.Enum(dir)),
				}
				ord += orderedset.Step
				if chance(rng, 50) {
					rf = append(rf, envField("peerTenant", lkal.String(pick(rng, kmTenants))))
				} else {
					rf = append(rf, envField("peerCIDR", lkal.String(pick(rng, kmCIDRs))))
				}
				proto := pick(rng, []string{"any", "tcp", "udp"})
				if proto != "any" || chance(rng, 50) {
					rf = append(rf, envField("protocol", lkal.Enum(proto)))
				}
				if (proto == "tcp" || proto == "udp") && chance(rng, 70) {
					lo := int64(80 + rng.IntN(100))
					hi := lo
					if chance(rng, 50) {
						hi = lo + int64(1+rng.IntN(20))
					}
					rf = append(rf, envField("ports", envShuffleRecord(rng, envRec(
						envField("min", lkal.Int(lo)),
						envField("max", lkal.Int(hi)),
					))))
				}
				rfields = append(rfields, envField(key, envShuffleRecord(rng, lkal.Record{Fields: rf})))
			}
			for i := range nIng {
				addRule(fmt.Sprintf("ingress-%d", i), "ingress")
			}
			for i := range nEgr {
				addRule(fmt.Sprintf("egress-%d", i), "egress")
			}
			sf = append(sf, envField("rules", envShuffleRecord(rng, lkal.Record{Fields: rfields})))
		}
		top := []lkal.Field{
			envField("meta", genKMEnvelopeMeta(rng, "net.nayutar", "networkpolicy", name)),
			envField("spec", envShuffleRecord(rng, lkal.Record{Fields: sf})),
		}
		return envShuffleRecord(rng, lkal.Record{Fields: top})
	}
}

func genAllKinds() []k8smap.ResourceKind {
	return []k8smap.ResourceKind{
		k8smap.KindWorkload,
		k8smap.KindUnit,
		k8smap.KindSecret,
		k8smap.KindConfigMap,
		k8smap.KindNetworkPolicy,
	}
}

// genIndependentKRM constructs KRM inputs directly (without routing through ToKRM)
// so DRT exercises real-world Kubernetes v1.37 shapes outside ToKRM's image:
// custom selectors/template labels, non-"main" container names, all policyTypes
// combinations, omitted EnvVar.value, $(VAR) env, reason-less conditions,
// state/lastState combinations, base64/non-UTF-8 Secrets, dotted nodeName,
// Pod ownerReferences, and removed status fields.
func genIndependentKRM(rng *rand.Rand, kind k8smap.ResourceKind, mode k8smap.Mode) k8smap.KrmObject {
	tenant := pick(rng, kmTenants)
	name := pick(rng, kmObjNames)
	oracle := mode == k8smap.ModeOracleProject

	metaFields := []k8smap.KrmField{
		krmFld("name", k8smap.KrmString(name)),
		krmFld("namespace", k8smap.KrmString(tenant)),
	}
	if chance(rng, 45) {
		metaFields = append(metaFields, krmFld("labels", krmObj(krmFld("app", k8smap.KrmString(name)))))
	}
	if chance(rng, 40) {
		metaFields = append(metaFields, krmFld("uid", k8smap.KrmString(pick(rng, kmUIDs))))
	}
	if chance(rng, 40) {
		metaFields = append(metaFields, krmFld("generation", k8smap.KrmInt(int64(1+rng.IntN(4)))))
	}
	if chance(rng, 35) {
		metaFields = append(metaFields, krmFld("resourceVersion", k8smap.KrmString(strconv.Itoa(1+rng.IntN(99)))))
	}
	if oracle && chance(rng, 60) {
		metaFields = append(metaFields,
			krmFld("creationTimestamp", k8smap.KrmString("2026-01-01T00:00:00Z")),
			krmFld("annotations", krmObj(krmFld("example.io/note", k8smap.KrmString("x")))),
		)
	}

	genKrmConds := func() k8smap.KrmArray {
		types := slices.Clone(kmCondTypes)
		rng.Shuffle(len(types), func(i, j int) { types[i], types[j] = types[j], types[i] })
		n := 1 + rng.IntN(2)
		arr := make(k8smap.KrmArray, 0, n)
		for i := range n {
			cType := types[i]
			if oracle && i == 1 && chance(rng, 35) {
				cType = "example.com/CustomGate"
			}
			cf := []k8smap.KrmField{
				krmFld("type", k8smap.KrmString(cType)),
				krmFld("status", k8smap.KrmString(pick(rng, []string{"True", "False", "Unknown"}))),
			}
			if oracle && chance(rng, 45) {
				// Reason-less, empty-reason, or free-form reason condition (common in real K8s PodCondition).
				switch rng.IntN(3) {
				case 0:
					cf = append(cf, krmFld("reason", k8smap.KrmString("")))
				case 1:
					cf = append(cf, krmFld("reason", k8smap.KrmString("ContainersNotReady (waiting)")))
				default:
					// Omit reason.
				}
				cf = append(cf, krmFld("lastProbeTime", k8smap.KrmNull{}))
			} else {
				cf = append(cf, krmFld("reason", k8smap.KrmString(pick(rng, kmReasons))))
				if oracle && chance(rng, 40) {
					cf = append(cf, krmFld("message", k8smap.KrmString("ok")))
				}
			}
			switch rng.IntN(4) {
			case 0:
				cf = append(cf, krmFld("lastTransitionTime", k8smap.KrmString(pick(rng, kmTimestamps))))
			case 1:
				// Zero metav1.Time{} serializes as null (krmDefaults: lossless in both modes).
				cf = append(cf, krmFld("lastTransitionTime", k8smap.KrmNull{}))
			case 2:
				if oracle {
					cf = append(cf, krmFld("lastTransitionTime", k8smap.KrmString("2026-11-28T01:02:03.123456Z")))
				}
			}
			arr = append(arr, k8smap.KrmObject{Fields: cf})
		}
		return arr
	}

	genKrmPodSpec := func(isPod bool) (k8smap.KrmObject, []string) {
		n := 1 + rng.IntN(4)
		if chance(rng, 4) {
			n = 32
		}
		cNames := genKMContainerNames(rng, n)
		shareVol := n >= 2 && n <= 4 && chance(rng, 55)
		cArr := make(k8smap.KrmArray, 0, n)
		for i, cName := range cNames {
			cFields := []k8smap.KrmField{
				krmFld("name", k8smap.KrmString(cName)),
				krmFld("image", k8smap.KrmString(pick(rng, kmImages))),
			}
			if n <= 4 {
				var envArr k8smap.KrmArray
				if chance(rng, 45) {
					envArr = append(envArr, krmObj(krmFld("name", k8smap.KrmString("EMPTY_ENV"))))
				}
				if chance(rng, 45) {
					envArr = append(envArr, krmObj(
						krmFld("name", k8smap.KrmString("MODE")),
						krmFld("value", k8smap.KrmString("prod")),
					))
				}
				if oracle && chance(rng, 35) {
					envArr = append(envArr, krmObj(
						krmFld("name", k8smap.KrmString("EXPANDED")),
						krmFld("value", k8smap.KrmString("$(MODE)/v1")),
					))
				}
				if n == 1 && chance(rng, 35) {
					envArr = append(envArr, krmObj(
						krmFld("name", k8smap.KrmString("DB_PASS")),
						krmFld("valueFrom", krmObj(krmFld("secretKeyRef", krmObj(
							krmFld("name", k8smap.KrmString("db-creds")),
							krmFld("key", k8smap.KrmString("pw")),
						)))),
					))
				} else if n > 1 && oracle && i == 0 && chance(rng, 45) {
					switch rng.IntN(4) {
					case 0:
						envArr = append(envArr, krmObj(
							krmFld("name", k8smap.KrmString("DB_PASS")),
							krmFld("valueFrom", krmObj(krmFld("secretKeyRef", krmObj(
								krmFld("name", k8smap.KrmString("db-creds")),
								krmFld("key", k8smap.KrmString("pw")),
							)))),
						))
					case 1:
						envArr = append(envArr, krmObj(
							krmFld("name", k8smap.KrmString("CFG_MODE")),
							krmFld("valueFrom", krmObj(krmFld("configMapKeyRef", krmObj(
								krmFld("name", k8smap.KrmString("app-cfg")),
								krmFld("key", k8smap.KrmString("mode")),
								krmFld("optional", k8smap.KrmBool(true)),
							)))),
						))
					case 2:
						envArr = append(envArr, krmObj(
							krmFld("name", k8smap.KrmString("POD_NAME")),
							krmFld("valueFrom", krmObj(krmFld("fieldRef", krmObj(
								krmFld("fieldPath", k8smap.KrmString("metadata.name")),
							)))),
						))
					default:
						envArr = append(envArr, krmObj(
							krmFld("name", k8smap.KrmString("CPU_LIM")),
							krmFld("valueFrom", krmObj(krmFld("resourceFieldRef", krmObj(
								krmFld("resource", k8smap.KrmString("limits.cpu")),
								krmFld("divisor", k8smap.KrmString("1m")),
							)))),
						))
					}
				}
				if len(envArr) > 0 {
					cFields = append(cFields, krmFld("env", envArr))
				}
				if n > 1 && oracle && i == 1 && chance(rng, 40) {
					if chance(rng, 50) {
						cFields = append(cFields, krmFld("envFrom", k8smap.KrmArray{
							krmObj(
								krmFld("prefix", k8smap.KrmString("CM_")),
								krmFld("configMapRef", krmObj(krmFld("name", k8smap.KrmString("shared-cfg")))),
							),
						}))
					} else {
						cFields = append(cFields, krmFld("envFrom", k8smap.KrmArray{
							krmObj(
								krmFld("configMapRef", krmObj(krmFld("name", k8smap.KrmString("shared-cfg")))),
							),
						}))
					}
				}
				if shareVol && (i == 0 || i == 1) {
					vm := []k8smap.KrmField{
						krmFld("name", k8smap.KrmString("shared-vol")),
						krmFld("mountPath", k8smap.KrmString(fmt.Sprintf("/mnt/shared-%d", i))),
					}
					if i == 1 {
						vm = append(vm, krmFld("readOnly", k8smap.KrmBool(true)))
					}
					cFields = append(cFields, krmFld("volumeMounts", k8smap.KrmArray{k8smap.KrmObject{Fields: vm}}))
				}
				if oracle && i == 0 && chance(rng, 25) {
					cFields = append(cFields, krmFld("ports", k8smap.KrmArray{krmObj(krmFld("containerPort", k8smap.KrmInt(8080)))}))
				}
				if oracle && i == 0 && chance(rng, 25) {
					cFields = append(cFields, krmFld("resources", krmObj(
						krmFld("limits", krmObj(krmFld("nvidia.com/gpu", k8smap.KrmString("1")))),
					)))
				}
			}
			cArr = append(cArr, k8smap.KrmObject{Fields: cFields})
		}
		specFields := []k8smap.KrmField{
			krmFld("containers", cArr),
		}
		if shareVol {
			specFields = append(specFields, krmFld("volumes", k8smap.KrmArray{
				krmObj(
					krmFld("name", k8smap.KrmString("shared-vol")),
					krmFld("hostPath", krmObj(krmFld("path", k8smap.KrmString("/var/lib/shared")))),
				),
			}))
		}
		switch rng.IntN(5) {
		case 0:
			specFields = append(specFields, krmFld("runtimeClassName", k8smap.KrmString(pick(rng, kmRuntimeClasses))))
		case 1:
			if oracle {
				specFields = append(specFields, krmFld("runtimeClassName", k8smap.KrmString("runc")))
			}
		case 2:
			if oracle {
				specFields = append(specFields, krmFld("runtimeClassName", k8smap.KrmString(pick(rng, kmDottedRuntimeClasses))))
			}
		}
		if isPod {
			switch rng.IntN(4) {
			case 0:
				specFields = append(specFields, krmFld("restartPolicy", k8smap.KrmString("Always")))
			case 1:
				specFields = append(specFields, krmFld("restartPolicy", k8smap.KrmString("OnFailure")))
			case 2:
				specFields = append(specFields, krmFld("restartPolicy", k8smap.KrmString("Never")))
			default:
			}
		} else if chance(rng, 50) {
			specFields = append(specFields, krmFld("restartPolicy", k8smap.KrmString("Always")))
		}
		if chance(rng, 50) {
			specFields = append(specFields, krmFld("terminationGracePeriodSeconds", k8smap.KrmInt(int64(rng.IntN(60)))))
		}
		if isPod {
			switch rng.IntN(4) {
			case 0:
				specFields = append(specFields, krmFld("nodeName", k8smap.KrmString(pick(rng, kmNodes))))
			case 1:
				if oracle {
					specFields = append(specFields, krmFld("nodeName", k8smap.KrmString(pick(rng, kmDottedNodes))))
				}
			case 2:
				if oracle {
					specFields = append(specFields, krmFld("nodeName", k8smap.KrmString("")))
				}
			}
		}
		if oracle && chance(rng, 35) {
			specFields = append(specFields, krmFld("serviceAccountName", k8smap.KrmString("default")))
		}
		if oracle && chance(rng, 25) {
			specFields = append(specFields, krmFld("initContainers", k8smap.KrmArray{}))
		}
		if oracle && chance(rng, 25) {
			specFields = append(specFields, krmFld("ephemeralContainers", k8smap.KrmArray{}))
		}
		if oracle && chance(rng, 25) {
			specFields = append(specFields, krmFld("shareProcessNamespace", k8smap.KrmBool(true)))
		}
		if oracle && chance(rng, 25) {
			specFields = append(specFields, krmFld("resourceClaims", k8smap.KrmArray{
				krmObj(
					krmFld("name", k8smap.KrmString("gpu")),
					krmFld("resourceClaimName", k8smap.KrmString("gpu-claim")),
				),
			}))
		}
		return k8smap.KrmObject{Fields: specFields}, cNames
	}

	var obj k8smap.KrmObject
	switch kind {
	case k8smap.KindWorkload:
		selObj := krmObj(krmFld("matchLabels", krmObj(krmFld("nayutar.io/workload", k8smap.KrmString(name)))))
		tmplLabels := krmObj(krmFld("nayutar.io/workload", k8smap.KrmString(name)))
		includeTmplMeta := true
		if oracle && chance(rng, 55) {
			switch rng.IntN(4) {
			case 0:
				selObj = krmObj(krmFld("matchLabels", krmObj(krmFld("app", k8smap.KrmString(name)))))
				tmplLabels = krmObj(krmFld("app", k8smap.KrmString(name)))
			case 1:
				selObj = krmObj(krmFld("matchLabels", krmObj(krmFld("app", k8smap.KrmString("sel")))))
				tmplLabels = krmObj(krmFld("app", k8smap.KrmString("other")))
			case 2:
				selObj = krmObj(krmFld("matchExpressions", k8smap.KrmArray{krmObj(
					krmFld("key", k8smap.KrmString("app")),
					krmFld("operator", k8smap.KrmString("In")),
					krmFld("values", k8smap.KrmArray{k8smap.KrmString(name)}),
				)}))
			default:
				includeTmplMeta = false
			}
		}
		podSpec, _ := genKrmPodSpec(false)
		tmplFields := []k8smap.KrmField{krmFld("spec", podSpec)}
		if includeTmplMeta {
			tmplFields = append(tmplFields, krmFld("metadata", krmObj(krmFld("labels", tmplLabels))))
		}
		top := []k8smap.KrmField{
			krmFld("apiVersion", k8smap.KrmString("apps/v1")),
			krmFld("kind", k8smap.KrmString("ReplicaSet")),
			krmFld("metadata", k8smap.KrmObject{Fields: metaFields}),
			krmFld("spec", krmObj(
				krmFld("replicas", k8smap.KrmInt(int64(rng.IntN(5)))),
				krmFld("selector", selObj),
				krmFld("template", k8smap.KrmObject{Fields: tmplFields}),
			)),
		}
		if chance(rng, 60) {
			stf := []k8smap.KrmField{
				krmFld("replicas", k8smap.KrmInt(2)),
				krmFld("readyReplicas", k8smap.KrmInt(1)),
				krmFld("conditions", genKrmConds()),
			}
			if oracle && chance(rng, 55) {
				stf = append(stf, krmFld("availableReplicas", k8smap.KrmInt(1)))
			}
			top = append(top, krmFld("status", k8smap.KrmObject{Fields: stf}))
		}
		obj = k8smap.KrmObject{Fields: top}

	case k8smap.KindUnit:
		if oracle && chance(rng, 50) {
			switch rng.IntN(3) {
			case 0:
				metaFields = append(metaFields, krmFld("ownerReferences", k8smap.KrmArray{krmObj(
					krmFld("apiVersion", k8smap.KrmString("apps/v1")),
					krmFld("kind", k8smap.KrmString("ReplicaSet")),
					krmFld("name", k8smap.KrmString("web")),
					krmFld("uid", k8smap.KrmString(pick(rng, kmUIDs))),
					krmFld("controller", k8smap.KrmBool(true)),
					krmFld("blockOwnerDeletion", k8smap.KrmBool(true)),
				)}))
			case 1:
				metaFields = append(metaFields, krmFld("ownerReferences", k8smap.KrmArray{krmObj(
					krmFld("apiVersion", k8smap.KrmString("batch/v1")),
					krmFld("kind", k8smap.KrmString("Job")),
					krmFld("name", k8smap.KrmString("j1")),
				)}))
			default:
				metaFields = append(metaFields, krmFld("ownerReferences", k8smap.KrmArray{}))
			}
		}
		podSpec, cNames := genKrmPodSpec(true)
		top := []k8smap.KrmField{
			krmFld("apiVersion", k8smap.KrmString("v1")),
			krmFld("kind", k8smap.KrmString("Pod")),
			krmFld("metadata", k8smap.KrmObject{Fields: metaFields}),
			krmFld("spec", podSpec),
		}
		if chance(rng, 75) {
			phases := []string{"Pending", "Running", "Succeeded", "Failed"}
			if oracle {
				phases = append(phases, "Unknown")
			}
			phase := pick(rng, phases)
			stf := []k8smap.KrmField{krmFld("phase", k8smap.KrmString(phase))}
			if oracle && chance(rng, 45) {
				stf = append(stf, krmFld("nominatedNodeName", k8smap.KrmString(pick(rng, kmNodes))))
			}
			if chance(rng, 55) {
				stf = append(stf, krmFld("conditions", genKrmConds()))
			}
			if chance(rng, 75) {
				m := min(len(cNames), 4)
				csArr := make(k8smap.KrmArray, 0, m)
				sharedRC := int64(rng.IntN(4))
				hasRC := chance(rng, 65)
				diffRC := oracle && m >= 2 && chance(rng, 45)
				allZeroSucceeded := phase == "Succeeded" && m >= 2 && chance(rng, 60)
				for i := range m {
					csf := []k8smap.KrmField{krmFld("name", k8smap.KrmString(cNames[i]))}
					if diffRC {
						csf = append(csf, krmFld("restartCount", k8smap.KrmInt(int64(i+1))))
					} else if hasRC {
						csf = append(csf, krmFld("restartCount", k8smap.KrmInt(sharedRC)))
					}
					if allZeroSucceeded {
						csf = append(csf, krmFld("state", krmObj(krmFld("terminated", krmObj(krmFld("exitCode", k8smap.KrmInt(0)))))))
					} else {
						switch rng.IntN(3) {
						case 0:
							csf = append(csf, krmFld("state", krmObj(krmFld("terminated", krmObj(krmFld("exitCode", k8smap.KrmInt(int64(rng.IntN(3)))))))))
							if oracle && chance(rng, 40) {
								csf = append(csf, krmFld("lastState", krmObj(krmFld("terminated", krmObj(krmFld("exitCode", k8smap.KrmInt(137)))))))
							}
						case 1:
							csf = append(csf, krmFld("state", krmObj(krmFld("running", krmObj()))))
							if chance(rng, 50) {
								csf = append(csf, krmFld("lastState", krmObj(krmFld("terminated", krmObj(krmFld("exitCode", k8smap.KrmInt(int64(1+rng.IntN(3)))))))))
							}
						default:
							if chance(rng, 50) {
								csf = append(csf, krmFld("state", krmObj(krmFld("waiting", krmObj()))))
							}
							if chance(rng, 50) {
								csf = append(csf, krmFld("lastState", krmObj(krmFld("terminated", krmObj(krmFld("exitCode", k8smap.KrmInt(int64(1+rng.IntN(3)))))))))
							} else if oracle && chance(rng, 40) {
								csf = append(csf, krmFld("lastState", krmObj()))
							}
						}
					}
					csArr = append(csArr, k8smap.KrmObject{Fields: csf})
				}
				stf = append(stf, krmFld("containerStatuses", csArr))
			}
			top = append(top, krmFld("status", k8smap.KrmObject{Fields: stf}))
		}
		obj = k8smap.KrmObject{Fields: top}

	case k8smap.KindSecret:
		top := []k8smap.KrmField{
			krmFld("apiVersion", k8smap.KrmString("v1")),
			krmFld("kind", k8smap.KrmString("Secret")),
			krmFld("metadata", k8smap.KrmObject{Fields: metaFields}),
		}
		df := []k8smap.KrmField{
			krmFld("txt", k8smap.KrmString(base64.StdEncoding.EncodeToString([]byte(pick(rng, kmSecretPlain))))),
		}
		if oracle && chance(rng, 50) {
			df = append(df, krmFld("bin", k8smap.KrmString(pick(rng, kmNonUTF8Base64))))
		}
		top = append(top, krmFld("data", k8smap.KrmObject{Fields: df}))
		if oracle && chance(rng, 40) {
			top = append(top, krmFld("status", krmObj(krmFld("observedGeneration", k8smap.KrmInt(1)))))
		}
		obj = k8smap.KrmObject{Fields: top}

	case k8smap.KindConfigMap:
		top := []k8smap.KrmField{
			krmFld("apiVersion", k8smap.KrmString("v1")),
			krmFld("kind", k8smap.KrmString("ConfigMap")),
			krmFld("metadata", k8smap.KrmObject{Fields: metaFields}),
			krmFld("data", krmObj(krmFld("k1", k8smap.KrmString("v1")))),
		}
		if oracle && chance(rng, 40) {
			top = append(top, krmFld("status", krmObj(krmFld("observedGeneration", k8smap.KrmInt(1)))))
		}
		obj = k8smap.KrmObject{Fields: top}

	default: // KindNetworkPolicy
		ingRule := krmObj(
			krmFld("from", k8smap.KrmArray{krmObj(krmFld("ipBlock", krmObj(krmFld("cidr", k8smap.KrmString(pick(rng, kmCIDRs))))))}),
		)
		egrRule := krmObj(
			krmFld("to", k8smap.KrmArray{krmObj(krmFld("namespaceSelector", krmObj(krmFld("matchLabels", krmObj(
				krmFld("kubernetes.io/metadata.name", k8smap.KrmString(pick(rng, kmTenants))),
			)))))}),
		)
		switch rng.IntN(4) {
		case 0:
			ingRule = krmSetField(ingRule, "ports", k8smap.KrmArray{})
		case 1:
			ingRule = krmSetField(ingRule, "ports", k8smap.KrmArray{krmObj(krmFld("port", k8smap.KrmInt(80)))})
		case 2:
			ingRule = krmSetField(ingRule, "ports", k8smap.KrmArray{krmObj(krmFld("protocol", k8smap.KrmString("TCP")), krmFld("port", k8smap.KrmInt(443)), krmFld("endPort", k8smap.KrmInt(443)))})
		default:
			egrRule = krmSetField(egrRule, "ports", k8smap.KrmArray{krmObj(krmFld("protocol", k8smap.KrmString("UDP")), krmFld("port", k8smap.KrmInt(53)), krmFld("endPort", k8smap.KrmInt(55)))})
		}

		spFields := []k8smap.KrmField{krmFld("podSelector", krmObj())}
		if !oracle {
			switch rng.IntN(3) {
			case 0:
				spFields = append(spFields,
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Ingress"), k8smap.KrmString("Egress")}),
					krmFld("ingress", k8smap.KrmArray{ingRule}),
				)
			case 1:
				spFields = append(spFields,
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Egress"), k8smap.KrmString("Ingress")}),
					krmFld("egress", k8smap.KrmArray{egrRule}),
				)
			default:
				// Omitted policyTypes WITH spec.egress present -> effective {Ingress, Egress}!
				spFields = append(spFields,
					krmFld("ingress", k8smap.KrmArray{ingRule}),
					krmFld("egress", k8smap.KrmArray{egrRule}),
				)
			}
		} else {
			switch rng.IntN(6) {
			case 0:
				spFields = append(spFields,
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Ingress")}),
					krmFld("ingress", k8smap.KrmArray{ingRule}),
					krmFld("egress", k8smap.KrmArray{egrRule}),
				)
			case 1:
				spFields = append(spFields,
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Egress")}),
					krmFld("ingress", k8smap.KrmArray{ingRule}),
					krmFld("egress", k8smap.KrmArray{egrRule}),
				)
			case 2:
				spFields = append(spFields,
					krmFld("policyTypes", k8smap.KrmArray{}),
					krmFld("ingress", k8smap.KrmArray{ingRule}),
					krmFld("egress", k8smap.KrmArray{egrRule}),
				)
			case 3:
				// Omitted policyTypes without egress -> effective {Ingress}.
				spFields = append(spFields, krmFld("ingress", k8smap.KrmArray{ingRule}))
			case 4:
				// Omitted policyTypes with egress -> effective {Ingress, Egress}.
				spFields = append(spFields, krmFld("egress", k8smap.KrmArray{egrRule}))
			default:
				spFields = append(spFields,
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Ingress"), k8smap.KrmString("Egress")}),
					krmFld("ingress", k8smap.KrmArray{ingRule}),
					krmFld("egress", k8smap.KrmArray{egrRule}),
				)
			}
		}
		top := []k8smap.KrmField{
			krmFld("apiVersion", k8smap.KrmString("networking.k8s.io/v1")),
			krmFld("kind", k8smap.KrmString("NetworkPolicy")),
			krmFld("metadata", k8smap.KrmObject{Fields: metaFields}),
			krmFld("spec", k8smap.KrmObject{Fields: spFields}),
		}
		if oracle && chance(rng, 40) {
			top = append(top, krmFld("status", krmObj(krmFld("observedGeneration", k8smap.KrmInt(1)))))
		}
		obj = k8smap.KrmObject{Fields: top}
	}

	return krmShuffleObject(rng, obj)
}

func genValidKRM(rng *rand.Rand, kind k8smap.ResourceKind, addOracleNoise bool) k8smap.KrmObject {
	if chance(rng, 55) {
		mode := k8smap.ModeStrict
		if addOracleNoise {
			mode = k8smap.ModeOracleProject
		}
		return genIndependentKRM(rng, kind, mode)
	}
	tenant := pick(rng, kmTenants)
	doc := genValidEnvelope(rng, kind)
	out, err := k8smap.ToKRM(tenant, doc)
	if err != nil {
		panic(fmt.Sprintf("genValidKRM: ToKRM failed for valid envelope: %v", err))
	}
	obj := out.Primary
	if addOracleNoise {
		metaVal, _ := obj.Get("metadata")
		metaObj := metaVal.(k8smap.KrmObject)
		metaObj = krmSetField(metaObj, "creationTimestamp", k8smap.KrmString("2026-01-01T00:00:00Z"))
		metaObj = krmSetField(metaObj, "annotations", krmObj(krmFld("example.io/note", k8smap.KrmString("x"))))
		if chance(rng, 50) {
			metaObj = krmSetField(metaObj, "finalizers", k8smap.KrmArray{k8smap.KrmString("example.io/clean")})
		}
		if chance(rng, 50) {
			metaObj = krmSetField(metaObj, "managedFields", k8smap.KrmArray{})
		}
		obj = krmSetField(obj, "metadata", metaObj)
		if kind == k8smap.KindUnit && chance(rng, 50) {
			specVal, _ := obj.Get("spec")
			specObj := specVal.(k8smap.KrmObject)
			specObj = krmSetField(specObj, "serviceAccountName", k8smap.KrmString("default"))
			obj = krmSetField(obj, "spec", specObj)
		}
	}
	return krmShuffleObject(rng, obj)
}

func genToKRMFailureCase(rng *rand.Rand, id int, outcome string) k8sMapCase {
	tenant := pick(rng, kmTenants)
	switch outcome {
	case "tenantBoundary":
		if chance(rng, 50) {
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: pick(rng, kmBadTenants), Doc: genValidEnvelope(rng, pick(rng, genAllKinds()))}
		}
		doc := genValidEnvelope(rng, pick(rng, genAllKinds()))
		meta, _ := envGetRecord(doc, "meta")
		meta = envSetField(meta, "namespace", lkal.String(tenant))
		return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "meta", meta)}

	case "unsupportedKind":
		doc := genValidEnvelope(rng, k8smap.KindConfigMap)
		meta, _ := envGetRecord(doc, "meta")
		switch rng.IntN(3) {
		case 0:
			meta = envSetField(meta, "kind", lkal.String("service"))
		case 1:
			meta = envSetField(meta, "group", lkal.String("apps.example"))
			meta = envSetField(meta, "kind", lkal.String("deployment"))
		default:
			meta = envSetField(meta, "group", lkal.String("work.nayutar"))
			meta = envSetField(meta, "kind", lkal.String("job"))
		}
		return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "meta", meta)}

	case "unsupportedFeature":
		switch rng.IntN(28) {
		case 0:
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			tm, _ := envGetRecord(sp, "template")
			tm = envSetField(tm, "backoffBaseMs", lkal.Int(100))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", envSetField(sp, "template", tm))}
		case 1:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			sp, _ := envGetRecord(doc, "spec")
			sp = envSetField(sp, "stopGraceMs", lkal.Int(1500))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		case 2:
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			tm, _ := envGetRecord(sp, "template")
			cs := envRec(envField("app", envRec(
				envField("order", lkal.Int(10)),
				envField("image", lkal.String("busybox:1.36")),
				envField("mounts", envRec(envField("m", envRec(
					envField("source", lkal.String("/src")),
					envField("destination", lkal.String("/dst")),
					envField("type", lkal.String("tmpfs")),
				)))),
			)))
			tm = envSetField(tm, "containers", cs)
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", envSetField(sp, "template", tm))}
		case 3:
			doc := genValidEnvelope(rng, k8smap.KindNetworkPolicy)
			sp := envRec(
				envField("intraTenant", lkal.Enum("deny")),
				envField("rules", envRec(envField("ingress-0", envRec(
					envField("order", lkal.Int(10)),
					envField("direction", lkal.Enum("ingress")),
					envField("peerTenant", lkal.String("beta-1")),
					envField("protocol", lkal.Enum("icmp")),
				)))),
			)
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		case 4:
			doc := genValidEnvelope(rng, k8smap.KindNetworkPolicy)
			st := envRec(envField("appliedGeneration", lkal.Int(1)))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "status", st)}
		case 5:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			sp, _ := envGetRecord(doc, "spec")
			sp = envSetField(sp, "containers", envRec(envField("app", envRec(
				envField("order", lkal.Int(10)),
				envField("image", lkal.String("busybox:1.36")),
			))))
			sp = envSetField(sp, "refs", envRec(envField("bad", lkal.Ref{"secret", "s1", "spec", "other"})))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		case 6:
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			tm, _ := envGetRecord(sp, "template")
			tm = envDropField(tm, "restart")
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", envSetField(sp, "template", tm))}
		case 7:
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			meta, _ := envGetRecord(doc, "meta")
			meta = envSetField(meta, "name", lkal.String(strings.Repeat("a", 64)))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "meta", meta)}
		case 8:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			sp, _ := envGetRecord(doc, "spec")
			sp = envSetField(sp, "owner", lkal.Ref{"workload.work.nayutar", "web"})
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		case 9:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			sp, _ := envGetRecord(doc, "spec")
			sp = envSetField(sp, "placement", envRec(envField("node", lkal.String("node-0")), envField("epoch", lkal.Int(5))))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		case 10:
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			st := envRec(envField("desiredUnits", lkal.Int(2)))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "status", st)}
		case 11:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			st := envRec(envField("phase", lkal.Enum("stopped")))
			if chance(rng, 50) {
				st = envRec(envField("assignedNode", lkal.String("node-0")))
			}
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "status", st)}
		case 12:
			doc := genValidEnvelope(rng, k8smap.KindNetworkPolicy)
			rKey := "web"
			ord := int64(10)
			if chance(rng, 50) {
				rKey = "ingress-0"
				ord = 7
			}
			sp := envRec(
				envField("intraTenant", lkal.Enum("deny")),
				envField("rules", envRec(envField(rKey, envRec(
					envField("order", lkal.Int(ord)),
					envField("direction", lkal.Enum("ingress")),
					envField("peerTenant", lkal.String("beta-1")),
				)))),
			)
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		case 13:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			sp, _ := envGetRecord(doc, "spec")
			cs := envRec(envField("app", envRec(
				envField("order", lkal.Int(10)),
				envField("image", lkal.String("busybox:1.36")),
				envField("env", envRec(envField("X", lkal.String("$(Y)")))),
			)))
			sp = envSetField(sp, "containers", cs)
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		case 14:
			doc := genValidEnvelope(rng, pick(rng, []k8smap.ResourceKind{k8smap.KindSecret, k8smap.KindConfigMap}))
			st := envRec(envField("observedGeneration", lkal.Int(1)))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "status", st)}
		case 15:
			doc := genValidEnvelope(rng, k8smap.KindConfigMap)
			meta, _ := envGetRecord(doc, "meta")
			meta = envSetField(meta, "labels", envRec(envField("k", lkal.String(strings.Repeat("v", 64)))))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "meta", meta)}
		case 16:
			nonCanon := envRec(
				envField("a", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))),
				envField("b", envRec(envField("order", lkal.Int(30)), envField("image", lkal.String("busybox:1.36")))),
			)
			if chance(rng, 50) {
				nonCanon = envRec(envField("a", envRec(envField("order", lkal.Int(5)), envField("image", lkal.String("busybox:1.36")))))
			}
			if chance(rng, 50) {
				doc := genValidEnvelope(rng, k8smap.KindUnit)
				sp, _ := envGetRecord(doc, "spec")
				sp = envDropField(sp, "refs")
				sp = envSetField(sp, "containers", nonCanon)
				return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envDropField(envSetField(doc, "spec", sp), "status")}
			}
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			sp = envDropField(sp, "refs")
			tm, _ := envGetRecord(sp, "template")
			tm = envSetField(tm, "containers", nonCanon)
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", envSetField(sp, "template", tm))}
		case 17:
			conflict := envRec(
				envField("a", envRec(
					envField("order", lkal.Int(10)),
					envField("image", lkal.String("busybox:1.36")),
					envField("mounts", envRec(envField("shared", envRec(
						envField("source", lkal.String("/var/lib/one")),
						envField("destination", lkal.String("/mnt/a")),
					)))),
				)),
				envField("b", envRec(
					envField("order", lkal.Int(20)),
					envField("image", lkal.String("busybox:1.36")),
					envField("mounts", envRec(envField("shared", envRec(
						envField("source", lkal.String("/var/lib/two")),
						envField("destination", lkal.String("/mnt/b")),
					)))),
				)),
			)
			if chance(rng, 50) {
				doc := genValidEnvelope(rng, k8smap.KindUnit)
				sp, _ := envGetRecord(doc, "spec")
				sp = envDropField(sp, "refs")
				sp = envSetField(sp, "containers", conflict)
				return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envDropField(envSetField(doc, "spec", sp), "status")}
			}
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			sp = envDropField(sp, "refs")
			tm, _ := envGetRecord(sp, "template")
			tm = envSetField(tm, "containers", conflict)
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", envSetField(sp, "template", tm))}
		case 18:
			two := envRec(
				envField("a", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))),
				envField("b", envRec(envField("order", lkal.Int(20)), envField("image", lkal.String("busybox:1.36")))),
			)
			refsMap := envRec(envField("DB_PASS", lkal.Ref{"secret", "db-creds", "spec", "data", "password"}))
			if chance(rng, 50) {
				doc := genValidEnvelope(rng, k8smap.KindUnit)
				sp, _ := envGetRecord(doc, "spec")
				sp = envSetField(sp, "containers", two)
				sp = envSetField(sp, "refs", refsMap)
				return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envDropField(envSetField(doc, "spec", sp), "status")}
			}
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			tm, _ := envGetRecord(sp, "template")
			tm = envSetField(tm, "containers", two)
			sp = envSetField(sp, "template", tm)
			sp = envSetField(sp, "refs", refsMap)
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		case 19:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			st := envRec(
				envField("phase", lkal.Enum("failed")),
				envField("containers", envRec(envField("app", envRec(envField("state", lkal.Enum("exited")))))),
			)
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "status", st)}
		case 20:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			csf := make([]lkal.Field, 33)
			for i := range 33 {
				csf[i] = envField(fmt.Sprintf("c-%02d", i), envRec(envField("state", lkal.Enum("running"))))
			}
			st := envRec(
				envField("phase", lkal.Enum("running")),
				envField("containers", lkal.Record{Fields: csf}),
			)
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "status", st)}
		case 21:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			sp, _ := envGetRecord(doc, "spec")
			sp = envDropField(sp, "refs")
			sp = envSetField(sp, "containers", envRec(envField("app", envRec(
				envField("order", lkal.Int(10)),
				envField("image", lkal.String("busybox:1.36")),
			))))
			sp = envSetField(sp, "devices", envRec(envField("gpu", envRec(
				envField("class", lkal.String("gpu")),
				envField("count", lkal.Int(1)),
				envField("container", lkal.String("app")),
			))))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envDropField(envSetField(doc, "spec", sp), "status")}
		case 22:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			sp, _ := envGetRecord(doc, "spec")
			sp = envDropField(sp, "refs")
			sp = envSetField(sp, "containers", envRec(envField("app", envRec(
				envField("order", lkal.Int(10)),
				envField("image", lkal.String("busybox:1.36")),
			))))
			sp = envSetField(sp, "devices", envRec(
				envField("gpu0", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))),
				envField("nic0", envRec(envField("class", lkal.String("nic")), envField("container", lkal.String("app")))),
			))
			sp = envSetField(sp, "deviceTopology", envRec(envField("colocate", envRec(
				envField("requests", lkal.List{lkal.String("gpu0"), lkal.String("nic0")}),
				envField("relation", lkal.Enum("same")),
				envField("level", lkal.Enum("numa")),
			))))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envDropField(envSetField(doc, "spec", sp), "status")}
		case 23:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			sp, _ := envGetRecord(doc, "spec")
			sp = envDropField(sp, "devices")
			sp = envDropField(sp, "deviceTopology")
			sp = envSetField(sp, "placement", envRec(
				envField("node", lkal.String("node-0")),
				envField("epoch", lkal.Int(1)),
				envField("devices", envRec(envField("gpu", envRec(
					envField("forNode", lkal.String("node-0")),
					envField("forRequest", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))),
					envField("ids", lkal.List{lkal.String("gpu0")}),
				)))),
			))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envDropField(envSetField(doc, "spec", sp), "status")}
		case 24:
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			sp = envDropField(sp, "refs")
			tm, _ := envGetRecord(sp, "template")
			tm = envSetField(tm, "restart", lkal.Enum("always"))
			tm = envSetField(tm, "containers", envRec(envField("app", envRec(
				envField("order", lkal.Int(10)),
				envField("image", lkal.String("busybox:1.36")),
			))))
			tm = envSetField(tm, "devices", envRec(envField("gpu", envRec(
				envField("class", lkal.String("gpu")),
				envField("container", lkal.String("app")),
			))))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", envSetField(sp, "template", tm))}
		case 25:
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			sp = envDropField(sp, "refs")
			tm, _ := envGetRecord(sp, "template")
			tm = envSetField(tm, "restart", lkal.Enum("always"))
			tm = envSetField(tm, "containers", envRec(envField("app", envRec(
				envField("order", lkal.Int(10)),
				envField("image", lkal.String("busybox:1.36")),
			))))
			tm = envSetField(tm, "devices", envRec(
				envField("gpu0", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))),
				envField("nic0", envRec(envField("class", lkal.String("nic")), envField("container", lkal.String("app")))),
			))
			tm = envSetField(tm, "deviceTopology", envRec(envField("colocate", envRec(
				envField("requests", lkal.List{lkal.String("gpu0"), lkal.String("nic0")}),
				envField("relation", lkal.Enum("same")),
				envField("level", lkal.Enum("pcie-root")),
			))))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", envSetField(sp, "template", tm))}
		case 26:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			sp, _ := envGetRecord(doc, "spec")
			sp = envDropField(sp, "devices")
			sp = envDropField(sp, "deviceTopology")
			sp = envSetField(sp, "placement", envRec(
				envField("node", lkal.String("node-0")),
				envField("epoch", lkal.Int(1)),
				envField("forTopology", envRec(envField("colocate", envRec(
					envField("requests", lkal.List{lkal.String("gpu0"), lkal.String("nic0")}),
					envField("relation", lkal.Enum("same")),
					envField("level", lkal.Enum("numa")),
				)))),
			))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envDropField(envSetField(doc, "spec", sp), "status")}
		default:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			sp, _ := envGetRecord(doc, "spec")
			sp = envDropField(sp, "devices")
			sp = envDropField(sp, "deviceTopology")
			sp = envSetField(sp, "placement", envRec(
				envField("node", lkal.String("node-0")),
				envField("epoch", lkal.Int(1)),
				envField("devices", envRec(envField("gpu", envRec(
					envField("forNode", lkal.String("node-0")),
					envField("forRequest", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))),
					envField("ids", lkal.List{lkal.String("gpu0")}),
				)))),
				envField("forTopology", envRec(envField("colocate", envRec(
					envField("requests", lkal.List{lkal.String("gpu0"), lkal.String("nic0")}),
					envField("relation", lkal.Enum("same")),
					envField("level", lkal.Enum("pcie-root")),
				)))),
			))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envDropField(envSetField(doc, "spec", sp), "status")}
		}

	case "refTarget":
		switch rng.IntN(3) {
		case 0:
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			sp = envSetField(sp, "refs", envRec(envField("bad", lkal.Ref{"unit.work.nayutar", "u1"})))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		case 1:
			doc := genValidEnvelope(rng, k8smap.KindUnit)
			sp, _ := envGetRecord(doc, "spec")
			sp = envSetField(sp, "owner", lkal.Ref{"secret", "s1"})
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		default:
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			rf := make([]lkal.Field, 33)
			for i := range 33 {
				rf[i] = envField(fmt.Sprintf("r%d", i), lkal.Ref{"secret", fmt.Sprintf("s-%d", i)})
			}
			sp = envSetField(sp, "refs", lkal.Record{Fields: rf})
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		}

	default: // malformed
		switch rng.IntN(10) {
		case 0:
			doc := genValidEnvelope(rng, k8smap.KindConfigMap)
			doc.Fields = append(doc.Fields, envField("extra", lkal.Int(1)), envField("extra", lkal.Int(2)))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: doc}
		case 1:
			doc := genValidEnvelope(rng, k8smap.KindNetworkPolicy)
			meta, _ := envGetRecord(doc, "meta")
			meta = envSetField(meta, "name", lkal.String(k8smap.DefaultDenyPolicyName))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "meta", meta)}
		case 2:
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			sp = envSetField(sp, "replicas", lkal.Int(1001))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		case 3:
			doc := genValidEnvelope(rng, k8smap.KindNetworkPolicy)
			sp := envRec(
				envField("intraTenant", lkal.Enum("deny")),
				envField("rules", envRec(envField("ingress-0", envRec(
					envField("order", lkal.Int(10)),
					envField("direction", lkal.Enum("ingress")),
					envField("peerCIDR", lkal.String(pick(rng, kmBadCIDRs))),
				)))),
			)
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
		case 4:
			doc := genValidEnvelope(rng, k8smap.KindSecret)
			st := envRec(envField("condition", envRec(envField("Bad/Type", envRec(
				envField("state", lkal.Enum("true")),
				envField("reason", lkal.String("Ok")),
			)))))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "status", st)}
		case 5:
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			tm, _ := envGetRecord(sp, "template")
			cs := envRec(envField("app", envRec(
				envField("order", lkal.Int(10)),
				envField("image", lkal.String("busybox:1.36")),
				envField("mounts", envRec(
					envField("m1", envRec(envField("source", lkal.String("/a")), envField("destination", lkal.String("/dup")))),
					envField("m2", envRec(envField("source", lkal.String("/b")), envField("destination", lkal.String("/dup")))),
				)),
			)))
			tm = envSetField(tm, "containers", cs)
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", envSetField(sp, "template", tm))}
		case 6:
			doc := genValidEnvelope(rng, k8smap.KindConfigMap)
			meta, _ := envGetRecord(doc, "meta")
			meta = envSetField(meta, "group", lkal.String("core"))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "meta", meta)}
		case 7:
			if chance(rng, 50) {
				doc := genValidEnvelope(rng, k8smap.KindUnit)
				sp, _ := envGetRecord(doc, "spec")
				sp = envSetField(sp, "backoffBaseMs", lkal.Int(5000))
				sp = envSetField(sp, "backoffMaxMs", lkal.Int(1000))
				return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
			}
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			tm, _ := envGetRecord(sp, "template")
			tm = envSetField(tm, "backoffBaseMs", lkal.Int(5000))
			tm = envSetField(tm, "backoffMaxMs", lkal.Int(1000))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", envSetField(sp, "template", tm))}
		case 8:
			if chance(rng, 50) {
				doc := genValidEnvelope(rng, k8smap.KindUnit)
				sp, _ := envGetRecord(doc, "spec")
				sp = envDropField(sp, "backoffMaxMs")
				sp = envSetField(sp, "backoffBaseMs", lkal.Int(500000))
				return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
			}
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			tm, _ := envGetRecord(sp, "template")
			tm = envDropField(tm, "backoffMaxMs")
			tm = envSetField(tm, "backoffBaseMs", lkal.Int(500000))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", envSetField(sp, "template", tm))}
		default:
			if chance(rng, 50) {
				doc := genValidEnvelope(rng, k8smap.KindUnit)
				sp, _ := envGetRecord(doc, "spec")
				sp = envDropField(sp, "backoffBaseMs")
				sp = envSetField(sp, "backoffMaxMs", lkal.Int(500))
				return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", sp)}
			}
			doc := genValidEnvelope(rng, k8smap.KindWorkload)
			sp, _ := envGetRecord(doc, "spec")
			tm, _ := envGetRecord(sp, "template")
			tm = envDropField(tm, "backoffBaseMs")
			tm = envSetField(tm, "backoffMaxMs", lkal.Int(500))
			return k8sMapCase{ID: id, Op: "toKRM", Tenant: tenant, Doc: envSetField(doc, "spec", envSetField(sp, "template", tm))}
		}
	}
}

func genFromKRMFailureCase(rng *rand.Rand, id int, mode k8smap.Mode, outcome string) k8sMapCase {
	switch outcome {
	case "tenantBoundary":
		switch rng.IntN(4) {
		case 0:
			obj := genValidKRM(rng, pick(rng, genAllKinds()), false)
			m, _ := obj.Get("metadata")
			mo := krmDropField(m.(k8smap.KrmObject), "namespace")
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmSetField(obj, "metadata", mo)}
		case 1:
			obj := genValidKRM(rng, pick(rng, genAllKinds()), false)
			m, _ := obj.Get("metadata")
			mo := krmSetField(m.(k8smap.KrmObject), "namespace", k8smap.KrmString(pick(rng, kmBadTenants)))
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmSetField(obj, "metadata", mo)}
		case 2:
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("v1")),
				krmFld("kind", k8smap.KrmString("Pod")),
				krmFld("metadata", krmObj(
					krmFld("name", k8smap.KrmString("u1")),
					krmFld("namespace", k8smap.KrmString("alpha")),
				)),
				krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{
					krmObj(
						krmFld("name", k8smap.KrmString("main")),
						krmFld("image", k8smap.KrmString("busybox:1.36")),
						krmFld("env", k8smap.KrmArray{
							krmObj(
								krmFld("name", k8smap.KrmString("DB_PASS")),
								krmFld("valueFrom", krmObj(krmFld("secretKeyRef", krmObj(
									krmFld("name", k8smap.KrmString("other/secret")),
									krmFld("key", k8smap.KrmString("pw")),
								)))),
							),
						}),
					),
				}))),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		default:
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("v1")),
				krmFld("kind", k8smap.KrmString("Pod")),
				krmFld("metadata", krmObj(
					krmFld("name", k8smap.KrmString("u1")),
					krmFld("namespace", k8smap.KrmString("alpha")),
				)),
				krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{
					krmObj(
						krmFld("name", k8smap.KrmString("main")),
						krmFld("image", k8smap.KrmString("busybox:1.36")),
						krmFld("env", k8smap.KrmArray{
							krmObj(
								krmFld("name", k8smap.KrmString("DB_PASS")),
								krmFld("valueFrom", krmObj(krmFld("secretKeyRef", krmObj(
									krmFld("namespace", k8smap.KrmString("beta-1")),
									krmFld("name", k8smap.KrmString("db")),
									krmFld("key", k8smap.KrmString("pw")),
								)))),
							),
						}),
					),
				}))),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		}

	case "unsupportedKind":
		obj := genValidKRM(rng, k8smap.KindConfigMap, false)
		switch rng.IntN(3) {
		case 0:
			obj = krmSetField(obj, "apiVersion", k8smap.KrmString("apps/v1"))
			obj = krmSetField(obj, "kind", k8smap.KrmString("Deployment"))
		case 1:
			obj = krmSetField(obj, "kind", k8smap.KrmString("Service"))
		default:
			obj = krmSetField(obj, "apiVersion", k8smap.KrmString("batch/v1"))
			obj = krmSetField(obj, "kind", k8smap.KrmString("Job"))
		}
		return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: obj}

	case "unsupportedFeature":
		if mode == k8smap.ModeStrict {
			switch rng.IntN(19) {
			case 0:
				obj := genValidKRM(rng, pick(rng, genAllKinds()), false)
				m, _ := obj.Get("metadata")
				mo := krmSetField(m.(k8smap.KrmObject), "annotations", krmObj(krmFld("example.io/note", k8smap.KrmString("x"))))
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmSetField(obj, "metadata", mo)}
			case 1:
				obj := krmObj(
					krmFld("apiVersion", k8smap.KrmString("v1")),
					krmFld("kind", k8smap.KrmString("Pod")),
					krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p1")), krmFld("namespace", k8smap.KrmString("alpha")))),
					krmFld("spec", krmObj(
						krmFld("runtimeClassName", k8smap.KrmString("runc")),
						krmFld("containers", k8smap.KrmArray{
							krmObj(krmFld("name", k8smap.KrmString("app")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
						}),
					)),
				)
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
			case 2:
				// Env with $(VAR).
				obj := krmObj(
					krmFld("apiVersion", k8smap.KrmString("v1")),
					krmFld("kind", k8smap.KrmString("Pod")),
					krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p1")), krmFld("namespace", k8smap.KrmString("alpha")))),
					krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{
						krmObj(
							krmFld("name", k8smap.KrmString("main")),
							krmFld("image", k8smap.KrmString("busybox:1.36")),
							krmFld("env", k8smap.KrmArray{
								krmObj(krmFld("name", k8smap.KrmString("X")), krmFld("value", k8smap.KrmString("$(Y)"))),
							}),
						),
					}))),
				)
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
			case 3:
				// Non-UTF8 base64 Secret.
				obj := krmObj(
					krmFld("apiVersion", k8smap.KrmString("v1")),
					krmFld("kind", k8smap.KrmString("Secret")),
					krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("s1")), krmFld("namespace", k8smap.KrmString("alpha")))),
					krmFld("data", krmObj(krmFld("bin", k8smap.KrmString(pick(rng, kmNonUTF8Base64))))),
				)
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
			case 4:
				// Dotted Pod spec.nodeName.
				obj := krmObj(
					krmFld("apiVersion", k8smap.KrmString("v1")),
					krmFld("kind", k8smap.KrmString("Pod")),
					krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p1")), krmFld("namespace", k8smap.KrmString("alpha")))),
					krmFld("spec", krmObj(
						krmFld("nodeName", k8smap.KrmString(pick(rng, kmDottedNodes))),
						krmFld("containers", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("main")), krmFld("image", k8smap.KrmString("busybox:1.36")))}),
					)),
				)
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
			case 5:
				// Reason-less condition or Unknown phase or Pod ownerReferences.
				obj := krmObj(
					krmFld("apiVersion", k8smap.KrmString("v1")),
					krmFld("kind", k8smap.KrmString("Pod")),
					krmFld("metadata", krmObj(
						krmFld("name", k8smap.KrmString("p1")),
						krmFld("namespace", k8smap.KrmString("alpha")),
						krmFld("ownerReferences", k8smap.KrmArray{krmObj(
							krmFld("apiVersion", k8smap.KrmString("apps/v1")),
							krmFld("kind", k8smap.KrmString("ReplicaSet")),
							krmFld("name", k8smap.KrmString("web")),
						)}),
					)),
					krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("main")), krmFld("image", k8smap.KrmString("busybox:1.36")))}))),
				)
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
			case 6:
				var vf k8smap.KrmObject
				envName := "DB_PASS"
				switch rng.IntN(4) {
				case 0:
					vf = krmObj(krmFld("secretKeyRef", krmObj(
						krmFld("name", k8smap.KrmString("db-creds")),
						krmFld("key", k8smap.KrmString("pw")),
					)))
				case 1:
					envName = "CFG_MODE"
					vf = krmObj(krmFld("configMapKeyRef", krmObj(
						krmFld("name", k8smap.KrmString("app-cfg")),
						krmFld("key", k8smap.KrmString("mode")),
					)))
				case 2:
					envName = "POD_NAME"
					vf = krmObj(krmFld("fieldRef", krmObj(
						krmFld("fieldPath", k8smap.KrmString("metadata.name")),
					)))
				default:
					envName = "CPU_LIM"
					vf = krmObj(krmFld("resourceFieldRef", krmObj(
						krmFld("resource", k8smap.KrmString("limits.cpu")),
					)))
				}
				obj := krmObj(
					krmFld("apiVersion", k8smap.KrmString("v1")),
					krmFld("kind", k8smap.KrmString("Pod")),
					krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p1")), krmFld("namespace", k8smap.KrmString("alpha")))),
					krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{
						krmObj(
							krmFld("name", k8smap.KrmString("a")),
							krmFld("image", k8smap.KrmString("busybox:1.36")),
							krmFld("env", k8smap.KrmArray{
								krmObj(
									krmFld("name", k8smap.KrmString(envName)),
									krmFld("valueFrom", vf),
								),
							}),
						),
						krmObj(krmFld("name", k8smap.KrmString("b")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
					}))),
				)
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
			case 7:
				efEntry := krmObj(krmFld("configMapRef", krmObj(krmFld("name", k8smap.KrmString("cfg")))))
				if chance(rng, 50) {
					efEntry = krmObj(krmFld("secretRef", krmObj(krmFld("name", k8smap.KrmString("sec")))))
				}
				obj := krmObj(
					krmFld("apiVersion", k8smap.KrmString("v1")),
					krmFld("kind", k8smap.KrmString("Pod")),
					krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p1")), krmFld("namespace", k8smap.KrmString("alpha")))),
					krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{
						krmObj(krmFld("name", k8smap.KrmString("a")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
						krmObj(
							krmFld("name", k8smap.KrmString("b")),
							krmFld("image", k8smap.KrmString("busybox:1.36")),
							krmFld("envFrom", k8smap.KrmArray{efEntry}),
						),
					}))),
				)
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
			case 8:
				obj := krmObj(
					krmFld("apiVersion", k8smap.KrmString("v1")),
					krmFld("kind", k8smap.KrmString("Pod")),
					krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p1")), krmFld("namespace", k8smap.KrmString("alpha")))),
					krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{
						krmObj(krmFld("name", k8smap.KrmString("a")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
						krmObj(krmFld("name", k8smap.KrmString("b")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
					}))),
					krmFld("status", krmObj(
						krmFld("phase", k8smap.KrmString("Running")),
						krmFld("containerStatuses", k8smap.KrmArray{
							krmObj(krmFld("name", k8smap.KrmString("a")), krmFld("restartCount", k8smap.KrmInt(1)), krmFld("state", krmObj(krmFld("running", krmObj())))),
							krmObj(krmFld("name", k8smap.KrmString("b")), krmFld("restartCount", k8smap.KrmInt(2)), krmFld("state", krmObj(krmFld("running", krmObj())))),
						}),
					)),
				)
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
			case 9:
				obj := genValidKRM(rng, k8smap.KindUnit, false)
				sp, _ := obj.Get("spec")
				key := pick(rng, []string{"initContainers", "ephemeralContainers"})
				spObj := krmSetField(sp.(k8smap.KrmObject), key, k8smap.KrmArray{})
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmSetField(obj, "spec", spObj)}
			case 10:
				obj := krmObj(
					krmFld("apiVersion", k8smap.KrmString("v1")),
					krmFld("kind", k8smap.KrmString("Pod")),
					krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p1")), krmFld("namespace", k8smap.KrmString("alpha")))),
					krmFld("spec", krmObj(
						krmFld("runtimeClassName", k8smap.KrmString(pick(rng, kmDottedRuntimeClasses))),
						krmFld("containers", k8smap.KrmArray{
							krmObj(krmFld("name", k8smap.KrmString("app")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
						}),
					)),
				)
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
			case 11:
				obj := krmObj(
					krmFld("apiVersion", k8smap.KrmString("v1")),
					krmFld("kind", k8smap.KrmString("Pod")),
					krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p1")), krmFld("namespace", k8smap.KrmString("alpha")))),
					krmFld("spec", krmObj(
						krmFld("resourceClaims", k8smap.KrmArray{
							krmObj(
								krmFld("name", k8smap.KrmString("gpu")),
								krmFld("resourceClaimName", k8smap.KrmString("gpu-claim")),
							),
						}),
						krmFld("containers", k8smap.KrmArray{
							krmObj(krmFld("name", k8smap.KrmString("app")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
						}),
					)),
				)
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
			case 12:
				obj := krmObj(
					krmFld("apiVersion", k8smap.KrmString("v1")),
					krmFld("kind", k8smap.KrmString("Pod")),
					krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p1")), krmFld("namespace", k8smap.KrmString("alpha")))),
					krmFld("spec", krmObj(
						krmFld("containers", k8smap.KrmArray{
							krmObj(
								krmFld("name", k8smap.KrmString("app")),
								krmFld("image", k8smap.KrmString("busybox:1.36")),
								krmFld("resources", krmObj(
									krmFld("limits", krmObj(krmFld("nvidia.com/gpu", k8smap.KrmString("1")))),
								)),
							),
						}),
					)),
				)
				return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
			}
		}
		switch rng.IntN(8) {
		case 0:
			cs := make(k8smap.KrmArray, 33)
			for i := range 33 {
				cs[i] = krmObj(krmFld("name", k8smap.KrmString(fmt.Sprintf("c-%02d", i))), krmFld("image", k8smap.KrmString("busybox:1.36")))
			}
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("v1")),
				krmFld("kind", k8smap.KrmString("Pod")),
				krmFld("metadata", krmObj(
					krmFld("name", k8smap.KrmString("many-c")),
					krmFld("namespace", k8smap.KrmString("alpha")),
				)),
				krmFld("spec", krmObj(krmFld("containers", cs))),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 1:
			// Non-empty podSelector on NetworkPolicy.
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("networking.k8s.io/v1")),
				krmFld("kind", k8smap.KrmString("NetworkPolicy")),
				krmFld("metadata", krmObj(
					krmFld("name", k8smap.KrmString("np1")),
					krmFld("namespace", k8smap.KrmString("alpha")),
				)),
				krmFld("spec", krmObj(
					krmFld("podSelector", krmObj(krmFld("matchLabels", krmObj(krmFld("app", k8smap.KrmString("web")))))),
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Ingress"), k8smap.KrmString("Egress")}),
				)),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 2:
			// ipBlock.except fail-closed.
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("networking.k8s.io/v1")),
				krmFld("kind", k8smap.KrmString("NetworkPolicy")),
				krmFld("metadata", krmObj(
					krmFld("name", k8smap.KrmString("np2")),
					krmFld("namespace", k8smap.KrmString("alpha")),
				)),
				krmFld("spec", krmObj(
					krmFld("podSelector", krmObj()),
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Ingress"), k8smap.KrmString("Egress")}),
					krmFld("egress", k8smap.KrmArray{
						krmObj(krmFld("to", k8smap.KrmArray{
							krmObj(krmFld("ipBlock", krmObj(
								krmFld("cidr", k8smap.KrmString("10.0.0.0/16")),
								krmFld("except", k8smap.KrmArray{k8smap.KrmString("10.0.1.0/24")}),
							))),
						})),
					}),
				)),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 3:
			// SCTP protocol fail-closed.
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("networking.k8s.io/v1")),
				krmFld("kind", k8smap.KrmString("NetworkPolicy")),
				krmFld("metadata", krmObj(
					krmFld("name", k8smap.KrmString("np3")),
					krmFld("namespace", k8smap.KrmString("alpha")),
				)),
				krmFld("spec", krmObj(
					krmFld("podSelector", krmObj()),
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Ingress"), k8smap.KrmString("Egress")}),
					krmFld("ingress", k8smap.KrmArray{
						krmObj(
							krmFld("from", k8smap.KrmArray{
								krmObj(krmFld("ipBlock", krmObj(krmFld("cidr", k8smap.KrmString("10.0.0.0/24"))))),
							}),
							krmFld("ports", k8smap.KrmArray{
								krmObj(krmFld("protocol", k8smap.KrmString("SCTP")), krmFld("port", k8smap.KrmInt(80))),
							}),
						),
					}),
				)),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 4:
			// Named port fail-closed.
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("networking.k8s.io/v1")),
				krmFld("kind", k8smap.KrmString("NetworkPolicy")),
				krmFld("metadata", krmObj(
					krmFld("name", k8smap.KrmString("np4")),
					krmFld("namespace", k8smap.KrmString("alpha")),
				)),
				krmFld("spec", krmObj(
					krmFld("podSelector", krmObj()),
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Ingress"), k8smap.KrmString("Egress")}),
					krmFld("ingress", k8smap.KrmArray{
						krmObj(
							krmFld("from", k8smap.KrmArray{
								krmObj(krmFld("ipBlock", krmObj(krmFld("cidr", k8smap.KrmString("10.0.0.0/24"))))),
							}),
							krmFld("ports", k8smap.KrmArray{
								krmObj(krmFld("protocol", k8smap.KrmString("TCP")), krmFld("port", k8smap.KrmString("http"))),
							}),
						),
					}),
				)),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 5:
			obj := genValidKRM(rng, k8smap.KindUnit, false)
			sp, _ := obj.Get("spec")
			spObj := krmSetField(sp.(k8smap.KrmObject), "initContainers", k8smap.KrmArray{
				krmObj(krmFld("name", k8smap.KrmString("init")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
			})
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmSetField(obj, "spec", spObj)}
		case 6:
			obj := genValidKRM(rng, k8smap.KindUnit, false)
			sp, _ := obj.Get("spec")
			spObj := krmSetField(sp.(k8smap.KrmObject), "ephemeralContainers", k8smap.KrmArray{
				krmObj(krmFld("name", k8smap.KrmString("dbg")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
			})
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmSetField(obj, "spec", spObj)}
		default:
			cs := make(k8smap.KrmArray, 33)
			for i := range 33 {
				cs[i] = krmObj(
					krmFld("name", k8smap.KrmString(fmt.Sprintf("c-%02d", i))),
					krmFld("state", krmObj(krmFld("running", krmObj()))),
				)
			}
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("v1")),
				krmFld("kind", k8smap.KrmString("Pod")),
				krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("many-cs")), krmFld("namespace", k8smap.KrmString("alpha")))),
				krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{
					krmObj(krmFld("name", k8smap.KrmString("app")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
				}))),
				krmFld("status", krmObj(
					krmFld("phase", k8smap.KrmString("Running")),
					krmFld("containerStatuses", cs),
				)),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		}

	case "refTarget":
		// >32 distinct ref targets fails with refTarget in both strict and oracleProject modes.
		envArr := make(k8smap.KrmArray, 33)
		for i := range 33 {
			envArr[i] = krmObj(
				krmFld("name", k8smap.KrmString(fmt.Sprintf("K_%d", i))),
				krmFld("valueFrom", krmObj(krmFld("secretKeyRef", krmObj(
					krmFld("name", k8smap.KrmString(fmt.Sprintf("s-%d", i))),
					krmFld("key", k8smap.KrmString("v")),
				)))),
			)
		}
		obj := krmObj(
			krmFld("apiVersion", k8smap.KrmString("v1")),
			krmFld("kind", k8smap.KrmString("Pod")),
			krmFld("metadata", krmObj(
				krmFld("name", k8smap.KrmString("many-refs")),
				krmFld("namespace", k8smap.KrmString("alpha")),
			)),
			krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{
				krmObj(
					krmFld("name", k8smap.KrmString("main")),
					krmFld("image", k8smap.KrmString("busybox:1.36")),
					krmFld("env", envArr),
				),
			}))),
		)
		return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}

	default: // malformed
		switch rng.IntN(17) {
		case 0:
			obj := genValidKRM(rng, k8smap.KindSecret, false)
			obj.Fields = append(obj.Fields, krmFld("dup", k8smap.KrmInt(1)), krmFld("dup", k8smap.KrmInt(2)))
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: obj}
		case 1:
			obj := genValidKRM(rng, k8smap.KindNetworkPolicy, false)
			m, _ := obj.Get("metadata")
			mo := krmSetField(m.(k8smap.KrmObject), "name", k8smap.KrmString(k8smap.DefaultDenyPolicyName))
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmSetField(obj, "metadata", mo)}
		case 2:
			obj := genValidKRM(rng, k8smap.KindConfigMap, false)
			m, _ := obj.Get("metadata")
			mo := krmSetField(m.(k8smap.KrmObject), "resourceVersion", k8smap.KrmString(pick(rng, []string{"0", "01", "abc", "-1"})))
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmSetField(obj, "metadata", mo)}
		case 3:
			obj := genValidKRM(rng, k8smap.KindUnit, false)
			obj = krmSetField(obj, "status", krmObj(krmFld("conditions", k8smap.KrmArray{
				krmObj(krmFld("type", k8smap.KrmString("Ready")), krmFld("status", k8smap.KrmString("True")), krmFld("reason", k8smap.KrmString("Ok"))),
				krmObj(krmFld("type", k8smap.KrmString("Ready")), krmFld("status", k8smap.KrmString("False")), krmFld("reason", k8smap.KrmString("Dup"))),
			})))
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: obj}
		case 4:
			obj := genValidKRM(rng, k8smap.KindWorkload, false)
			sp, _ := obj.Get("spec")
			spObj := krmSetField(sp.(k8smap.KrmObject), "replicas", k8smap.KrmInt(-1))
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmSetField(obj, "spec", spObj)}
		case 5:
			// Invalid base64 Secret data.
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("v1")),
				krmFld("kind", k8smap.KrmString("Secret")),
				krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("s1")), krmFld("namespace", k8smap.KrmString("alpha")))),
				krmFld("data", krmObj(krmFld("pw", k8smap.KrmString(pick(rng, kmBadBase64))))),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 6:
			// PARITY-1: non-object matchLabels in namespaceSelector.
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("networking.k8s.io/v1")),
				krmFld("kind", k8smap.KrmString("NetworkPolicy")),
				krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("np-bad")), krmFld("namespace", k8smap.KrmString("alpha")))),
				krmFld("spec", krmObj(
					krmFld("podSelector", krmObj()),
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Ingress"), k8smap.KrmString("Egress")}),
					krmFld("ingress", k8smap.KrmArray{krmObj(
						krmFld("from", k8smap.KrmArray{krmObj(krmFld("namespaceSelector", krmObj(krmFld("matchLabels", k8smap.KrmString("bad")))))}),
					)}),
				)),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 7:
			// PARITY-2: non-object hostPath combined with extra volume field.
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("v1")),
				krmFld("kind", k8smap.KrmString("Pod")),
				krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p-bad")), krmFld("namespace", k8smap.KrmString("alpha")))),
				krmFld("spec", krmObj(
					krmFld("volumes", k8smap.KrmArray{krmObj(
						krmFld("name", k8smap.KrmString("v1")),
						krmFld("hostPath", k8smap.KrmString("bad")),
						krmFld("emptyDir", krmObj()),
					)}),
					krmFld("containers", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("main")), krmFld("image", k8smap.KrmString("busybox:1.36")))}),
				)),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 8:
			// ReplicaSet with restartPolicy != Always.
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("apps/v1")),
				krmFld("kind", k8smap.KrmString("ReplicaSet")),
				krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("rs1")), krmFld("namespace", k8smap.KrmString("alpha")))),
				krmFld("spec", krmObj(
					krmFld("replicas", k8smap.KrmInt(1)),
					krmFld("selector", krmObj(krmFld("matchLabels", krmObj(krmFld("nayutar.io/workload", k8smap.KrmString("rs1")))))),
					krmFld("template", krmObj(
						krmFld("metadata", krmObj(krmFld("labels", krmObj(krmFld("nayutar.io/workload", k8smap.KrmString("rs1")))))),
						krmFld("spec", krmObj(
							krmFld("restartPolicy", k8smap.KrmString("Never")),
							krmFld("containers", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("main")), krmFld("image", k8smap.KrmString("busybox:1.36")))}),
						)),
					)),
				)),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 9:
			// Empty condition type is malformed in both modes.
			obj := genValidKRM(rng, k8smap.KindUnit, false)
			obj = krmSetField(obj, "status", krmObj(krmFld("conditions", k8smap.KrmArray{
				krmObj(
					krmFld("type", k8smap.KrmString("")),
					krmFld("status", k8smap.KrmString("True")),
					krmFld("reason", k8smap.KrmString("Ok")),
				),
			})))
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: obj}
		case 10:
			// Non-array ignored spec.egress when policyTypes=["Ingress"] must be malformed in both modes.
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("networking.k8s.io/v1")),
				krmFld("kind", k8smap.KrmString("NetworkPolicy")),
				krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("np-bad-egr")), krmFld("namespace", k8smap.KrmString("alpha")))),
				krmFld("spec", krmObj(
					krmFld("podSelector", krmObj()),
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Ingress")}),
					krmFld("egress", k8smap.KrmInt(12345)),
				)),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 11:
			// Out-of-range port 99999 combined with SCTP must return malformed (inline range check).
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("networking.k8s.io/v1")),
				krmFld("kind", k8smap.KrmString("NetworkPolicy")),
				krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("np-bad-port")), krmFld("namespace", k8smap.KrmString("alpha")))),
				krmFld("spec", krmObj(
					krmFld("podSelector", krmObj()),
					krmFld("policyTypes", k8smap.KrmArray{k8smap.KrmString("Ingress"), k8smap.KrmString("Egress")}),
					krmFld("ingress", k8smap.KrmArray{
						krmObj(
							krmFld("from", k8smap.KrmArray{krmObj(krmFld("ipBlock", krmObj(krmFld("cidr", k8smap.KrmString("10.0.0.0/24")))))}),
							krmFld("ports", k8smap.KrmArray{krmObj(krmFld("protocol", k8smap.KrmString("TCP")), krmFld("port", k8smap.KrmInt(99999)))}),
						),
						krmObj(
							krmFld("from", k8smap.KrmArray{krmObj(krmFld("ipBlock", krmObj(krmFld("cidr", k8smap.KrmString("10.0.1.0/24")))))}),
							krmFld("ports", k8smap.KrmArray{krmObj(krmFld("protocol", k8smap.KrmString("SCTP")), krmFld("port", k8smap.KrmInt(80)))}),
						),
					}),
				)),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 12:
			obj := genValidKRM(rng, k8smap.KindUnit, false)
			obj = krmSetField(obj, "status", krmObj(krmFld("conditions", k8smap.KrmArray{
				krmObj(
					krmFld("type", k8smap.KrmString("example.com/CustomGate")),
					krmFld("status", k8smap.KrmString("True")),
					krmFld("reason", k8smap.KrmString("free form")),
					krmFld("lastTransitionTime", k8smap.KrmString("not-a-timestamp")),
				),
			})))
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: obj}
		case 13:
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("v1")),
				krmFld("kind", k8smap.KrmString("Pod")),
				krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p-empty")), krmFld("namespace", k8smap.KrmString("alpha")))),
				krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{}))),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 14:
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("v1")),
				krmFld("kind", k8smap.KrmString("Pod")),
				krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p-dup")), krmFld("namespace", k8smap.KrmString("alpha")))),
				krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{
					krmObj(krmFld("name", k8smap.KrmString("dup")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
					krmObj(krmFld("name", k8smap.KrmString("dup")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
				}))),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		case 15:
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("v1")),
				krmFld("kind", k8smap.KrmString("Pod")),
				krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p-badrc")), krmFld("namespace", k8smap.KrmString("alpha")))),
				krmFld("spec", krmObj(
					krmFld("runtimeClassName", k8smap.KrmString(pick(rng, kmInvalidRuntimeClasses))),
					krmFld("containers", k8smap.KrmArray{
						krmObj(krmFld("name", k8smap.KrmString("app")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
					}),
				)),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		default:
			obj := krmObj(
				krmFld("apiVersion", k8smap.KrmString("v1")),
				krmFld("kind", k8smap.KrmString("Pod")),
				krmFld("metadata", krmObj(krmFld("name", k8smap.KrmString("p-badname")), krmFld("namespace", k8smap.KrmString("alpha")))),
				krmFld("spec", krmObj(krmFld("containers", k8smap.KrmArray{
					krmObj(krmFld("name", k8smap.KrmString("Bad_Name")), krmFld("image", k8smap.KrmString("busybox:1.36"))),
				}))),
			)
			return k8sMapCase{ID: id, Op: "fromKRM", Mode: mode, Krm: krmShuffleObject(rng, obj)}
		}
	}
}

func genK8sMapBucketCase(rng *rand.Rand, id int, bucket string) k8sMapCase {
	opMode, outcome, _ := strings.Cut(bucket, "/")
	switch opMode {
	case "toKRM":
		if outcome == "ok" {
			kind := pick(rng, genAllKinds())
			return k8sMapCase{
				ID:     id,
				Op:     "toKRM",
				Tenant: pick(rng, kmTenants),
				Doc:    genValidEnvelope(rng, kind),
			}
		}
		return genToKRMFailureCase(rng, id, outcome)

	case "fromKRM-strict":
		if outcome == "ok" {
			kind := pick(rng, genAllKinds())
			return k8sMapCase{
				ID:   id,
				Op:   "fromKRM",
				Mode: k8smap.ModeStrict,
				Krm:  genValidKRM(rng, kind, false),
			}
		}
		return genFromKRMFailureCase(rng, id, k8smap.ModeStrict, outcome)

	default: // fromKRM-oracleProject
		if outcome == "ok" {
			kind := pick(rng, genAllKinds())
			return k8sMapCase{
				ID:   id,
				Op:   "fromKRM",
				Mode: k8smap.ModeOracleProject,
				Krm:  genValidKRM(rng, kind, chance(rng, 85)),
			}
		}
		return genFromKRMFailureCase(rng, id, k8smap.ModeOracleProject, outcome)
	}
}

func k8sMapPinnedEdgeCases(startID int) []k8sMapCase {
	id := startID
	nextID := func() int {
		v := id
		id++
		return v
	}
	unitDoc := func(specFields []lkal.Field, status *lkal.Record) lkal.Record {
		top := []lkal.Field{
			envField("meta", envRec(
				envField("group", lkal.String("work.nayutar")),
				envField("kind", lkal.String("unit")),
				envField("name", lkal.String("demo")),
			)),
			envField("spec", lkal.Record{Fields: specFields}),
		}
		if status != nil {
			top = append(top, envField("status", *status))
		}
		return lkal.Record{Fields: top}
	}
	podObj := func(specFields []k8smap.KrmField, status *k8smap.KrmObject) k8smap.KrmObject {
		top := []k8smap.KrmField{
			krmFld("apiVersion", k8smap.KrmString("v1")),
			krmFld("kind", k8smap.KrmString("Pod")),
			krmFld("metadata", krmObj(
				krmFld("name", k8smap.KrmString("demo")),
				krmFld("namespace", k8smap.KrmString("alpha")),
			)),
			krmFld("spec", k8smap.KrmObject{Fields: specFields}),
		}
		if status != nil {
			top = append(top, krmFld("status", *status))
		}
		return k8smap.KrmObject{Fields: top}
	}
	rsObj := func(podSpecFields []k8smap.KrmField) k8smap.KrmObject {
		return krmObj(
			krmFld("apiVersion", k8smap.KrmString("apps/v1")),
			krmFld("kind", k8smap.KrmString("ReplicaSet")),
			krmFld("metadata", krmObj(
				krmFld("name", k8smap.KrmString("demo")),
				krmFld("namespace", k8smap.KrmString("alpha")),
			)),
			krmFld("spec", krmObj(
				krmFld("replicas", k8smap.KrmInt(2)),
				krmFld("selector", krmObj(krmFld("matchLabels", krmObj(krmFld("nayutar.io/workload", k8smap.KrmString("demo")))))),
				krmFld("template", krmObj(
					krmFld("metadata", krmObj(krmFld("labels", krmObj(krmFld("nayutar.io/workload", k8smap.KrmString("demo")))))),
					krmFld("spec", k8smap.KrmObject{Fields: podSpecFields}),
				)),
			)),
		)
	}
	mc := func(name, image string, extra ...k8smap.KrmField) k8smap.KrmObject {
		f := []k8smap.KrmField{
			krmFld("name", k8smap.KrmString(name)),
			krmFld("image", k8smap.KrmString(image)),
		}
		f = append(f, extra...)
		return k8smap.KrmObject{Fields: f}
	}

	c32LKAL := make([]lkal.Field, 32)
	c32KRM := make(k8smap.KrmArray, 32)
	for i := range 32 {
		name := fmt.Sprintf("peer-%02d", 32-i)
		c32LKAL[i] = envField(name, envRec(
			envField("order", lkal.Int(orderedset.Step*int64(i+1))),
			envField("image", lkal.String("busybox:1.36")),
		))
		c32KRM[i] = mc(name, "busybox:1.36")
	}
	c33LKAL := append(slices.Clone(c32LKAL), envField("peer-33", envRec(
		envField("order", lkal.Int(330)),
		envField("image", lkal.String("busybox:1.36")),
	)))
	c33KRM := make(k8smap.KrmArray, 33)
	for i := range 33 {
		c33KRM[i] = mc(fmt.Sprintf("c-%02d", i), "busybox:1.36")
	}
	c33DupKRM := slices.Clone(c33KRM)
	c33DupKRM[32] = mc("c-00", "busybox:1.36")

	cs33KRM := make(k8smap.KrmArray, 33)
	cs33LKAL := make([]lkal.Field, 33)
	for i := range 33 {
		name := fmt.Sprintf("c-%02d", i)
		cs33KRM[i] = krmObj(krmFld("name", k8smap.KrmString(name)), krmFld("state", krmObj(krmFld("running", krmObj()))))
		cs33LKAL[i] = envField(name, envRec(envField("state", lkal.Enum("running"))))
	}

	twoLKAL := envRec(
		envField("zeta", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))),
		envField("alpha", envRec(envField("order", lkal.Int(20)), envField("image", lkal.String("busybox:1.36")))),
	)
	sharedLKAL := envRec(
		envField("writer", envRec(
			envField("order", lkal.Int(10)),
			envField("image", lkal.String("busybox:1.36")),
			envField("mounts", envRec(
				envField("shared-vol", envRec(envField("source", lkal.String("/var/lib/shared")), envField("destination", lkal.String("/out")))),
				envField("z-vol", envRec(envField("source", lkal.String("/var/lib/z")), envField("destination", lkal.String("/z")))),
			)),
		)),
		envField("reader", envRec(
			envField("order", lkal.Int(20)),
			envField("image", lkal.String("busybox:1.36")),
			envField("mounts", envRec(
				envField("shared-vol", envRec(envField("source", lkal.String("/var/lib/shared")), envField("destination", lkal.String("/in")), envField("options", lkal.List{lkal.String("ro")}))),
				envField("a-vol", envRec(envField("source", lkal.String("/var/lib/a")), envField("destination", lkal.String("/a")))),
			)),
		)),
	)
	conflictLKAL := envRec(
		envField("a", envRec(
			envField("order", lkal.Int(10)),
			envField("image", lkal.String("busybox:1.36")),
			envField("mounts", envRec(envField("shared", envRec(envField("source", lkal.String("/var/lib/one")), envField("destination", lkal.String("/mnt/a")))))),
		)),
		envField("b", envRec(
			envField("order", lkal.Int(20)),
			envField("image", lkal.String("busybox:1.36")),
			envField("mounts", envRec(envField("shared", envRec(envField("source", lkal.String("/var/lib/two")), envField("destination", lkal.String("/mnt/b")))))),
		)),
	)
	nonCanonOrder := envRec(
		envField("a", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))),
		envField("b", envRec(envField("order", lkal.Int(30)), envField("image", lkal.String("busybox:1.36")))),
	)
	dupOrder := envRec(
		envField("a", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))),
		envField("b", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))),
	)
	refsMap := envRec(envField("DB_PASS", lkal.Ref{"secret", "db-creds", "spec", "data", "password"}))
	refs33 := make([]lkal.Field, 33)
	for i := range 33 {
		refs33[i] = envField(fmt.Sprintf("r%d", i), lkal.Ref{"secret", fmt.Sprintf("s-%d", i)})
	}

	defectiveMultiPod := podObj([]k8smap.KrmField{
		krmFld("runtimeClassName", k8smap.KrmString("runc")),
		krmFld("shareProcessNamespace", k8smap.KrmBool(true)),
		krmFld("hostNetwork", k8smap.KrmBool(true)),
		krmFld("hostPID", k8smap.KrmBool(true)),
		krmFld("hostIPC", k8smap.KrmBool(true)),
		krmFld("hostUsers", k8smap.KrmBool(false)),
		krmFld("containers", k8smap.KrmArray{
			mc("zeta", "busybox:1.36", krmFld("ports", k8smap.KrmArray{krmObj(krmFld("containerPort", k8smap.KrmInt(8080)))})),
			mc("alpha", "busybox:1.36", krmFld("resources", krmObj(krmFld("limits", krmObj(krmFld("cpu", k8smap.KrmString("100m"))))))),
		}),
	}, &k8smap.KrmObject{Fields: []k8smap.KrmField{
		krmFld("phase", k8smap.KrmString("Running")),
		krmFld("containerStatuses", k8smap.KrmArray{
			krmObj(krmFld("name", k8smap.KrmString("zeta")), krmFld("restartCount", k8smap.KrmInt(1)), krmFld("state", krmObj(krmFld("running", krmObj())))),
			krmObj(krmFld("name", k8smap.KrmString("alpha")), krmFld("restartCount", k8smap.KrmInt(4)), krmFld("state", krmObj(krmFld("running", krmObj())))),
		}),
	}})

	partialRCPod := podObj([]k8smap.KrmField{
		krmFld("containers", k8smap.KrmArray{mc("a", "busybox:1.36"), mc("b", "busybox:1.36")}),
	}, &k8smap.KrmObject{Fields: []k8smap.KrmField{
		krmFld("phase", k8smap.KrmString("Running")),
		krmFld("containerStatuses", k8smap.KrmArray{
			krmObj(krmFld("name", k8smap.KrmString("a")), krmFld("restartCount", k8smap.KrmInt(1)), krmFld("state", krmObj(krmFld("running", krmObj())))),
			krmObj(krmFld("name", k8smap.KrmString("b")), krmFld("state", krmObj(krmFld("running", krmObj())))),
		}),
	}})

	twoWithRefsPod := podObj([]k8smap.KrmField{
		krmFld("containers", k8smap.KrmArray{
			mc("a", "busybox:1.36", krmFld("env", k8smap.KrmArray{
				krmObj(
					krmFld("name", k8smap.KrmString("SECRET_VAL")),
					krmFld("valueFrom", krmObj(krmFld("secretKeyRef", krmObj(
						krmFld("name", k8smap.KrmString("my-sec")),
						krmFld("key", k8smap.KrmString("k")),
					)))),
				),
			})),
			mc("b", "busybox:1.36", krmFld("envFrom", k8smap.KrmArray{
				krmObj(krmFld("configMapRef", krmObj(krmFld("name", k8smap.KrmString("my-cm"))))),
			})),
		}),
	}, nil)

	twoWithCrossTenantRefPod := podObj([]k8smap.KrmField{
		krmFld("containers", k8smap.KrmArray{
			mc("a", "busybox:1.36", krmFld("env", k8smap.KrmArray{
				krmObj(
					krmFld("name", k8smap.KrmString("SECRET_VAL")),
					krmFld("valueFrom", krmObj(krmFld("secretKeyRef", krmObj(
						krmFld("namespace", k8smap.KrmString("other")),
						krmFld("name", k8smap.KrmString("my-sec")),
						krmFld("key", k8smap.KrmString("k")),
					)))),
				),
			})),
			mc("b", "busybox:1.36"),
		}),
	}, nil)

	unusedVolPod := podObj([]k8smap.KrmField{
		krmFld("volumes", k8smap.KrmArray{
			krmObj(krmFld("name", k8smap.KrmString("unused")), krmFld("hostPath", krmObj(krmFld("path", k8smap.KrmString("/tmp/u"))))),
		}),
		krmFld("containers", k8smap.KrmArray{mc("a", "busybox:1.36"), mc("b", "busybox:1.36")}),
	}, nil)

	runcPod := podObj([]k8smap.KrmField{
		krmFld("runtimeClassName", k8smap.KrmString("runc")),
		krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")}),
	}, nil)
	runcRS := rsObj([]k8smap.KrmField{
		krmFld("runtimeClassName", k8smap.KrmString("runc")),
		krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")}),
	})

	statusMixed := envRec(
		envField("phase", lkal.Enum("running")),
		envField("restartCount", lkal.Int(2)),
		envField("containers", envRec(
			envField("zeta", envRec(envField("state", lkal.Enum("exited")), envField("lastExitCode", lkal.Int(0)))),
			envField("alpha", envRec(envField("state", lkal.Enum("running")))),
		)),
	)
	statusSucceeded := envRec(
		envField("phase", lkal.Enum("succeeded")),
		envField("lastExitCode", lkal.Int(0)),
		envField("restartCount", lkal.Int(0)),
		envField("containers", envRec(
			envField("zeta", envRec(envField("state", lkal.Enum("exited")), envField("lastExitCode", lkal.Int(0)))),
			envField("alpha", envRec(envField("state", lkal.Enum("exited")), envField("lastExitCode", lkal.Int(0)))),
		)),
	)
	statusExitedNoCode := envRec(
		envField("phase", lkal.Enum("failed")),
		envField("containers", envRec(
			envField("zeta", envRec(envField("state", lkal.Enum("exited")))),
		)),
	)
	statusRCNoContainers := envRec(
		envField("phase", lkal.Enum("running")),
		envField("restartCount", lkal.Int(1)),
	)
	statusBadMultiExit := envRec(
		envField("phase", lkal.Enum("running")),
		envField("lastExitCode", lkal.Int(0)),
		envField("containers", envRec(
			envField("zeta", envRec(envField("state", lkal.Enum("exited")), envField("lastExitCode", lkal.Int(0)))),
			envField("alpha", envRec(envField("state", lkal.Enum("exited")), envField("lastExitCode", lkal.Int(0)))),
		)),
	)
	status33 := envRec(
		envField("phase", lkal.Enum("running")),
		envField("containers", lkal.Record{Fields: cs33LKAL}),
	)

	return []k8sMapCase{
		// Valid 32 containers (toKRM & fromKRM), shared volumes, runtimeClass variants, multi-container status
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", lkal.Record{Fields: c32LKAL})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("containers", c32KRM)}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", sharedLKAL), envField("runtimeClass", lkal.String("kata"))}, &statusMixed)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", twoLKAL), envField("runtimeClass", lkal.String("runc"))}, &statusSucceeded)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", twoLKAL)}, nil)},
		// ToKRM rejections
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", lkal.Record{})}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", lkal.Record{Fields: c33LKAL})}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", nonCanonOrder)}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", dupOrder)}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", conflictLKAL)}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", twoLKAL), envField("refs", refsMap)}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", twoLKAL), envField("refs", lkal.Record{Fields: refs33})}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", twoLKAL)}, &statusExitedNoCode)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", twoLKAL)}, &statusRCNoContainers)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", twoLKAL)}, &statusBadMultiExit)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", twoLKAL)}, &status33)},
		// FromKRM rejections & oracle projections
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("containers", k8smap.KrmArray{})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("containers", c33KRM)}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{krmFld("containers", c33KRM)}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("containers", c33DupKRM)}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("containers", k8smap.KrmArray{mc("dup", "busybox:1.36"), mc("dup", "busybox:1.36")})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: runcPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: runcPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: runcRS},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: runcRS},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("runtimeClassName", k8smap.KrmNull{}), krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("runtimeClassName", k8smap.KrmString("")), krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("runtimeClassName", k8smap.KrmString("kata.v2")), krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{krmFld("runtimeClassName", k8smap.KrmString("kata.v2")), krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("runtimeClassName", k8smap.KrmString("Bad_RC!")), krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{krmFld("runtimeClassName", k8smap.KrmString("kata..v2")), krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("initContainers", k8smap.KrmArray{mc("i", "busybox:1.36")}), krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{krmFld("initContainers", k8smap.KrmArray{}), krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("ephemeralContainers", k8smap.KrmArray{mc("e", "busybox:1.36")}), krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{krmFld("ephemeralContainers", k8smap.KrmArray{}), krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: twoWithRefsPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: twoWithRefsPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: twoWithCrossTenantRefPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: twoWithCrossTenantRefPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: unusedVolPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: unusedVolPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: defectiveMultiPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: defectiveMultiPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: partialRCPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: partialRCPod},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, &k8smap.KrmObject{Fields: []k8smap.KrmField{krmFld("phase", k8smap.KrmString("Running")), krmFld("containerStatuses", cs33KRM)}})},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")})}, &k8smap.KrmObject{Fields: []k8smap.KrmField{krmFld("phase", k8smap.KrmString("Running")), krmFld("containerStatuses", k8smap.KrmArray{})}})},
		// Additional parity stress cases
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", twoLKAL)}, &lkal.Record{Fields: []lkal.Field{envField("phase", lkal.Enum("running")), envField("containers", lkal.Record{})}})},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{envField("containers", twoLKAL)}, &lkal.Record{Fields: []lkal.Field{envField("phase", lkal.Enum("running")), envField("restartCount", lkal.Int(0)), envField("containers", lkal.Record{})}})},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("volumes", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("tmp")), krmFld("emptyDir", krmObj()))}),
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36", krmFld("volumeMounts", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("tmp")), krmFld("mountPath", k8smap.KrmString("/tmp")))})),
				mc("b", "busybox:1.36", krmFld("volumeMounts", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("tmp")), krmFld("mountPath", k8smap.KrmString("/tmp")))})),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36", krmFld("envFrom", k8smap.KrmArray{
					krmObj(krmFld("prefix", k8smap.KrmString("CM_")), krmFld("configMapRef", krmObj(krmFld("name", k8smap.KrmString("cm")), krmFld("optional", k8smap.KrmBool(true))))),
				})),
				mc("b", "busybox:1.36"),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36", krmFld("env", k8smap.KrmArray{
					krmObj(krmFld("name", k8smap.KrmString("POD_NAME")), krmFld("valueFrom", krmObj(krmFld("fieldRef", krmObj(krmFld("fieldPath", k8smap.KrmString("metadata.name"))))))),
				})),
				mc("b", "busybox:1.36"),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36", krmFld("env", k8smap.KrmArray{
					krmObj(krmFld("name", k8smap.KrmString("POD_NAME")), krmFld("valueFrom", krmObj(krmFld("fieldRef", krmObj(krmFld("fieldPath", k8smap.KrmString("metadata.name"))))))),
				})),
				mc("b", "busybox:1.36"),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36", krmFld("env", k8smap.KrmArray{
					krmObj(krmFld("name", k8smap.KrmString("CFG_KEY")), krmFld("valueFrom", krmObj(krmFld("configMapKeyRef", krmObj(krmFld("name", k8smap.KrmString("cfg")), krmFld("key", k8smap.KrmString("k"))))))),
				})),
				mc("b", "busybox:1.36"),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36", krmFld("env", k8smap.KrmArray{
					krmObj(krmFld("name", k8smap.KrmString("CFG_KEY")), krmFld("valueFrom", krmObj(krmFld("configMapKeyRef", krmObj(krmFld("name", k8smap.KrmString("cfg")), krmFld("key", k8smap.KrmString("k")), krmFld("optional", k8smap.KrmBool(true))))))),
				})),
				mc("b", "busybox:1.36"),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36", krmFld("env", k8smap.KrmArray{
					krmObj(krmFld("name", k8smap.KrmString("CPU_LIM")), krmFld("valueFrom", krmObj(krmFld("resourceFieldRef", krmObj(krmFld("resource", k8smap.KrmString("limits.cpu")), krmFld("divisor", k8smap.KrmString("1m"))))))),
				})),
				mc("b", "busybox:1.36"),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36", krmFld("env", k8smap.KrmArray{
					krmObj(krmFld("name", k8smap.KrmString("CPU_LIM")), krmFld("valueFrom", krmObj(krmFld("resourceFieldRef", krmObj(krmFld("resource", k8smap.KrmString("limits.cpu")), krmFld("divisor", k8smap.KrmInt(1))))))),
				})),
				mc("b", "busybox:1.36"),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36"),
				mc("b", "busybox:1.36", krmFld("envFrom", k8smap.KrmArray{
					krmObj(krmFld("configMapRef", krmObj(krmFld("name", k8smap.KrmString("cfg"))))),
				})),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36"),
				mc("b", "busybox:1.36", krmFld("envFrom", k8smap.KrmArray{
					krmObj(krmFld("configMapRef", krmObj(krmFld("name", k8smap.KrmString("cfg"))))),
					krmObj(krmFld("secretRef", krmObj(krmFld("name", k8smap.KrmString("sec")), krmFld("optional", k8smap.KrmBool(true))))),
				})),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36", krmFld("env", k8smap.KrmArray{
					krmObj(krmFld("name", k8smap.KrmString("BAD_FR")), krmFld("valueFrom", krmObj(krmFld("fieldRef", krmObj(krmFld("fieldPath", k8smap.KrmInt(1))))))),
				})),
				mc("b", "busybox:1.36"),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36"),
				mc("b", "busybox:1.36", krmFld("envFrom", k8smap.KrmArray{krmObj()})),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{mc("a", "busybox:1.36")}),
		}, &k8smap.KrmObject{Fields: []k8smap.KrmField{
			krmFld("phase", k8smap.KrmString("Pending")),
			krmFld("containerStatuses", k8smap.KrmArray{
				krmObj(krmFld("name", k8smap.KrmString("a")), krmFld("state", krmObj())),
			}),
		}})},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{mc("a", "busybox:1.36")}),
		}, &k8smap.KrmObject{Fields: []k8smap.KrmField{
			krmFld("phase", k8smap.KrmString("Pending")),
			krmFld("containerStatuses", k8smap.KrmArray{
				krmObj(krmFld("name", k8smap.KrmString("a")), krmFld("state", krmObj(krmFld("waiting", krmObj(krmFld("reason", k8smap.KrmString("ErrImagePull"))))))),
			}),
		}})},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{mc("a", "busybox:1.36"), mc("b", "busybox:1.36")}),
		}, &k8smap.KrmObject{Fields: []k8smap.KrmField{
			krmFld("phase", k8smap.KrmString("Running")),
			krmFld("containerStatuses", k8smap.KrmArray{
				krmObj(krmFld("name", k8smap.KrmString("a")), krmFld("state", krmObj(krmFld("running", krmObj())))),
				krmObj(krmFld("name", k8smap.KrmString("b")), krmFld("restartCount", k8smap.KrmInt(0)), krmFld("state", krmObj(krmFld("running", krmObj())))),
			}),
		}})},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{mc("a", "busybox:1.36"), mc("b", "busybox:1.36")}),
		}, &k8smap.KrmObject{Fields: []k8smap.KrmField{
			krmFld("phase", k8smap.KrmString("Running")),
			krmFld("containerStatuses", k8smap.KrmArray{
				krmObj(krmFld("name", k8smap.KrmString("a")), krmFld("state", krmObj(krmFld("running", krmObj())))),
				krmObj(krmFld("name", k8smap.KrmString("b")), krmFld("restartCount", k8smap.KrmInt(0)), krmFld("state", krmObj(krmFld("running", krmObj())))),
			}),
		}})},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{
			krmFld("hostNetwork", k8smap.KrmBool(true)),
			krmFld("containers", k8smap.KrmArray{}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{
			krmFld("volumes", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("shared")), krmFld("hostPath", krmObj(krmFld("path", k8smap.KrmString("/data")))))}),
			krmFld("containers", k8smap.KrmArray{
				mc("a", "busybox:1.36", krmFld("volumeMounts", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("shared")), krmFld("mountPath", k8smap.KrmString("/same")))})),
				mc("b", "busybox:1.36", krmFld("volumeMounts", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("shared")), krmFld("mountPath", k8smap.KrmString("/same")))})),
			}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: rsObj([]k8smap.KrmField{
			krmFld("runtimeClassName", k8smap.KrmString("kata")),
			krmFld("containers", k8smap.KrmArray{mc("zeta", "busybox:1.36"), mc("alpha", "busybox:1.36")}),
		})},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: envRec(
			envField("meta", envRec(
				envField("group", lkal.String("net.nayutar")),
				envField("kind", lkal.String("networkpolicy")),
				envField("name", lkal.String("allow-icmp")),
			)),
			envField("spec", envRec(
				envField("intraTenant", lkal.Enum("deny")),
				envField("rules", envRec(envField("ingress-0", envRec(
					envField("order", lkal.Int(10)),
					envField("direction", lkal.Enum("ingress")),
					envField("peerTenant", lkal.String("beta-1")),
					envField("protocol", lkal.Enum("icmp")),
				)))),
			)),
		)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: envRec(
			envField("meta", envRec(
				envField("group", lkal.String("work.nayutar")),
				envField("kind", lkal.String("workload")),
				envField("name", lkal.String("wl-non-always")),
			)),
			envField("spec", envRec(
				envField("replicas", lkal.Int(2)),
				envField("template", envRec(
					envField("containers", twoLKAL),
					envField("restart", lkal.Enum("onFailure")),
				)),
			)),
		)},
		// Device subtrees on units and workloads (schema-valid -> unsupportedFeature).
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("devices", envRec(envField("gpu", envRec(
				envField("class", lkal.String("gpu")),
				envField("count", lkal.Int(1)),
				envField("attributes", envRec(
					envField("vram", envRec(envField("type", lkal.Enum("bytes")), envField("min", lkal.Quantity{Number: "16", Unit: "Gi"}))),
					envField("ecc", envRec(envField("type", lkal.Enum("bool")), envField("equals", lkal.Bool(true)))),
				)),
				envField("slice", envRec(envField("compute", lkal.Decimal("0.5")))),
				envField("container", lkal.String("app")),
			)))),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("devices", envRec(
				envField("gpu0", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))),
				envField("nic0", envRec(envField("class", lkal.String("nic")), envField("container", lkal.String("app")))),
			)),
			envField("deviceTopology", envRec(envField("colocate", envRec(
				envField("requests", lkal.List{lkal.String("gpu0"), lkal.String("nic0")}),
				envField("relation", lkal.Enum("same")),
				envField("level", lkal.Enum("numa")),
			)))),
		}, nil)},
		// Unit with spec/placement/devices WITHOUT spec/devices -> unsupportedFeature.
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("placement", envRec(
				envField("node", lkal.String("node-0")),
				envField("epoch", lkal.Int(1)),
				envField("devices", envRec(envField("gpu", envRec(
					envField("forNode", lkal.String("node-0")),
					envField("forRequest", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))),
					envField("ids", lkal.List{lkal.String("gpu0")}),
				)))),
			)),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("devices", envRec(envField("gpu", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))))),
			envField("placement", envRec(
				envField("node", lkal.String("node-0")),
				envField("epoch", lkal.Int(1)),
				envField("devices", envRec(envField("gpu", envRec(
					envField("forNode", lkal.String("node-0")),
					envField("forRequest", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))),
					envField("ids", lkal.List{lkal.String("gpu0")}),
				)))),
			)),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("placement", envRec(
				envField("node", lkal.String("node-0")),
				envField("epoch", lkal.Int(1)),
				envField("forTopology", envRec(envField("colocate", envRec(
					envField("requests", lkal.List{lkal.String("gpu0"), lkal.String("nic0")}),
					envField("relation", lkal.Enum("same")),
					envField("level", lkal.Enum("numa")),
				)))),
			)),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("placement", envRec(
				envField("node", lkal.String("node-0")),
				envField("epoch", lkal.Int(1)),
				envField("devices", envRec(envField("gpu", envRec(
					envField("forNode", lkal.String("node-0")),
					envField("forRequest", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))),
					envField("ids", lkal.List{lkal.String("gpu0")}),
				)))),
				envField("forTopology", envRec(envField("colocate", envRec(
					envField("requests", lkal.List{lkal.String("gpu0"), lkal.String("nic0")}),
					envField("relation", lkal.Enum("same")),
					envField("level", lkal.Enum("pcie-root")),
				)))),
			)),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: envRec(
			envField("meta", envRec(
				envField("group", lkal.String("work.nayutar")),
				envField("kind", lkal.String("workload")),
				envField("name", lkal.String("wl-dev")),
			)),
			envField("spec", envRec(
				envField("replicas", lkal.Int(1)),
				envField("template", envRec(
					envField("restart", lkal.Enum("always")),
					envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
					envField("devices", envRec(envField("gpu", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))))),
				)),
			)),
		)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: envRec(
			envField("meta", envRec(
				envField("group", lkal.String("work.nayutar")),
				envField("kind", lkal.String("workload")),
				envField("name", lkal.String("wl-topo")),
			)),
			envField("spec", envRec(
				envField("replicas", lkal.Int(1)),
				envField("template", envRec(
					envField("restart", lkal.Enum("always")),
					envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
					envField("devices", envRec(
						envField("gpu0", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))),
						envField("nic0", envRec(envField("class", lkal.String("nic")), envField("container", lkal.String("app")))),
					)),
					envField("deviceTopology", envRec(envField("colocate", envRec(
						envField("requests", lkal.List{lkal.String("gpu0"), lkal.String("nic0")}),
						envField("relation", lkal.Enum("same")),
						envField("level", lkal.Enum("pcie-root")),
					)))),
				)),
			)),
		)},
		// Backoff non-decreasing rule (explicit and one-sided post-completion) + error precedence.
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("backoffBaseMs", lkal.Int(5000)),
			envField("backoffMaxMs", lkal.Int(1000)),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("backoffBaseMs", lkal.Int(500000)),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("backoffMaxMs", lkal.Int(500)),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("backoffBaseMs", lkal.Int(500000)),
			envField("devices", envRec(envField("gpu", envRec(envField("class", lkal.String("gpu")), envField("container", lkal.String("app")))))),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("backoffBaseMs", lkal.Int(500000)),
			envField("placement", envRec(
				envField("node", lkal.String("node-0")),
				envField("epoch", lkal.Int(1)),
				envField("forTopology", envRec(envField("colocate", envRec(
					envField("requests", lkal.List{lkal.String("gpu0"), lkal.String("nic0")}),
					envField("relation", lkal.Enum("same")),
					envField("level", lkal.Enum("numa")),
				)))),
			)),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("backoffBaseMs", lkal.Int(500000)),
			envField("refs", envRec(envField("bad", lkal.Ref{"unit.work.nayutar", "u1"}))),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: unitDoc([]lkal.Field{
			envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
			envField("backoffBaseMs", lkal.Int(5000)),
			envField("backoffMaxMs", lkal.Int(1000)),
			envField("refs", envRec(envField("bad", lkal.Ref{"unit.work.nayutar", "u1"}))),
		}, nil)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: envRec(
			envField("meta", envRec(
				envField("group", lkal.String("work.nayutar")),
				envField("kind", lkal.String("workload")),
				envField("name", lkal.String("wl-backoff-inv")),
			)),
			envField("spec", envRec(
				envField("replicas", lkal.Int(1)),
				envField("template", envRec(
					envField("restart", lkal.Enum("always")),
					envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
					envField("backoffBaseMs", lkal.Int(5000)),
					envField("backoffMaxMs", lkal.Int(1000)),
				)),
			)),
		)},
		{ID: nextID(), Op: "toKRM", Tenant: "alpha", Doc: envRec(
			envField("meta", envRec(
				envField("group", lkal.String("work.nayutar")),
				envField("kind", lkal.String("workload")),
				envField("name", lkal.String("wl-backoff-500k")),
			)),
			envField("spec", envRec(
				envField("replicas", lkal.Int(1)),
				envField("template", envRec(
					envField("restart", lkal.Enum("always")),
					envField("containers", envRec(envField("app", envRec(envField("order", lkal.Int(10)), envField("image", lkal.String("busybox:1.36")))))),
					envField("backoffBaseMs", lkal.Int(500000)),
				)),
			)),
		)},
		// KRM resourceClaims and containers[].resources in both modes for Pod and ReplicaSet.
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{
			krmFld("resourceClaims", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("gpu")), krmFld("resourceClaimName", k8smap.KrmString("gpu-claim")))}),
			krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("resourceClaims", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("gpu")), krmFld("resourceClaimName", k8smap.KrmString("gpu-claim")))}),
			krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: rsObj([]k8smap.KrmField{
			krmFld("resourceClaims", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("gpu")), krmFld("resourceClaimName", k8smap.KrmString("gpu-claim")))}),
			krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")}),
		})},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: rsObj([]k8smap.KrmField{
			krmFld("resourceClaims", k8smap.KrmArray{krmObj(krmFld("name", k8smap.KrmString("gpu")), krmFld("resourceClaimName", k8smap.KrmString("gpu-claim")))}),
			krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36")}),
		})},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36", krmFld("resources", krmObj(krmFld("limits", krmObj(krmFld("nvidia.com/gpu", k8smap.KrmString("1")))))))}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: podObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36", krmFld("resources", krmObj(krmFld("limits", krmObj(krmFld("nvidia.com/gpu", k8smap.KrmString("1")))))))}),
		}, nil)},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeStrict, Krm: rsObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36", krmFld("resources", krmObj(krmFld("limits", krmObj(krmFld("nvidia.com/gpu", k8smap.KrmString("1")))))))}),
		})},
		{ID: nextID(), Op: "fromKRM", Mode: k8smap.ModeOracleProject, Krm: rsObj([]k8smap.KrmField{
			krmFld("containers", k8smap.KrmArray{mc("app", "busybox:1.36", krmFld("resources", krmObj(krmFld("limits", krmObj(krmFld("nvidia.com/gpu", k8smap.KrmString("1")))))))}),
		})},
	}
}

func generateK8sMapCases(seed uint64, count int) []k8sMapCase {
	rng := rand.New(rand.NewPCG(seed, seed^0x4b38534d41505f31))
	cases := make([]k8sMapCase, 0, count)
	kinds := genAllKinds()

	pinned := k8sMapPinnedEdgeCases(3*len(kinds) + len(k8sMapRequiredBuckets))

	for i := 0; i < count; i++ {
		if i < len(kinds) {
			cases = append(cases, k8sMapCase{
				ID:     i,
				Op:     "toKRM",
				Tenant: pick(rng, kmTenants),
				Doc:    genValidEnvelope(rng, kinds[i]),
			})
			continue
		}
		if i < 2*len(kinds) {
			cases = append(cases, k8sMapCase{
				ID:   i,
				Op:   "fromKRM",
				Mode: k8smap.ModeStrict,
				Krm:  genIndependentKRM(rng, kinds[i-len(kinds)], k8smap.ModeStrict),
			})
			continue
		}
		if i < 3*len(kinds) {
			cases = append(cases, k8sMapCase{
				ID:   i,
				Op:   "fromKRM",
				Mode: k8smap.ModeOracleProject,
				Krm:  genIndependentKRM(rng, kinds[i-2*len(kinds)], k8smap.ModeOracleProject),
			})
			continue
		}
		if i < 3*len(kinds)+len(k8sMapRequiredBuckets) {
			bucket := k8sMapRequiredBuckets[i-3*len(kinds)]
			cases = append(cases, genK8sMapBucketCase(rng, i, bucket))
			continue
		}
		pIdx := i - (3*len(kinds) + len(k8sMapRequiredBuckets))
		if pIdx < len(pinned) {
			cases = append(cases, pinned[pIdx])
			continue
		}
		bucket := pick(rng, k8sMapRequiredBuckets)
		cases = append(cases, genK8sMapBucketCase(rng, i, bucket))
	}
	return cases
}

func assertValidKrmUTF8(t *testing.T, id int, path string, v k8smap.KrmValue) {
	t.Helper()
	switch val := v.(type) {
	case k8smap.KrmString:
		assertValidUTF8(t, id, path, string(val))
	case k8smap.KrmArray:
		for i, elem := range val {
			assertValidKrmUTF8(t, id, fmt.Sprintf("%s[%d]", path, i), elem)
		}
	case k8smap.KrmObject:
		for _, f := range val.Fields {
			assertValidUTF8(t, id, path+".key", f.Key)
			assertValidKrmUTF8(t, id, path+"."+f.Key, f.Value)
		}
	}
}

func encodeK8sMapCases(t *testing.T, cases []k8sMapCase) [][]byte {
	t.Helper()
	out := make([][]byte, len(cases))
	for i, c := range cases {
		if c.Op == "toKRM" {
			assertValidUTF8(t, c.ID, "tenant", c.Tenant)
			assertValidWireValueUTF8(t, c.ID, "doc", c.Doc)
		} else {
			assertValidKrmUTF8(t, c.ID, "krm", c.Krm)
		}
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatalf("marshal case %d (%s): %v", c.ID, c.Op, err)
		}
		out[i] = data
	}
	return out
}

func k8sMapErrName(err error) (string, error) {
	switch {
	case errors.Is(err, k8smap.ErrSentinelMalformed):
		return "malformed", nil
	case errors.Is(err, k8smap.ErrSentinelUnsupportedKind):
		return "unsupportedKind", nil
	case errors.Is(err, k8smap.ErrSentinelUnsupportedFeature):
		return "unsupportedFeature", nil
	case errors.Is(err, k8smap.ErrSentinelTenantBoundary):
		return "tenantBoundary", nil
	case errors.Is(err, k8smap.ErrSentinelRefTarget):
		return "refTarget", nil
	default:
		return "", fmt.Errorf("unexpected k8smap error %v", err)
	}
}

type k8sMapHooks struct {
	toKRMForgetBaseline                  bool
	toKRMAllowMetaNamespace              bool
	toKRMWrongStopGraceDiv               bool
	toKRMAllowICMP                       bool
	toKRMAllowWorkloadNonAlways          bool
	toKRMAllow33Containers               bool
	toKRMAllowNonStep10Order             bool
	toKRMDropRuntimeClass                bool
	toKRMEmitRuncRuntimeClass            bool
	toKRMIgnoreConflictingSharedVol      bool
	toKRMAllowRefsWithTwoContainers      bool
	fromKRMLeakNamespace                 bool
	fromKRMAllowStrictAnnotations        bool
	fromKRMForgetDroppedFields           bool
	fromKRMAllowNonEmptyPodSel           bool
	fromKRMAllowSCTP                     bool
	fromKRMAllowNamedPort                bool
	fromKRMAllowIPBlockExcept            bool
	fromKRMAllowTwoContainers            bool
	fromKRMAllow33Containers             bool
	fromKRMIgnoreDupContainerNames       bool
	fromKRMAllowDupKey                   bool
	fromKRMForgetDefaultRestart          bool
	fromKRMAllowNonMainContainer         bool
	fromKRMDottedRuntimeClassAsMalformed bool
	fromKRMRejectMultiValueFromInOracle  bool
}

func rewriteEnvelopeContainers(doc lkal.Record, fn func(lkal.Record) lkal.Record) lkal.Record {
	sp, ok := envGetRecord(doc, "spec")
	if !ok {
		return doc
	}
	if cs, ok := envGetRecord(sp, "containers"); ok {
		return envSetField(doc, "spec", envSetField(sp, "containers", fn(cs)))
	}
	if tm, ok := envGetRecord(sp, "template"); ok {
		if cs, ok := envGetRecord(tm, "containers"); ok {
			return envSetField(doc, "spec", envSetField(sp, "template", envSetField(tm, "containers", fn(cs))))
		}
	}
	return doc
}

func rewriteKrmPodSpec(obj k8smap.KrmObject, fn func(k8smap.KrmObject) k8smap.KrmObject) k8smap.KrmObject {
	kVal, ok := obj.Get("kind")
	if !ok {
		return obj
	}
	kind, ok := kVal.(k8smap.KrmString)
	if !ok {
		return obj
	}
	spVal, ok := obj.Get("spec")
	if !ok {
		return obj
	}
	spObj, ok := spVal.(k8smap.KrmObject)
	if !ok {
		return obj
	}
	switch string(kind) {
	case "Pod":
		return krmSetField(obj, "spec", fn(spObj))
	case "ReplicaSet":
		tmVal, ok := spObj.Get("template")
		if !ok {
			return obj
		}
		tmObj, ok := tmVal.(k8smap.KrmObject)
		if !ok {
			return obj
		}
		pspVal, ok := tmObj.Get("spec")
		if !ok {
			return obj
		}
		pspObj, ok := pspVal.(k8smap.KrmObject)
		if !ok {
			return obj
		}
		return krmSetField(obj, "spec", krmSetField(spObj, "template", krmSetField(tmObj, "spec", fn(pspObj))))
	default:
		return obj
	}
}

func dedupKrmObject(o k8smap.KrmObject) k8smap.KrmObject {
	seen := map[string]bool{}
	out := make([]k8smap.KrmField, 0, len(o.Fields))
	for _, f := range o.Fields {
		if seen[f.Key] {
			continue
		}
		seen[f.Key] = true
		v := f.Value
		if sub, ok := v.(k8smap.KrmObject); ok {
			v = dedupKrmObject(sub)
		}
		out = append(out, krmFld(f.Key, v))
	}
	return k8smap.KrmObject{Fields: out}
}

func runK8sMapCase(tc k8sMapCase, hooks k8sMapHooks) (k8sMapResult, error) {
	res := k8sMapResult{ID: tc.ID, Op: tc.Op}

	switch tc.Op {
	case "toKRM":
		doc := tc.Doc
		if hooks.toKRMAllowMetaNamespace {
			if meta, ok := envGetRecord(doc, "meta"); ok {
				if _, has := envGetField(meta, "namespace"); has {
					doc = envSetField(doc, "meta", envDropField(meta, "namespace"))
				}
			}
		}
		if hooks.toKRMAllowICMP {
			if sp, ok := envGetRecord(doc, "spec"); ok {
				if rules, ok := envGetRecord(sp, "rules"); ok {
					changed := false
					cr := envCloneRecord(rules)
					for i, rf := range cr.Fields {
						if rr, ok := rf.Value.(lkal.Record); ok {
							if pv, ok := envGetField(rr, "protocol"); ok && pv == lkal.Enum("icmp") {
								cr.Fields[i].Value = envSetField(rr, "protocol", lkal.Enum("any"))
								changed = true
							}
						}
					}
					if changed {
						doc = envSetField(doc, "spec", envSetField(sp, "rules", cr))
					}
				}
			}
		}
		if hooks.toKRMAllowWorkloadNonAlways {
			if meta, ok := envGetRecord(doc, "meta"); ok {
				if kv, ok := envGetField(meta, "kind"); ok && kv == lkal.String("workload") {
					if sp, ok := envGetRecord(doc, "spec"); ok {
						if tm, ok := envGetRecord(sp, "template"); ok {
							if rv, hasR := envGetField(tm, "restart"); !hasR || rv != lkal.Enum("always") {
								doc = envSetField(doc, "spec", envSetField(sp, "template", envSetField(tm, "restart", lkal.Enum("always"))))
							}
						}
					}
				}
			}
		}
		if hooks.toKRMAllow33Containers {
			doc = rewriteEnvelopeContainers(doc, func(cs lkal.Record) lkal.Record {
				if len(cs.Fields) <= 32 {
					return cs
				}
				es, err := orderedset.Entries(cs)
				if err != nil || len(es) <= 32 {
					return cs
				}
				fields := make([]lkal.Field, 32)
				for i := range 32 {
					fields[i] = envField(es[i].Key, envSetField(es[i].Value, "order", lkal.Int(es[i].Order)))
				}
				return lkal.Record{Fields: fields}
			})
		}
		if hooks.toKRMAllowNonStep10Order {
			doc = rewriteEnvelopeContainers(doc, func(cs lkal.Record) lkal.Record {
				es, err := orderedset.Entries(cs)
				if err != nil {
					return cs
				}
				needsFix := false
				for i, e := range es {
					if e.Order != orderedset.Step*int64(i+1) {
						needsFix = true
						break
					}
				}
				if !needsFix {
					return cs
				}
				fields := make([]lkal.Field, len(es))
				for i, e := range es {
					fields[i] = envField(e.Key, envSetField(e.Value, "order", lkal.Int(orderedset.Step*int64(i+1))))
				}
				return lkal.Record{Fields: fields}
			})
		}
		if hooks.toKRMIgnoreConflictingSharedVol {
			doc = rewriteEnvelopeContainers(doc, func(cs lkal.Record) lkal.Record {
				es, err := orderedset.Entries(cs)
				if err != nil {
					return cs
				}
				firstSrc := map[string]string{}
				changed := false
				fields := make([]lkal.Field, len(es))
				for i, e := range es {
					cRec := envCloneRecord(e.Value)
					if mRec, ok := envGetRecord(cRec, "mounts"); ok {
						mClone := envCloneRecord(mRec)
						for j, mf := range mClone.Fields {
							mr, ok := mf.Value.(lkal.Record)
							if !ok {
								continue
							}
							sv, ok := envGetField(mr, "source")
							if !ok {
								continue
							}
							src, ok := sv.(lkal.String)
							if !ok {
								continue
							}
							if prev, exists := firstSrc[mf.Key]; exists {
								if prev != string(src) {
									mClone.Fields[j].Value = envSetField(mr, "source", lkal.String(prev))
									changed = true
								}
							} else {
								firstSrc[mf.Key] = string(src)
							}
						}
						cRec = envSetField(cRec, "mounts", mClone)
					}
					fields[i] = envField(e.Key, cRec)
				}
				if !changed {
					return cs
				}
				return lkal.Record{Fields: fields}
			})
		}
		if hooks.toKRMAllowRefsWithTwoContainers {
			if sp, ok := envGetRecord(doc, "spec"); ok {
				if refRec, hasRefs := envGetRecord(sp, "refs"); hasRefs && len(refRec.Fields) > 0 {
					cCount := 0
					if cs, ok := envGetRecord(sp, "containers"); ok {
						cCount = len(cs.Fields)
					} else if tm, ok := envGetRecord(sp, "template"); ok {
						if cs, ok := envGetRecord(tm, "containers"); ok {
							cCount = len(cs.Fields)
						}
					}
					if cCount > 1 {
						doc = envSetField(doc, "spec", envDropField(sp, "refs"))
					}
				}
			}
		}
		out, err := k8smap.ToKRM(tc.Tenant, doc)
		if err != nil {
			errName, mapErr := k8sMapErrName(err)
			if mapErr != nil {
				return k8sMapResult{}, mapErr
			}
			res.Err = errName
			return res, nil
		}
		if hooks.toKRMForgetBaseline {
			out.Baseline = nil
		}
		if hooks.toKRMDropRuntimeClass {
			out.Primary = rewriteKrmPodSpec(out.Primary, func(psp k8smap.KrmObject) k8smap.KrmObject {
				return krmDropField(psp, "runtimeClassName")
			})
		}
		if hooks.toKRMEmitRuncRuntimeClass {
			out.Primary = rewriteKrmPodSpec(out.Primary, func(psp k8smap.KrmObject) k8smap.KrmObject {
				if _, has := psp.Get("runtimeClassName"); !has {
					return krmSetField(psp, "runtimeClassName", k8smap.KrmString("runc"))
				}
				return psp
			})
		}
		if hooks.toKRMWrongStopGraceDiv {
			if sp, ok := out.Primary.Get("spec"); ok {
				if spObj, ok := sp.(k8smap.KrmObject); ok {
					if g, ok := spObj.Get("terminationGracePeriodSeconds"); ok {
						if gi, ok := g.(k8smap.KrmInt); ok {
							out.Primary = krmSetField(out.Primary, "spec", krmSetField(spObj, "terminationGracePeriodSeconds", k8smap.KrmInt(int64(gi)*1000+1)))
						}
					} else if tm, ok := spObj.Get("template"); ok {
						if tmObj, ok := tm.(k8smap.KrmObject); ok {
							if psp, ok := tmObj.Get("spec"); ok {
								if pspObj, ok := psp.(k8smap.KrmObject); ok {
									if g, ok := pspObj.Get("terminationGracePeriodSeconds"); ok {
										if gi, ok := g.(k8smap.KrmInt); ok {
											newPsp := krmSetField(pspObj, "terminationGracePeriodSeconds", k8smap.KrmInt(int64(gi)*1000+1))
											out.Primary = krmSetField(out.Primary, "spec", krmSetField(spObj, "template", krmSetField(tmObj, "spec", newPsp)))
										}
									}
								}
							}
						}
					}
				}
			}
		}
		res.OK = true
		res.Primary = out.Primary
		res.Baseline = out.Baseline
		return res, nil

	case "fromKRM":
		krm := tc.Krm
		mode := tc.Mode
		if hooks.fromKRMAllowDupKey && !k8smap.KrmUnique(krm) {
			krm = dedupKrmObject(krm)
		}
		if hooks.fromKRMAllowStrictAnnotations && mode == k8smap.ModeStrict {
			if m, ok := krm.Get("metadata"); ok {
				if mo, ok := m.(k8smap.KrmObject); ok {
					if _, has := mo.Get("annotations"); has {
						mode = k8smap.ModeOracleProject
					}
				}
			}
		}
		if hooks.fromKRMAllowNonMainContainer && mode == k8smap.ModeStrict {
			if sp, ok := krm.Get("spec"); ok {
				if spObj, ok := sp.(k8smap.KrmObject); ok {
					if cs, ok := spObj.Get("containers"); ok {
						if arr, ok := cs.(k8smap.KrmArray); ok && len(arr) == 1 {
							if c0, ok := arr[0].(k8smap.KrmObject); ok {
								if n, ok := c0.Get("name"); ok && n != k8smap.KrmString("main") {
									arr2 := k8smap.KrmArray{krmSetField(c0, "name", k8smap.KrmString("main"))}
									krm = krmSetField(krm, "spec", krmSetField(spObj, "containers", arr2))
								}
							}
						}
					}
				}
			}
		}
		if hooks.fromKRMAllowNonEmptyPodSel {
			if sp, ok := krm.Get("spec"); ok {
				if spObj, ok := sp.(k8smap.KrmObject); ok {
					if ps, ok := spObj.Get("podSelector"); ok {
						if psObj, ok := ps.(k8smap.KrmObject); ok && len(psObj.Fields) > 0 {
							krm = krmSetField(krm, "spec", krmSetField(spObj, "podSelector", krmObj()))
						}
					}
				}
			}
		}
		if hooks.fromKRMAllowTwoContainers {
			if sp, ok := krm.Get("spec"); ok {
				if spObj, ok := sp.(k8smap.KrmObject); ok {
					if cs, ok := spObj.Get("containers"); ok {
						if arr, ok := cs.(k8smap.KrmArray); ok && len(arr) > 1 {
							krm = krmSetField(krm, "spec", krmSetField(spObj, "containers", k8smap.KrmArray{arr[0]}))
						}
					}
				}
			}
		}
		if hooks.fromKRMAllow33Containers {
			krm = rewriteKrmPodSpec(krm, func(psp k8smap.KrmObject) k8smap.KrmObject {
				if cs, ok := psp.Get("containers"); ok {
					if arr, ok := cs.(k8smap.KrmArray); ok && len(arr) > 32 {
						return krmSetField(psp, "containers", slices.Clone(arr[:32]))
					}
				}
				return psp
			})
		}
		if hooks.fromKRMIgnoreDupContainerNames {
			krm = rewriteKrmPodSpec(krm, func(psp k8smap.KrmObject) k8smap.KrmObject {
				cs, ok := psp.Get("containers")
				if !ok {
					return psp
				}
				arr, ok := cs.(k8smap.KrmArray)
				if !ok {
					return psp
				}
				seen := map[string]bool{}
				changed := false
				out := make(k8smap.KrmArray, len(arr))
				for i, elem := range arr {
					out[i] = elem
					co, ok := elem.(k8smap.KrmObject)
					if !ok {
						continue
					}
					nv, ok := co.Get("name")
					if !ok {
						continue
					}
					ns, ok := nv.(k8smap.KrmString)
					if !ok {
						continue
					}
					name := string(ns)
					if seen[name] {
						newName := fmt.Sprintf("%s-dup-%d", name, i)
						out[i] = krmSetField(co, "name", k8smap.KrmString(newName))
						seen[newName] = true
						changed = true
					} else {
						seen[name] = true
					}
				}
				if !changed {
					return psp
				}
				return krmSetField(psp, "containers", out)
			})
		}
		if hooks.fromKRMAllowSCTP || hooks.fromKRMAllowNamedPort || hooks.fromKRMAllowIPBlockExcept {
			krm = sabotageNetpolKRM(krm, hooks)
		}
		if hooks.fromKRMDottedRuntimeClassAsMalformed {
			krm = rewriteKrmPodSpec(krm, func(psp k8smap.KrmObject) k8smap.KrmObject {
				if rc, ok := psp.Get("runtimeClassName"); ok {
					if rcs, ok := rc.(k8smap.KrmString); ok && strings.Contains(string(rcs), ".") {
						return krmSetField(psp, "runtimeClassName", k8smap.KrmString("Bad_RC!"))
					}
				}
				return psp
			})
		}
		out, err := k8smap.FromKRM(mode, krm)
		if err != nil {
			errName, mapErr := k8sMapErrName(err)
			if mapErr != nil {
				return k8sMapResult{}, mapErr
			}
			res.Err = errName
			return res, nil
		}
		if hooks.fromKRMRejectMultiValueFromInOracle && mode == k8smap.ModeOracleProject {
			if psp, ok := krmPodSpec(krm); ok {
				if cv, ok := psp.Get("containers"); ok {
					if cArr, ok := cv.(k8smap.KrmArray); ok && len(cArr) >= 2 {
						for _, elem := range cArr {
							co, ok := elem.(k8smap.KrmObject)
							if !ok {
								continue
							}
							ev, ok := co.Get("env")
							if !ok {
								continue
							}
							ea, ok := ev.(k8smap.KrmArray)
							if !ok {
								continue
							}
							for _, ee := range ea {
								if eo, ok := ee.(k8smap.KrmObject); ok {
									if _, has := eo.Get("valueFrom"); has {
										res.Err = "unsupportedFeature"
										return res, nil
									}
								}
							}
						}
					}
				}
			}
		}
		if hooks.fromKRMLeakNamespace {
			if meta, ok := envGetRecord(out.Doc, "meta"); ok {
				out.Doc = envSetField(out.Doc, "meta", envSetField(meta, "namespace", lkal.String(out.Tenant)))
			}
		}
		if hooks.fromKRMForgetDroppedFields {
			out.DroppedFields = nil
		}
		if hooks.fromKRMForgetDefaultRestart {
			if sp, ok := envGetRecord(out.Doc, "spec"); ok {
				if tm, ok := envGetRecord(sp, "template"); ok {
					out.Doc = envSetField(out.Doc, "spec", envSetField(sp, "template", envDropField(tm, "restart")))
				}
			}
		}
		res.OK = true
		res.Tenant = out.Tenant
		res.Doc = out.Doc
		res.DroppedFields = out.DroppedFields
		return res, nil

	default:
		return k8sMapResult{}, fmt.Errorf("unknown k8smap op %q", tc.Op)
	}
}

func sabotageNetpolKRM(krm k8smap.KrmObject, hooks k8sMapHooks) k8smap.KrmObject {
	sp, ok := krm.Get("spec")
	if !ok {
		return krm
	}
	spObj, ok := sp.(k8smap.KrmObject)
	if !ok {
		return krm
	}
	spClone := k8smap.CloneKrmObject(spObj)
	for _, dirKey := range []string{"ingress", "egress"} {
		rulesVal, ok := spClone.Get(dirKey)
		if !ok {
			continue
		}
		rulesArr, ok := rulesVal.(k8smap.KrmArray)
		if !ok {
			continue
		}
		peerKey := "from"
		if dirKey == "egress" {
			peerKey = "to"
		}
		for i, rv := range rulesArr {
			rObj, ok := rv.(k8smap.KrmObject)
			if !ok {
				continue
			}
			if hooks.fromKRMAllowIPBlockExcept {
				if pv, ok := rObj.Get(peerKey); ok {
					if pa, ok := pv.(k8smap.KrmArray); ok && len(pa) == 1 {
						if po, ok := pa[0].(k8smap.KrmObject); ok {
							if ip, ok := po.Get("ipBlock"); ok {
								if ipObj, ok := ip.(k8smap.KrmObject); ok {
									if _, has := ipObj.Get("except"); has {
										pa[0] = krmSetField(po, "ipBlock", krmDropField(ipObj, "except"))
										rObj = krmSetField(rObj, peerKey, pa)
									}
								}
							}
						}
					}
				}
			}
			if hooks.fromKRMAllowSCTP || hooks.fromKRMAllowNamedPort {
				if pv, ok := rObj.Get("ports"); ok {
					if pa, ok := pv.(k8smap.KrmArray); ok && len(pa) == 1 {
						if po, ok := pa[0].(k8smap.KrmObject); ok {
							if hooks.fromKRMAllowSCTP {
								if pr, ok := po.Get("protocol"); ok && pr == k8smap.KrmString("SCTP") {
									po = krmSetField(po, "protocol", k8smap.KrmString("TCP"))
								}
							}
							if hooks.fromKRMAllowNamedPort {
								if pt, ok := po.Get("port"); ok {
									if _, isStr := pt.(k8smap.KrmString); isStr {
										po = krmSetField(po, "port", k8smap.KrmInt(80))
									}
								}
							}
							pa[0] = po
							rObj = krmSetField(rObj, "ports", pa)
						}
					}
				}
			}
			rulesArr[i] = rObj
		}
		spClone = krmSetField(spClone, dirKey, rulesArr)
	}
	return krmSetField(krm, "spec", spClone)
}

func decodeWireKrmValue(raw json.RawMessage) (k8smap.KrmValue, error) {
	var obj map[string]json.RawMessage
	if err := decodeStrictJSON(raw, &obj); err != nil {
		return nil, err
	}
	if len(obj) != 1 {
		return nil, fmt.Errorf("krm value must have exactly 1 tag key, got %d: %s", len(obj), raw)
	}
	for tag, val := range obj {
		switch tag {
		case "null":
			var b bool
			if err := decodeStrictJSON(val, &b); err != nil {
				return nil, err
			}
			if !b {
				return nil, fmt.Errorf("null tag must be true: %s", raw)
			}
			return k8smap.KrmNull{}, nil
		case "b":
			var b bool
			if err := decodeStrictJSON(val, &b); err != nil {
				return nil, err
			}
			return k8smap.KrmBool(b), nil
		case "i":
			n, err := decodeWireIntStr(val)
			if err != nil {
				return nil, err
			}
			return k8smap.KrmInt(n), nil
		case "s":
			s, err := decodeString(val)
			if err != nil {
				return nil, err
			}
			return k8smap.KrmString(s), nil
		case "a":
			var arr []json.RawMessage
			if err := decodeStrictJSON(val, &arr); err != nil {
				return nil, err
			}
			items := make(k8smap.KrmArray, len(arr))
			for i, elem := range arr {
				v, err := decodeWireKrmValue(elem)
				if err != nil {
					return nil, fmt.Errorf("a[%d]: %w", i, err)
				}
				items[i] = v
			}
			return items, nil
		case "o":
			var pairs []json.RawMessage
			if err := decodeStrictJSON(val, &pairs); err != nil {
				return nil, err
			}
			fields := make([]k8smap.KrmField, len(pairs))
			for i, pairRaw := range pairs {
				var pair []json.RawMessage
				if err := decodeStrictJSON(pairRaw, &pair); err != nil {
					return nil, fmt.Errorf("o[%d]: %w", i, err)
				}
				if len(pair) != 2 {
					return nil, fmt.Errorf("o[%d]: expected 2 elements, got %d", i, len(pair))
				}
				k, err := decodeString(pair[0])
				if err != nil {
					return nil, fmt.Errorf("o[%d][0]: %w", i, err)
				}
				v, err := decodeWireKrmValue(pair[1])
				if err != nil {
					return nil, fmt.Errorf("o[%d][1]: %w", i, err)
				}
				fields[i] = krmFld(k, v)
			}
			return k8smap.KrmObject{Fields: fields}, nil
		default:
			return nil, fmt.Errorf("unknown krm tag %q", tag)
		}
	}
	return nil, errors.New("unreachable")
}

func decodeWireKrmObject(raw json.RawMessage) (k8smap.KrmObject, error) {
	v, err := decodeWireKrmValue(raw)
	if err != nil {
		return k8smap.KrmObject{}, err
	}
	obj, ok := v.(k8smap.KrmObject)
	if !ok {
		return k8smap.KrmObject{}, fmt.Errorf("expected krm object, got %T", v)
	}
	return obj, nil
}

func decodeK8sMapResult(op string, line []byte) (k8sMapResult, error) {
	trimmed := bytes.TrimSpace(line)
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var rawTop json.RawMessage
	if err := dec.Decode(&rawTop); err != nil {
		return k8sMapResult{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return k8sMapResult{}, fmt.Errorf("unexpected trailing data in result line: %v", err)
	}
	var top map[string]json.RawMessage
	if err := decodeStrictJSON(rawTop, &top); err != nil {
		return k8sMapResult{}, err
	}
	rawID, hasID := top["id"]
	rawOK, hasOK := top["ok"]
	if !hasID || !hasOK {
		return k8sMapResult{}, fmt.Errorf("result missing id or ok: %s", rawTop)
	}
	id, err := decodeNonNegInt(rawID)
	if err != nil {
		return k8sMapResult{}, fmt.Errorf("id: %w", err)
	}
	var ok bool
	if err := decodeStrictJSON(rawOK, &ok); err != nil {
		return k8sMapResult{}, fmt.Errorf("ok: %w", err)
	}
	if !ok {
		rawErr, hasErr := top["err"]
		if len(top) != 3 || !hasErr {
			return k8sMapResult{}, fmt.Errorf("ok=false must have exact keys id, ok, err: %s", rawTop)
		}
		errName, err := decodeString(rawErr)
		if err != nil {
			return k8sMapResult{}, fmt.Errorf("err: %w", err)
		}
		if !slices.Contains(k8sMapErrClasses, errName) {
			return k8sMapResult{}, fmt.Errorf("unknown error class %q", errName)
		}
		return k8sMapResult{ID: id, Op: op, OK: false, Err: errName}, nil
	}

	res := k8sMapResult{ID: id, Op: op, OK: true}
	switch op {
	case "toKRM":
		rawPrimary, hasPrimary := top["primary"]
		rawBase, hasBase := top["baseline"]
		if len(top) != 4 || !hasPrimary || !hasBase {
			return k8sMapResult{}, fmt.Errorf("toKRM ok=true must have exact keys id, ok, primary, baseline: %s", rawTop)
		}
		primary, err := decodeWireKrmObject(rawPrimary)
		if err != nil {
			return k8sMapResult{}, fmt.Errorf("primary: %w", err)
		}
		res.Primary = primary
		if string(bytes.TrimSpace(rawBase)) != "null" {
			base, err := decodeWireKrmObject(rawBase)
			if err != nil {
				return k8sMapResult{}, fmt.Errorf("baseline: %w", err)
			}
			res.Baseline = &base
		}
	case "fromKRM":
		rawTenant, hasTenant := top["tenant"]
		rawDoc, hasDoc := top["doc"]
		rawDrop, hasDrop := top["droppedFields"]
		if len(top) != 5 || !hasTenant || !hasDoc || !hasDrop {
			return k8sMapResult{}, fmt.Errorf("fromKRM ok=true must have exact keys id, ok, tenant, doc, droppedFields: %s", rawTop)
		}
		tenant, err := decodeString(rawTenant)
		if err != nil {
			return k8sMapResult{}, fmt.Errorf("tenant: %w", err)
		}
		doc, err := decodeWireRecord(rawDoc)
		if err != nil {
			return k8sMapResult{}, fmt.Errorf("doc: %w", err)
		}
		dropped, err := decodeStringSlice(rawDrop)
		if err != nil {
			return k8sMapResult{}, fmt.Errorf("droppedFields: %w", err)
		}
		res.Tenant = tenant
		res.Doc = doc
		res.DroppedFields = dropped
	default:
		return k8sMapResult{}, fmt.Errorf("unknown op %q", op)
	}
	return res, nil
}

func formatWireKrm(o k8smap.KrmObject) string {
	b, err := json.Marshal(wireKrmValue{o})
	if err != nil {
		return fmt.Sprintf("<marshal error: %v>", err)
	}
	return string(b)
}

func compareK8sMapResult(want, got k8sMapResult) string {
	switch {
	case want.ID != got.ID:
		return fmt.Sprintf("id mismatch: lean=%d go=%d", want.ID, got.ID)
	case want.Op != got.Op:
		return fmt.Sprintf("op mismatch: lean=%q go=%q", want.Op, got.Op)
	case want.OK != got.OK:
		return fmt.Sprintf("ok mismatch: lean=%v (err=%q) go=%v (err=%q)", want.OK, want.Err, got.OK, got.Err)
	case want.Err != got.Err:
		return fmt.Sprintf("err mismatch: lean=%q go=%q", want.Err, got.Err)
	}
	if !want.OK {
		return ""
	}
	switch want.Op {
	case "toKRM":
		if !k8smap.KrmEqual(want.Primary, got.Primary) {
			return fmt.Sprintf("primary mismatch:\nlean: %s\ngo:   %s", formatWireKrm(want.Primary), formatWireKrm(got.Primary))
		}
		if (want.Baseline == nil) != (got.Baseline == nil) {
			return fmt.Sprintf("baseline presence mismatch: lean=%v go=%v", want.Baseline != nil, got.Baseline != nil)
		}
		if want.Baseline != nil && !k8smap.KrmEqual(*want.Baseline, *got.Baseline) {
			return fmt.Sprintf("baseline mismatch:\nlean: %s\ngo:   %s", formatWireKrm(*want.Baseline), formatWireKrm(*got.Baseline))
		}
	case "fromKRM":
		if want.Tenant != got.Tenant {
			return fmt.Sprintf("tenant mismatch: lean=%q go=%q", want.Tenant, got.Tenant)
		}
		if !lkal.Equal(want.Doc, got.Doc) {
			return fmt.Sprintf("doc mismatch:\nlean: %s\ngo:   %s", formatWireDoc(want.Doc), formatWireDoc(got.Doc))
		}
		if !slices.Equal(want.DroppedFields, got.DroppedFields) {
			return fmt.Sprintf("droppedFields mismatch: lean=%v go=%v", want.DroppedFields, got.DroppedFields)
		}
	}
	return ""
}

func leanK8sMapResults(t *testing.T, cases []k8sMapCase) ([][]byte, [][]byte, []k8sMapResult) {
	t.Helper()
	encoded := encodeK8sMapCases(t, cases)
	lines, err := RunModel("k8smap", encoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != len(cases) {
		t.Fatalf("RunModel returned %d lines, want %d", len(lines), len(cases))
	}
	results := make([]k8sMapResult, len(lines))
	for i, line := range lines {
		res, err := decodeK8sMapResult(cases[i].Op, line)
		if err != nil {
			t.Fatalf("id=%d (%s) decode error: %v\ncase: %s\nlean: %s", cases[i].ID, cases[i].Op, err, encoded[i], line)
		}
		results[i] = res
	}
	return encoded, lines, results
}

func k8sMapBucketKey(tc k8sMapCase, res k8sMapResult) string {
	prefix := tc.Op
	if tc.Op == "fromKRM" {
		prefix = "fromKRM-" + tc.Mode.String()
	}
	if res.OK {
		return prefix + "/ok"
	}
	return prefix + "/" + res.Err
}

func formatK8sMapBuckets(buckets map[string]int) string {
	parts := make([]string, 0, len(k8sMapRequiredBuckets))
	for _, b := range k8sMapRequiredBuckets {
		parts = append(parts, fmt.Sprintf("%s=%d", b, buckets[b]))
	}
	return strings.Join(parts, " ")
}

func TestK8sMapMatchesLeanModel(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateK8sMapCases(cfg.Seed, cfg.Cases)
	encoded, leanLines, leanResults := leanK8sMapResults(t, cases)

	repro := fmt.Sprintf("NAYUTAR_DRT_SEED=%d NAYUTAR_DRT_CASES=%d go test -tags drt -run '^TestK8sMapMatchesLeanModel$' ./core/drt/...", cfg.Seed, cfg.Cases)
	buckets := map[string]int{}
	for i, tc := range cases {
		goRes, err := runK8sMapCase(tc, k8sMapHooks{})
		if err != nil {
			t.Fatalf("seed=%d id=%d (%s) go error: %v\ncase: %s\nlean: %s\nreproduce: %s",
				cfg.Seed, tc.ID, tc.Op, err, encoded[i], leanLines[i], repro)
		}
		if diff := compareK8sMapResult(leanResults[i], goRes); diff != "" {
			t.Fatalf("seed=%d id=%d (%s) mismatch (%s)\ncase: %s\nlean: %s\nreproduce: %s",
				cfg.Seed, tc.ID, tc.Op, diff, encoded[i], leanLines[i], repro)
		}
		buckets[k8sMapBucketKey(tc, goRes)]++
	}
	t.Logf("compared %d cases (seed=%d): %s", len(cases), cfg.Seed, formatK8sMapBuckets(buckets))

	if cfg.Cases >= 100 {
		var missing []string
		for _, b := range k8sMapRequiredBuckets {
			if buckets[b] == 0 {
				missing = append(missing, b)
			}
		}
		if len(missing) > 0 {
			t.Fatalf("seed=%d empty outcome buckets: %s", cfg.Seed, strings.Join(missing, ", "))
		}
	}
}

func krmPodSpec(obj k8smap.KrmObject) (k8smap.KrmObject, bool) {
	kVal, ok := obj.Get("kind")
	if !ok {
		return k8smap.KrmObject{}, false
	}
	spVal, ok := obj.Get("spec")
	if !ok {
		return k8smap.KrmObject{}, false
	}
	spObj, ok := spVal.(k8smap.KrmObject)
	if !ok {
		return k8smap.KrmObject{}, false
	}
	if kVal == k8smap.KrmString("Pod") {
		return spObj, true
	}
	if kVal == k8smap.KrmString("ReplicaSet") {
		if tmVal, ok := spObj.Get("template"); ok {
			if tmObj, ok := tmVal.(k8smap.KrmObject); ok {
				if pspVal, ok := tmObj.Get("spec"); ok {
					if pspObj, ok := pspVal.(k8smap.KrmObject); ok {
						return pspObj, true
					}
				}
			}
		}
	}
	return k8smap.KrmObject{}, false
}

func docContainerTemplate(doc lkal.Record) (lkal.Record, lkal.Record, bool, bool) {
	sp, hasSpec := envGetRecord(doc, "spec")
	if !hasSpec {
		return lkal.Record{}, lkal.Record{}, false, false
	}
	if cs, ok := envGetRecord(sp, "containers"); ok {
		return sp, cs, true, true
	}
	if tm, ok := envGetRecord(sp, "template"); ok {
		if cs, ok := envGetRecord(tm, "containers"); ok {
			return tm, cs, true, true
		}
		return tm, lkal.Record{}, true, false
	}
	return lkal.Record{}, lkal.Record{}, false, false
}

func hasSharedHostPathKRM(podSpec k8smap.KrmObject, cArr k8smap.KrmArray) bool {
	if len(cArr) < 2 {
		return false
	}
	volsVal, ok := podSpec.Get("volumes")
	if !ok {
		return false
	}
	volsArr, ok := volsVal.(k8smap.KrmArray)
	if !ok {
		return false
	}
	hostPathVols := map[string]bool{}
	for _, elem := range volsArr {
		vo, ok := elem.(k8smap.KrmObject)
		if !ok {
			continue
		}
		nv, ok := vo.Get("name")
		if !ok {
			continue
		}
		ns, ok := nv.(k8smap.KrmString)
		if !ok {
			continue
		}
		if _, hasHP := vo.Get("hostPath"); hasHP {
			hostPathVols[string(ns)] = true
		}
	}
	if len(hostPathVols) == 0 {
		return false
	}
	mountUsers := map[string]int{}
	for _, elem := range cArr {
		co, ok := elem.(k8smap.KrmObject)
		if !ok {
			continue
		}
		vmv, ok := co.Get("volumeMounts")
		if !ok {
			continue
		}
		vma, ok := vmv.(k8smap.KrmArray)
		if !ok {
			continue
		}
		seenInContainer := map[string]bool{}
		for _, ve := range vma {
			vmo, ok := ve.(k8smap.KrmObject)
			if !ok {
				continue
			}
			nv, ok := vmo.Get("name")
			if !ok {
				continue
			}
			ns, ok := nv.(k8smap.KrmString)
			if !ok {
				continue
			}
			vName := string(ns)
			if hostPathVols[vName] && !seenInContainer[vName] {
				seenInContainer[vName] = true
				mountUsers[vName]++
				if mountUsers[vName] >= 2 {
					return true
				}
			}
		}
	}
	return false
}

func hasMultiContainerRefDropped(cArr k8smap.KrmArray, dropped []string) bool {
	if len(cArr) < 2 || len(dropped) == 0 {
		return false
	}
	for i, elem := range cArr {
		co, ok := elem.(k8smap.KrmObject)
		if !ok {
			continue
		}
		cPrefix := fmt.Sprintf(".containers[%d]", i)
		if _, has := co.Get("envFrom"); has {
			want := cPrefix + ".envFrom"
			for _, df := range dropped {
				if strings.HasSuffix(df, want) {
					return true
				}
			}
		}
		if ev, ok := co.Get("env"); ok {
			if ea, ok := ev.(k8smap.KrmArray); ok {
				for _, ee := range ea {
					eo, ok := ee.(k8smap.KrmObject)
					if !ok {
						continue
					}
					if _, has := eo.Get("valueFrom"); !has {
						continue
					}
					envNV, ok := eo.Get("name")
					if !ok {
						continue
					}
					envNS, ok := envNV.(k8smap.KrmString)
					if !ok {
						continue
					}
					want := cPrefix + ".env." + string(envNS)
					for _, df := range dropped {
						if strings.HasSuffix(df, want) {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

func krmHasDifferingRestartCount(csArr k8smap.KrmArray) bool {
	if len(csArr) < 2 {
		return false
	}
	seenRC := map[int64]bool{}
	hasPresent := false
	hasAbsent := false
	for _, elem := range csArr {
		co, ok := elem.(k8smap.KrmObject)
		if !ok {
			continue
		}
		rv, ok := co.Get("restartCount")
		if !ok {
			hasAbsent = true
			continue
		}
		if ri, ok := rv.(k8smap.KrmInt); ok {
			hasPresent = true
			seenRC[int64(ri)] = true
		}
	}
	return len(seenRC) > 1 || (hasPresent && hasAbsent)
}

func k8sMapCoverageTags(tc k8sMapCase, res k8sMapResult) []string {
	var tags []string
	if tc.Op == "toKRM" {
		sp, hasSpec := envGetRecord(tc.Doc, "spec")
		tmplRec, cRec, hasTmpl, hasC := docContainerTemplate(tc.Doc)
		if res.OK {
			if res.Baseline != nil {
				tags = append(tags, "toKRM/ok-baseline")
			}
			if hasC {
				n := len(cRec.Fields)
				if n >= 2 && n <= 4 {
					tags = append(tags, "valid/toKRM-multi-container")
				}
				if n == 32 {
					tags = append(tags, "valid/toKRM-32-containers")
				}
				seenVol := map[string]string{}
				for _, cf := range cRec.Fields {
					cr, ok := cf.Value.(lkal.Record)
					if !ok {
						continue
					}
					mr, ok := envGetRecord(cr, "mounts")
					if !ok {
						continue
					}
					for _, mf := range mr.Fields {
						mv, ok := mf.Value.(lkal.Record)
						if !ok {
							continue
						}
						sv, ok := envGetField(mv, "source")
						if !ok {
							continue
						}
						src, ok := sv.(lkal.String)
						if !ok {
							continue
						}
						if prev, dup := seenVol[mf.Key]; dup && prev == string(src) {
							tags = append(tags, "valid/toKRM-shared-hostPath")
						}
						seenVol[mf.Key] = string(src)
					}
				}
			}
			if hasTmpl {
				outPodSpec, hasOutPodSpec := krmPodSpec(res.Primary)
				rcVal, hasRC := envGetField(tmplRec, "runtimeClass")
				if !hasRC {
					if hasOutPodSpec {
						if _, emitted := outPodSpec.Get("runtimeClassName"); !emitted {
							tags = append(tags, "valid/runtimeClass-absent")
						}
					}
				} else if rcVal == lkal.String("runc") {
					if hasOutPodSpec {
						if _, emitted := outPodSpec.Get("runtimeClassName"); !emitted {
							tags = append(tags, "valid/runtimeClass-runc")
						}
					}
				} else if rcStr, ok := rcVal.(lkal.String); ok && hasOutPodSpec {
					if emitted, ok := outPodSpec.Get("runtimeClassName"); ok && emitted == k8smap.KrmString(rcStr) {
						tags = append(tags, "valid/toKRM-runtimeClass-custom")
					}
				}
			}
			if st, ok := envGetRecord(tc.Doc, "status"); ok {
				if cs, ok := envGetRecord(st, "containers"); ok && len(cs.Fields) > 0 {
					tags = append(tags, "valid/unit-status-containers")
				}
			}
		} else {
			if hasC && len(cRec.Fields) == 0 && res.Err == "malformed" {
				tags = append(tags, "fail/toKRM-0-containers")
			}
			if hasC && len(cRec.Fields) == 33 && res.Err == "malformed" {
				tags = append(tags, "fail/toKRM-33-containers")
			}
			if hasC && res.Err == "unsupportedFeature" {
				if es, err := orderedset.Entries(cRec); err == nil {
					for i, e := range es {
						if e.Order != orderedset.Step*int64(i+1) {
							tags = append(tags, "fail/non-step10-order")
							break
						}
					}
					seenVol := map[string]string{}
					for _, e := range es {
						if mr, ok := envGetRecord(e.Value, "mounts"); ok {
							for _, mf := range mr.Fields {
								if mv, ok := mf.Value.(lkal.Record); ok {
									if sv, ok := envGetField(mv, "source"); ok {
										if src, ok := sv.(lkal.String); ok {
											if prev, exists := seenVol[mf.Key]; exists && prev != string(src) {
												tags = append(tags, "fail/conflicting-shared-volume")
											} else {
												seenVol[mf.Key] = string(src)
											}
										}
									}
								}
							}
						}
					}
				}
				if hasSpec && len(cRec.Fields) >= 2 {
					if rr, ok := envGetRecord(sp, "refs"); ok && len(rr.Fields) > 0 {
						tags = append(tags, "fail/refs-multi-container-toKRM")
					}
				}
			}
			if st, ok := envGetRecord(tc.Doc, "status"); ok && res.Err == "unsupportedFeature" {
				if cs, ok := envGetRecord(st, "containers"); ok {
					if len(cs.Fields) == 33 {
						tags = append(tags, "fail/toKRM-33-containerStatuses")
					}
					for _, cf := range cs.Fields {
						if cr, ok := cf.Value.(lkal.Record); ok {
							sv, _ := envGetField(cr, "state")
							_, hasLE := envGetField(cr, "lastExitCode")
							if sv == lkal.Enum("exited") && !hasLE {
								tags = append(tags, "fail/exited-without-exitCode")
							}
						}
					}
				}
			}
		}
		return tags
	}

	podSpec, hasPodSpec := krmPodSpec(tc.Krm)
	var cArr k8smap.KrmArray
	hasCArr := false
	if hasPodSpec {
		if cv, ok := podSpec.Get("containers"); ok {
			if arr, ok := cv.(k8smap.KrmArray); ok {
				cArr, hasCArr = arr, true
			}
		}
	}
	if res.OK {
		if len(res.DroppedFields) > 0 {
			tags = append(tags, "fromKRM-oracleProject/ok-dropped")
		}
		if hasCArr {
			if len(cArr) >= 2 && len(cArr) <= 4 {
				tags = append(tags, "valid/fromKRM-multi-container")
			}
			if len(cArr) == 32 {
				tags = append(tags, "valid/fromKRM-32-containers")
			}
			if hasSharedHostPathKRM(podSpec, cArr) {
				tags = append(tags, "valid/fromKRM-shared-hostPath")
			}
		}
		if hasPodSpec {
			if rc, has := podSpec.Get("runtimeClassName"); has {
				if rcStr, ok := rc.(k8smap.KrmString); ok && rcStr != "" && rcStr != "runc" {
					if outTmpl, _, hasOutTmpl, _ := docContainerTemplate(res.Doc); hasOutTmpl {
						if gotRC, ok := envGetField(outTmpl, "runtimeClass"); ok && gotRC == lkal.String(rcStr) {
							tags = append(tags, "valid/fromKRM-runtimeClass-custom")
						}
					}
				}
				if rc == k8smap.KrmString("runc") && tc.Mode == k8smap.ModeOracleProject {
					for _, df := range res.DroppedFields {
						if strings.HasSuffix(df, ".runtimeClassName") {
							tags = append(tags, "fail/explicit-runc-oracle")
							break
						}
					}
				}
				if rcStr, ok := rc.(k8smap.KrmString); ok && strings.Contains(string(rcStr), ".") && tc.Mode == k8smap.ModeOracleProject {
					for _, df := range res.DroppedFields {
						if strings.HasSuffix(df, ".runtimeClassName") {
							tags = append(tags, "fail/dotted-runtimeClass-oracle")
							break
						}
					}
				}
			}
		}
		if tc.Mode == k8smap.ModeOracleProject && hasCArr && hasMultiContainerRefDropped(cArr, res.DroppedFields) {
			tags = append(tags, "fail/refs-multi-container-fromKRM-oracle")
		}
		if tc.Mode == k8smap.ModeOracleProject && hasCArr && len(cArr) >= 2 {
			for i, elem := range cArr {
				co, ok := elem.(k8smap.KrmObject)
				if !ok {
					continue
				}
				cPrefix := fmt.Sprintf(".containers[%d]", i)
				if efv, ok := co.Get("envFrom"); ok {
					if efa, ok := efv.(k8smap.KrmArray); ok {
						hasNoPfx := false
						for _, efElem := range efa {
							if efo, ok := efElem.(k8smap.KrmObject); ok {
								if _, hasPfx := efo.Get("prefix"); !hasPfx {
									hasNoPfx = true
									break
								}
							}
						}
						if hasNoPfx {
							for _, df := range res.DroppedFields {
								if strings.HasSuffix(df, cPrefix+".envFrom") {
									tags = append(tags, "fail/envFrom-no-prefix-multi-oracle")
									break
								}
							}
						}
					}
				}
				if ev, ok := co.Get("env"); ok {
					if ea, ok := ev.(k8smap.KrmArray); ok {
						for _, ee := range ea {
							eo, ok := ee.(k8smap.KrmObject)
							if !ok {
								continue
							}
							vfv, hasVF := eo.Get("valueFrom")
							if !hasVF {
								continue
							}
							vfo, ok := vfv.(k8smap.KrmObject)
							if !ok {
								continue
							}
							envNV, ok := eo.Get("name")
							if !ok {
								continue
							}
							envNS, ok := envNV.(k8smap.KrmString)
							if !ok {
								continue
							}
							want := cPrefix + ".env." + string(envNS)
							droppedEnv := false
							for _, df := range res.DroppedFields {
								if strings.HasSuffix(df, want) {
									droppedEnv = true
									break
								}
							}
							if !droppedEnv {
								continue
							}
							for _, srcKey := range []string{"configMapKeyRef", "secretKeyRef", "fieldRef", "resourceFieldRef"} {
								if _, hasSrc := vfo.Get(srcKey); hasSrc {
									tags = append(tags, "fail/valueFrom-multi-"+srcKey+"-oracle")
								}
							}
						}
					}
				}
			}
		}
		if stVal, ok := tc.Krm.Get("status"); ok {
			if stObj, ok := stVal.(k8smap.KrmObject); ok {
				if csv, ok := stObj.Get("containerStatuses"); ok {
					if csArr, ok := csv.(k8smap.KrmArray); ok {
						if len(csArr) >= 2 {
							tags = append(tags, "valid/pod-multi-containerStatuses")
						}
						if tc.Mode == k8smap.ModeOracleProject && krmHasDifferingRestartCount(csArr) {
							for _, df := range res.DroppedFields {
								if strings.HasPrefix(df, "status.containerStatuses.") && strings.HasSuffix(df, ".restartCount") {
									tags = append(tags, "fail/differing-restartCount-oracle")
									break
								}
							}
						}
					}
				}
			}
		}
	} else {
		if hasCArr && len(cArr) == 0 && res.Err == "malformed" {
			tags = append(tags, "fail/fromKRM-0-containers")
		}
		if hasCArr && len(cArr) == 33 && res.Err == "unsupportedFeature" {
			tags = append(tags, "fail/fromKRM-33-containers")
		}
		if hasCArr && res.Err == "malformed" {
			seen := map[string]bool{}
			for _, elem := range cArr {
				if co, ok := elem.(k8smap.KrmObject); ok {
					if nv, ok := co.Get("name"); ok {
						if ns, ok := nv.(k8smap.KrmString); ok {
							if seen[string(ns)] {
								tags = append(tags, "fail/dup-container-names")
							}
							seen[string(ns)] = true
						}
					}
				}
			}
		}
		if hasPodSpec && res.Err == "malformed" {
			if rc, has := podSpec.Get("runtimeClassName"); has {
				if rcStr, ok := rc.(k8smap.KrmString); ok && slices.Contains(kmInvalidRuntimeClasses, string(rcStr)) {
					tags = append(tags, "fail/invalid-runtimeClass-malformed")
				}
			}
		}
		if hasPodSpec && res.Err == "unsupportedFeature" {
			if _, has := podSpec.Get("initContainers"); has {
				tags = append(tags, "fail/initContainers")
			}
			if _, has := podSpec.Get("ephemeralContainers"); has {
				tags = append(tags, "fail/ephemeralContainers")
			}
			if rc, has := podSpec.Get("runtimeClassName"); has && rc == k8smap.KrmString("runc") && tc.Mode == k8smap.ModeStrict {
				tags = append(tags, "fail/explicit-runc-strict")
			}
			if rc, has := podSpec.Get("runtimeClassName"); has && tc.Mode == k8smap.ModeStrict {
				if rcStr, ok := rc.(k8smap.KrmString); ok && strings.Contains(string(rcStr), ".") {
					tags = append(tags, "fail/dotted-runtimeClass-strict")
				}
			}
			if hasCArr && len(cArr) >= 2 && tc.Mode == k8smap.ModeStrict {
				for _, elem := range cArr {
					co, ok := elem.(k8smap.KrmObject)
					if !ok {
						continue
					}
					if efv, has := co.Get("envFrom"); has {
						tags = append(tags, "fail/refs-multi-container-fromKRM-strict")
						if efa, ok := efv.(k8smap.KrmArray); ok {
							for _, efElem := range efa {
								if efo, ok := efElem.(k8smap.KrmObject); ok {
									if _, hasPfx := efo.Get("prefix"); !hasPfx {
										tags = append(tags, "fail/envFrom-no-prefix-multi-strict")
										break
									}
								}
							}
						}
					}
					if ev, ok := co.Get("env"); ok {
						if ea, ok := ev.(k8smap.KrmArray); ok {
							for _, ee := range ea {
								if eo, ok := ee.(k8smap.KrmObject); ok {
									if vfv, has := eo.Get("valueFrom"); has {
										tags = append(tags, "fail/refs-multi-container-fromKRM-strict")
										if vfo, ok := vfv.(k8smap.KrmObject); ok {
											for _, srcKey := range []string{"configMapKeyRef", "secretKeyRef", "fieldRef", "resourceFieldRef"} {
												if _, hasSrc := vfo.Get(srcKey); hasSrc {
													tags = append(tags, "fail/valueFrom-multi-"+srcKey+"-strict")
												}
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
		if stVal, ok := tc.Krm.Get("status"); ok && res.Err == "unsupportedFeature" {
			if stObj, ok := stVal.(k8smap.KrmObject); ok {
				if csv, ok := stObj.Get("containerStatuses"); ok {
					if csArr, ok := csv.(k8smap.KrmArray); ok {
						if len(csArr) == 33 {
							tags = append(tags, "fail/fromKRM-33-containerStatuses")
						}
						if tc.Mode == k8smap.ModeStrict && krmHasDifferingRestartCount(csArr) {
							tags = append(tags, "fail/differing-restartCount-strict")
						}
					}
				}
			}
		}
	}
	return tags
}

var k8sMapExpectedCoverageTags = []string{
	"toKRM/ok-baseline",
	"fromKRM-oracleProject/ok-dropped",
	"valid/toKRM-multi-container",
	"valid/toKRM-32-containers",
	"valid/fromKRM-multi-container",
	"valid/fromKRM-32-containers",
	"valid/runtimeClass-absent",
	"valid/runtimeClass-runc",
	"valid/toKRM-runtimeClass-custom",
	"valid/fromKRM-runtimeClass-custom",
	"valid/toKRM-shared-hostPath",
	"valid/fromKRM-shared-hostPath",
	"valid/unit-status-containers",
	"valid/pod-multi-containerStatuses",
	"fail/toKRM-0-containers",
	"fail/fromKRM-0-containers",
	"fail/toKRM-33-containers",
	"fail/fromKRM-33-containers",
	"fail/dup-container-names",
	"fail/initContainers",
	"fail/ephemeralContainers",
	"fail/explicit-runc-strict",
	"fail/explicit-runc-oracle",
	"fail/dotted-runtimeClass-strict",
	"fail/dotted-runtimeClass-oracle",
	"fail/invalid-runtimeClass-malformed",
	"fail/non-step10-order",
	"fail/conflicting-shared-volume",
	"fail/refs-multi-container-toKRM",
	"fail/refs-multi-container-fromKRM-strict",
	"fail/refs-multi-container-fromKRM-oracle",
	"fail/envFrom-no-prefix-multi-strict",
	"fail/envFrom-no-prefix-multi-oracle",
	"fail/valueFrom-multi-configMapKeyRef-strict",
	"fail/valueFrom-multi-configMapKeyRef-oracle",
	"fail/valueFrom-multi-secretKeyRef-strict",
	"fail/valueFrom-multi-secretKeyRef-oracle",
	"fail/valueFrom-multi-fieldRef-strict",
	"fail/valueFrom-multi-fieldRef-oracle",
	"fail/valueFrom-multi-resourceFieldRef-strict",
	"fail/valueFrom-multi-resourceFieldRef-oracle",
	"fail/toKRM-33-containerStatuses",
	"fail/fromKRM-33-containerStatuses",
	"fail/differing-restartCount-strict",
	"fail/differing-restartCount-oracle",
	"fail/exited-without-exitCode",
}

func formatK8sMapCoverage(seen map[string]int, keys []string) string {
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, seen[k]))
	}
	return strings.Join(parts, " ")
}

func TestK8sMapCasesReachEveryOutcome(t *testing.T) {
	cases := generateK8sMapCases(1, 1000)
	_, _, results := leanK8sMapResults(t, cases)

	seen := map[string]int{}
	for i, tc := range cases {
		res := results[i]
		seen[k8sMapBucketKey(tc, res)]++
		tags := k8sMapCoverageTags(tc, res)
		for _, tag := range tags {
			seen[tag]++
		}
		if slices.Contains(tags, "valid/toKRM-runtimeClass-custom") {
			inTmpl, _, _, _ := docContainerTemplate(tc.Doc)
			wantRC, _ := envGetField(inTmpl, "runtimeClass")
			rt, err := k8smap.FromKRM(k8smap.ModeStrict, res.Primary)
			if err != nil {
				t.Fatalf("case %d custom runtimeClass round-trip FromKRM failed: %v", tc.ID, err)
			}
			if len(rt.DroppedFields) != 0 || rt.Tenant != tc.Tenant {
				t.Fatalf("case %d custom runtimeClass round-trip mismatch: tenant=%q want=%q dropped=%v", tc.ID, rt.Tenant, tc.Tenant, rt.DroppedFields)
			}
			outTmpl, _, ok, _ := docContainerTemplate(rt.Doc)
			gotRC, hasGotRC := envGetField(outTmpl, "runtimeClass")
			if !ok || !hasGotRC || gotRC != wantRC {
				t.Fatalf("case %d custom runtimeClass round-trip got %v, want %v", tc.ID, gotRC, wantRC)
			}
			seen["valid/runtimeClass-custom-roundtrip"]++
		}
	}

	coverageKeys := append(slices.Clone(k8sMapExpectedCoverageTags), "valid/runtimeClass-custom-roundtrip")
	t.Logf("coverage (1000 cases, seed=1): %s", formatK8sMapCoverage(seen, coverageKeys))

	expected := append(slices.Clone(k8sMapRequiredBuckets), coverageKeys...)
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

func cloneK8sMapResult(r k8sMapResult) k8sMapResult {
	out := k8sMapResult{
		ID:            r.ID,
		Op:            r.Op,
		OK:            r.OK,
		Err:           r.Err,
		Primary:       k8smap.CloneKrmObject(r.Primary),
		Tenant:        r.Tenant,
		Doc:           envCloneRecord(r.Doc),
		DroppedFields: slices.Clone(r.DroppedFields),
	}
	if r.Baseline != nil {
		b := k8smap.CloneKrmObject(*r.Baseline)
		out.Baseline = &b
	}
	return out
}

// mutateEveryKrmLeaf produces one copy of v for every scalar leaf in v with that leaf mutated.
func mutateEveryKrmLeaf(v k8smap.KrmValue) []k8smap.KrmValue {
	switch val := v.(type) {
	case k8smap.KrmNull:
		return []k8smap.KrmValue{k8smap.KrmBool(false)}
	case k8smap.KrmBool:
		return []k8smap.KrmValue{k8smap.KrmBool(!val)}
	case k8smap.KrmInt:
		return []k8smap.KrmValue{k8smap.KrmInt(int64(val) + 1)}
	case k8smap.KrmString:
		return []k8smap.KrmValue{k8smap.KrmString(string(val) + "x")}
	case k8smap.KrmArray:
		var out []k8smap.KrmValue
		for i, elem := range val {
			for _, mElem := range mutateEveryKrmLeaf(elem) {
				cp := make(k8smap.KrmArray, len(val))
				for j := range val {
					if j == i {
						cp[j] = mElem
					} else {
						cp[j] = k8smap.CloneKrm(val[j])
					}
				}
				out = append(out, cp)
			}
		}
		return out
	case k8smap.KrmObject:
		var out []k8smap.KrmValue
		for i, f := range val.Fields {
			for _, mVal := range mutateEveryKrmLeaf(f.Value) {
				cp := k8smap.CloneKrmObject(val)
				cp.Fields[i].Value = mVal
				out = append(out, cp)
			}
		}
		return out
	default:
		return nil
	}
}

// mutateEveryLKALLeaf produces one copy of v for every scalar leaf in v with that leaf mutated.
func mutateEveryLKALLeaf(v lkal.Value) []lkal.Value {
	switch val := v.(type) {
	case lkal.String:
		return []lkal.Value{lkal.String(string(val) + "x")}
	case lkal.Int:
		return []lkal.Value{lkal.Int(int64(val) + 1)}
	case lkal.Bool:
		return []lkal.Value{lkal.Bool(!val)}
	case lkal.Enum:
		return []lkal.Value{lkal.Enum(string(val) + "x")}
	case lkal.Ref:
		cp := slices.Clone(val)
		if len(cp) == 0 {
			cp = lkal.Ref{"x"}
		} else {
			cp[len(cp)-1] += "x"
		}
		return []lkal.Value{cp}
	case lkal.List:
		var out []lkal.Value
		for i, elem := range val {
			for _, mElem := range mutateEveryLKALLeaf(elem) {
				cp := make(lkal.List, len(val))
				copy(cp, val)
				cp[i] = mElem
				out = append(out, cp)
			}
		}
		return out
	case lkal.Record:
		var out []lkal.Value
		for i, f := range val.Fields {
			for _, mVal := range mutateEveryLKALLeaf(f.Value) {
				cp := envCloneRecord(val)
				cp.Fields[i].Value = mVal
				out = append(out, cp)
			}
		}
		return out
	default:
		return nil
	}
}

func assertAllLeafMutationsDetected(t *testing.T, results []k8sMapResult) {
	t.Helper()
	applied := map[string]int{}
	assertDetects := func(kind string, orig k8sMapResult, mutate func(r *k8sMapResult)) {
		t.Helper()
		mut := cloneK8sMapResult(orig)
		mutate(&mut)
		applied[kind]++
		if compareK8sMapResult(orig, mut) == "" {
			t.Fatalf("mutation %q on case %d (%s) was not detected", kind, orig.ID, orig.Op)
		}
	}

	for _, orig := range results {
		assertDetects("id+1", orig, func(r *k8sMapResult) { r.ID++ })
		assertDetects("op-changed", orig, func(r *k8sMapResult) { r.Op += "x" })
		assertDetects("flip-ok", orig, func(r *k8sMapResult) { r.OK = !r.OK })
		if orig.OK {
			assertDetects("err-set", orig, func(r *k8sMapResult) { r.Err = "malformed" })
			switch orig.Op {
			case "toKRM":
				assertDetects("primary-changed", orig, func(r *k8sMapResult) {
					r.Primary = krmSetField(r.Primary, "mutated", k8smap.KrmBool(true))
				})
				for _, mPrimary := range mutateEveryKrmLeaf(orig.Primary) {
					obj := mPrimary.(k8smap.KrmObject)
					assertDetects("primary-leaf", orig, func(r *k8sMapResult) { r.Primary = obj })
				}
				if orig.Baseline == nil {
					assertDetects("baseline-added", orig, func(r *k8sMapResult) {
						b, err := k8smap.DefaultDenyAllPolicy("alpha")
						if err != nil {
							t.Fatal(err)
						}
						r.Baseline = &b
					})
				} else {
					assertDetects("baseline-removed", orig, func(r *k8sMapResult) {
						r.Baseline = nil
					})
					assertDetects("baseline-changed", orig, func(r *k8sMapResult) {
						b := krmSetField(*r.Baseline, "mutated", k8smap.KrmBool(true))
						r.Baseline = &b
					})
					for _, mBase := range mutateEveryKrmLeaf(*orig.Baseline) {
						b := mBase.(k8smap.KrmObject)
						assertDetects("baseline-leaf", orig, func(r *k8sMapResult) { r.Baseline = &b })
					}
				}
			case "fromKRM":
				assertDetects("tenant-changed", orig, func(r *k8sMapResult) { r.Tenant += "x" })
				assertDetects("doc-changed", orig, func(r *k8sMapResult) {
					r.Doc = envSetField(r.Doc, "mutated", lkal.Bool(true))
				})
				for _, mDoc := range mutateEveryLKALLeaf(orig.Doc) {
					rec := mDoc.(lkal.Record)
					assertDetects("doc-leaf", orig, func(r *k8sMapResult) { r.Doc = rec })
				}
				assertDetects("dropped-len", orig, func(r *k8sMapResult) {
					r.DroppedFields = append(r.DroppedFields, "metadata.extra")
				})
				if len(orig.DroppedFields) > 0 {
					assertDetects("dropped-elem", orig, func(r *k8sMapResult) {
						r.DroppedFields[0] += "x"
					})
				}
			}
		} else {
			assertDetects("err-cleared", orig, func(r *k8sMapResult) { r.Err = "" })
			assertDetects("err-changed", orig, func(r *k8sMapResult) { r.Err += "x" })
		}
	}

	for _, kind := range []string{
		"id+1", "op-changed", "flip-ok", "err-set", "err-cleared", "err-changed",
		"primary-changed", "primary-leaf", "baseline-added", "baseline-removed", "baseline-changed", "baseline-leaf",
		"tenant-changed", "doc-changed", "doc-leaf", "dropped-len", "dropped-elem",
	} {
		if applied[kind] == 0 {
			t.Errorf("mutation %q was never applicable across %d cases", kind, len(results))
		}
	}
}

func TestK8sMapComparisonDetectsEveryFieldMutation(t *testing.T) {
	cases := generateK8sMapCases(1, 200)
	_, leanLines, results := leanK8sMapResults(t, cases)

	assertAllLeafMutationsDetected(t, results)

	var firstOKLine []byte
	var firstOKOp string
	for i, line := range leanLines {
		if bytes.Contains(line, []byte(`"ok":true`)) {
			firstOKLine = line
			firstOKOp = cases[i].Op
			break
		}
	}
	if firstOKLine == nil {
		t.Fatal("no ok=true line in sample results")
	}
	var raw map[string]any
	if err := json.Unmarshal(firstOKLine, &raw); err != nil {
		t.Fatal(err)
	}
	raw["extra"] = 1
	withTopExtra, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}

	invalidLines := []struct {
		name string
		op   string
		line string
	}{
		{"unknown top-level field", firstOKOp, string(withTopExtra)},
		{"missing id", "toKRM", `{"ok":false,"err":"malformed"}`},
		{"missing ok", "toKRM", `{"id":0,"err":"malformed"}`},
		{"negative id", "toKRM", `{"id":-1,"ok":false,"err":"malformed"}`},
		{"ok=false unknown err", "toKRM", `{"id":0,"ok":false,"err":"boom"}`},
		{"ok=false missing err", "toKRM", `{"id":0,"ok":false}`},
		{"ok=false extra payload", "toKRM", `{"id":0,"ok":false,"err":"malformed","tenant":"a"}`},
		{"toKRM missing baseline", "toKRM", `{"id":0,"ok":true,"primary":{"o":[]}}`},
		{"toKRM non-object primary", "toKRM", `{"id":0,"ok":true,"primary":{"s":"x"},"baseline":null}`},
		{"toKRM non-object baseline", "toKRM", `{"id":0,"ok":true,"primary":{"o":[]},"baseline":{"s":"x"}}`},
		{"fromKRM missing droppedFields", "fromKRM", `{"id":0,"ok":true,"tenant":"a","doc":{"o":[]}}`},
		{"fromKRM non-record doc", "fromKRM", `{"id":0,"ok":true,"tenant":"a","doc":{"s":"x"},"droppedFields":[]}`},
		{"fromKRM null droppedFields", "fromKRM", `{"id":0,"ok":true,"tenant":"a","doc":{"o":[]},"droppedFields":null}`},
		{"trailing object", "toKRM", `{"id":0,"ok":false,"err":"malformed"}{"id":1,"ok":false,"err":"malformed"}`},
	}
	for _, tc := range invalidLines {
		if _, err := decodeK8sMapResult(tc.op, []byte(tc.line)); err == nil {
			t.Errorf("decodeK8sMapResult(%s) accepted %s: %s", tc.op, tc.name, tc.line)
		}
	}
}

func k8sMapBrokenVariants() []struct {
	name  string
	hooks k8sMapHooks
} {
	return []struct {
		name  string
		hooks k8sMapHooks
	}{
		{"toKRM forget default-deny-all baseline", k8sMapHooks{toKRMForgetBaseline: true}},
		{"toKRM allow meta/namespace", k8sMapHooks{toKRMAllowMetaNamespace: true}},
		{"toKRM wrong stopGraceMs division", k8sMapHooks{toKRMWrongStopGraceDiv: true}},
		{"toKRM allow icmp rule", k8sMapHooks{toKRMAllowICMP: true}},
		{"toKRM allow workload non-always restart", k8sMapHooks{toKRMAllowWorkloadNonAlways: true}},
		{"toKRM allow 33 containers", k8sMapHooks{toKRMAllow33Containers: true}},
		{"toKRM allow non-step-10 container order", k8sMapHooks{toKRMAllowNonStep10Order: true}},
		{"toKRM drop runtimeClass", k8sMapHooks{toKRMDropRuntimeClass: true}},
		{"toKRM emit runtimeClassName runc", k8sMapHooks{toKRMEmitRuncRuntimeClass: true}},
		{"toKRM ignore conflicting shared volume source", k8sMapHooks{toKRMIgnoreConflictingSharedVol: true}},
		{"toKRM allow refs with 2 containers", k8sMapHooks{toKRMAllowRefsWithTwoContainers: true}},
		{"fromKRM leak meta/namespace", k8sMapHooks{fromKRMLeakNamespace: true}},
		{"fromKRM allow annotations in strict mode", k8sMapHooks{fromKRMAllowStrictAnnotations: true}},
		{"fromKRM forget droppedFields", k8sMapHooks{fromKRMForgetDroppedFields: true}},
		{"fromKRM allow non-empty podSelector", k8sMapHooks{fromKRMAllowNonEmptyPodSel: true}},
		{"fromKRM allow SCTP", k8sMapHooks{fromKRMAllowSCTP: true}},
		{"fromKRM allow named port", k8sMapHooks{fromKRMAllowNamedPort: true}},
		{"fromKRM allow ipBlock.except", k8sMapHooks{fromKRMAllowIPBlockExcept: true}},
		{"fromKRM keep only the first container", k8sMapHooks{fromKRMAllowTwoContainers: true}},
		{"fromKRM allow 33 containers", k8sMapHooks{fromKRMAllow33Containers: true}},
		{"fromKRM ignore duplicate container names", k8sMapHooks{fromKRMIgnoreDupContainerNames: true}},
		{"fromKRM allow duplicate KRM key", k8sMapHooks{fromKRMAllowDupKey: true}},
		{"fromKRM forget krmDefaults restart", k8sMapHooks{fromKRMForgetDefaultRestart: true}},
		{"fromKRM rename a single container to main in strict", k8sMapHooks{fromKRMAllowNonMainContainer: true}},
		{"fromKRM classify dotted runtimeClassName as malformed", k8sMapHooks{fromKRMDottedRuntimeClassAsMalformed: true}},
		{"fromKRM reject multi-container valueFrom in oracle mode", k8sMapHooks{fromKRMRejectMultiValueFromInOracle: true}},
	}
}

func TestK8sMapDRTCatchesBrokenImplementations(t *testing.T) {
	cases := generateK8sMapCases(1, 500)
	_, _, leanResults := leanK8sMapResults(t, cases)

	for _, v := range k8sMapBrokenVariants() {
		t.Run(v.name, func(t *testing.T) {
			mismatches := 0
			for i, tc := range cases {
				goRes, err := runK8sMapCase(tc, v.hooks)
				if err != nil {
					t.Fatalf("id=%d (%s): broken implementation failed instead of answering wrongly: %v", tc.ID, tc.Op, err)
				}
				if compareK8sMapResult(leanResults[i], goRes) != "" {
					mismatches++
				}
			}
			if mismatches == 0 {
				t.Fatalf("broken implementation %q had 0 mismatches against the Lean model", v.name)
			}
			t.Logf("%d of %d cases differ", mismatches, len(cases))
		})
	}
}

func TestGenerateK8sMapCasesIsDeterministic(t *testing.T) {
	a := bytes.Join(encodeK8sMapCases(t, generateK8sMapCases(1, 100)), []byte("\n"))
	b := bytes.Join(encodeK8sMapCases(t, generateK8sMapCases(1, 100)), []byte("\n"))
	c := bytes.Join(encodeK8sMapCases(t, generateK8sMapCases(2, 100)), []byte("\n"))

	if !bytes.Equal(a, b) {
		t.Fatal("same seed produced different encoded cases")
	}
	if bytes.Equal(a, c) {
		t.Fatal("different seeds produced identical encoded cases")
	}
}

func TestK8sMapWireCodecAndHooksLocal(t *testing.T) {
	cases := generateK8sMapCases(1, 600)
	baseResults := make([]k8sMapResult, len(cases))
	seen := map[string]int{}
	for i, tc := range cases {
		res, err := runK8sMapCase(tc, k8sMapHooks{})
		if err != nil {
			t.Fatalf("case %d (%s): %v", tc.ID, tc.Op, err)
		}
		baseResults[i] = res
		seen[k8sMapBucketKey(tc, res)]++
		for _, tag := range k8sMapCoverageTags(tc, res) {
			seen[tag]++
		}
		if res.OK && tc.Op == "toKRM" {
			raw, err := json.Marshal(wireKrmValue{res.Primary})
			if err != nil {
				t.Fatalf("case %d marshal primary: %v", tc.ID, err)
			}
			dec, err := decodeWireKrmObject(raw)
			if err != nil {
				t.Fatalf("case %d decode primary: %v", tc.ID, err)
			}
			if !k8smap.KrmEqual(res.Primary, dec) {
				t.Fatalf("case %d primary wire roundtrip mismatch", tc.ID)
			}
		}
	}

	expected := append(slices.Clone(k8sMapRequiredBuckets), k8sMapExpectedCoverageTags...)
	for _, outcome := range expected {
		if seen[outcome] == 0 {
			t.Errorf("local generator missed outcome bucket %q", outcome)
		}
	}

	assertAllLeafMutationsDetected(t, baseResults[:200])

	for _, v := range k8sMapBrokenVariants() {
		diffs := 0
		for i, tc := range cases {
			got, err := runK8sMapCase(tc, v.hooks)
			if err != nil {
				t.Fatalf("variant %q case %d: %v", v.name, tc.ID, err)
			}
			if compareK8sMapResult(baseResults[i], got) != "" {
				diffs++
			}
		}
		if diffs == 0 {
			t.Errorf("broken hook %q produced 0 diffs across %d cases", v.name, len(cases))
		}
	}
}

func TestK8sMapModelRejectsMalformedCase(t *testing.T) {
	valid := `{"id":0,"op":"toKRM","tenant":"alpha","doc":{"o":[]}}`
	for _, bad := range []string{
		`{"id":1,"op":"explode"}`,
		`{"id":1,"op":"toKRM","tenant":"alpha"}`,
		`{"id":1,"op":"fromKRM","mode":"bogus","krm":{"o":[]}}`,
		`{"id":1,"op":"fromKRM","mode":"strict","krm":{"badTag":1}}`,
		`{"id":1,"op":"fromKRM","mode":"strict","krm":{"null":false}}`,
		`{"id":1,"op":"toKRM","tenant":"alpha","doc":{"i":"not-an-int"}}`,
	} {
		cases := [][]byte{[]byte(valid), []byte(bad)}
		_, err := RunModel("k8smap", cases)
		if err == nil {
			t.Errorf("RunModel accepted malformed case %s", bad)
			continue
		}
		if !bytes.Contains([]byte(err.Error()), []byte("line 2")) {
			t.Errorf("error %q does not name line 2 for %s", err.Error(), bad)
		}
	}
}
