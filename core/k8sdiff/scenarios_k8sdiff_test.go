//go:build k8sdiff

package k8sdiff

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/k8smap"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/nodesim"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/orderedset"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const (
	defaultBusyboxImage  = "registry.k8s.io/e2e-test-images/busybox:1.37.0-2@sha256:690925c6f3493b235eb590113f8c481564dcd4f1962cf7d5b321f185980721ef"
	diffCRDGroup         = "k8sdiff.nayutar.io"
	diffCRDVersion       = "v1"
	diffCRDPlural        = "diffitems"
	diffCRDKind          = "DiffItem"
	orderedGroup         = "diff.nayutar"
	orderedKind          = "entrylist"
	orderedQualifiedKind = "entrylist.diff.nayutar"
	actorHeader          = "X-Nayutar-Actor"
)

const entryListSchemaLKAL = `@lkal "0.1"

lkal-schema = "0.2"
id = "nayutar:diff.nayutar/entrylist/0.1"
version = "0.1.0"
doc = "Ordered-set test resource kind schema for differential tests."

def "entry" {
  type = .record
  field "order" {
    type = .int
    required = true
  }
  field "value" {
    type = .string
    required = true
  }
}

root {
  field "spec" {
    type = .record
    required = true
    field "items" {
      type = .map
      unique-by = ["order"]
      key {
        min-length = 1
        max-length = 63
        pattern = "[A-Za-z0-9._-]+"
      }
      value { use = &def/entry }
    }
  }
}
`

var (
	sharedK8sOnce sync.Once
	sharedK8s     *K8sClient
	sharedK8sErr  error

	diffCRDOnce sync.Once
	diffCRDErr  error

	scenarioCounter atomic.Uint64
	runTag          = fmt.Sprintf("%x", sim.CryptoRand().Uint64()&0xffff)

	compiledEntryListSchema = mustCompileEntryListSchema()
)

func mustCompileEntryListSchema() *resource.KindSchema {
	ks, err := resource.CompileKindSchema("entrylist.schema.lkal", []byte(entryListSchemaLKAL))
	if err != nil {
		panic("k8sdiff: compile entrylist schema: " + err.Error())
	}
	return ks
}

func busyboxImage() string {
	if v := strings.TrimSpace(os.Getenv("NAYUTAR_K8S_BUSYBOX_IMAGE")); v != "" {
		return v
	}
	return defaultBusyboxImage
}

func mustK8sClient(t *testing.T) *K8sClient {
	t.Helper()
	sharedK8sOnce.Do(func() {
		ctx, cancel := sim.WithTimeout(context.Background(), sim.RealClock(), 15*time.Second)
		defer cancel()
		cfg, err := LoadK8sConfig(ctx)
		if err != nil {
			sharedK8sErr = err
			return
		}
		sharedK8s, sharedK8sErr = NewK8sClient(cfg)
	})
	if sharedK8sErr != nil {
		t.Fatalf("load Kubernetes client: %v", sharedK8sErr)
	}
	return sharedK8s
}

func ensureDiffItemCRD(t *testing.T, k8s *K8sClient) {
	t.Helper()
	diffCRDOnce.Do(func() {
		ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 30*time.Second)
		defer cancel()
		crdName := diffCRDPlural + "." + diffCRDGroup
		crdPath := "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/" + crdName
		if _, _, err := k8s.Get(ctx, crdPath); err != nil {
			if !IsK8sNotFound(err) {
				diffCRDErr = err
				return
			}
			_, _, err = k8s.Create(ctx, "/apis/apiextensions.k8s.io/v1/customresourcedefinitions", map[string]any{
				"apiVersion": "apiextensions.k8s.io/v1",
				"kind":       "CustomResourceDefinition",
				"metadata": map[string]any{
					"name": crdName,
				},
				"spec": map[string]any{
					"group": diffCRDGroup,
					"names": map[string]any{
						"plural":   diffCRDPlural,
						"singular": "diffitem",
						"kind":     diffCRDKind,
					},
					"scope": "Namespaced",
					"versions": []map[string]any{
						{
							"name":    diffCRDVersion,
							"served":  true,
							"storage": true,
							"subresources": map[string]any{
								"status": map[string]any{},
							},
							"schema": map[string]any{
								"openAPIV3Schema": map[string]any{
									"type": "object",
									"properties": map[string]any{
										"spec": map[string]any{
											"type": "object",
											"properties": map[string]any{
												"replicas": map[string]any{"type": "integer"},
												"image":    map[string]any{"type": "string"},
											},
										},
										"status": map[string]any{
											"type": "object",
											"properties": map[string]any{
												"observedGeneration": map[string]any{"type": "integer"},
												"phase":              map[string]any{"type": "string"},
											},
										},
									},
								},
							},
						},
					},
				},
			})
			if err != nil && !IsK8sConflict(err) {
				diffCRDErr = err
				return
			}
		}
		diffCRDErr = Eventually(ctx, k8s.Clock(), 20*time.Second, 200*time.Millisecond, func(pctx context.Context) (bool, error) {
			obj, _, err := k8s.Get(pctx, crdPath)
			if err != nil {
				return false, err
			}
			return K8sConditionStatus(obj, "Established") == "True", nil
		})
	})
	if diffCRDErr != nil {
		t.Fatalf("ensure DiffItem CRD: %v", diffCRDErr)
	}
}

func newIsolatedName(prefix string) string {
	n := scenarioCounter.Add(1)
	return fmt.Sprintf("kd-%s-%s-%d", prefix, runTag, n)
}

func newIsolatedNamespace(t *testing.T, k8s *K8sClient, prefix string, labels map[string]string) string {
	t.Helper()
	ns := newIsolatedName(prefix)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 15*time.Second)
	defer cancel()
	lbls := map[string]string{"k8sdiff-tenant": ns}
	for k, v := range labels {
		lbls[k] = v
	}
	if err := k8s.CreateNamespace(ctx, ns, lbls); err != nil {
		t.Fatalf("create namespace %s: %v", ns, err)
	}
	t.Cleanup(func() {
		cctx, ccancel := sim.WithTimeout(context.Background(), k8s.Clock(), 15*time.Second)
		defer ccancel()
		_ = k8s.DeleteNamespace(cctx, ns)
	})
	return ns
}

type allowAllRefsAuth struct{}

func (allowAllRefsAuth) Authorize(refs.Request) bool { return true }

type nayutarHarness struct {
	store         *memstore.Store
	registry      *tenant.Registry
	caches        *watchcache.Manager
	liveness      *liveness.Registry
	schemas       resource.Schemas
	scopeResolver resource.ScopeResolver
	clock         *sim.FakeClock
	net           *sim.MemNet
	baseURL       string
	server        *http.Server
	clients       []*wire.Client
}

func newNayutarHarness(t *testing.T, cacheCfg watchcache.Config) *nayutarHarness {
	t.Helper()
	st := memstore.New()
	reg := tenant.NewRegistry(st)
	clk := sim.NewFakeClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	if cacheCfg.Clock == nil {
		cacheCfg.Clock = sim.RealClock()
	}
	caches, err := watchcache.NewManager(st, cacheCfg)
	if err != nil {
		t.Fatalf("watchcache.NewManager: %v", err)
	}
	schemas := work.Schemas()
	npSchema, err := netpol.KindSchema()
	if err != nil {
		t.Fatalf("netpol.KindSchema: %v", err)
	}
	schemas[netpol.QualifiedResourceKind] = npSchema
	schemas[orderedQualifiedKind] = compiledEntryListSchema

	rootRule, err := ownership.NewRootRule(ownership.PermAll)
	if err != nil {
		t.Fatalf("ownership.NewRootRule: %v", err)
	}
	rootScope := ownership.MustNewScope(rootRule)
	scopeResolver := func(p refs.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
		actor := ownership.ActorID(p.Type + ":" + p.ID)
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			if actor == "controller:workload" {
				return actor, work.WorkloadUnitScope(), nil
			}
			if actor == "controller:placement" {
				return actor, work.PlacementUnitScope(), nil
			}
		}
		return actor, rootScope, nil
	}

	h, err := wire.New(wire.Config{
		Registry:         reg,
		Caches:           caches,
		Schemas:          schemas,
		Authorizer:       allowAllRefsAuth{},
		DefaultPrincipal: refs.Principal{Type: "user", ID: "alice"},
		Authenticate: func(r *http.Request) (refs.Principal, error) {
			raw := strings.TrimSpace(r.Header.Get(actorHeader))
			if raw == "" {
				return refs.Principal{Type: "user", ID: "alice"}, nil
			}
			typ, id, ok := strings.Cut(raw, ":")
			if !ok || typ == "" || id == "" {
				return refs.Principal{Type: "user", ID: raw}, nil
			}
			return refs.Principal{Type: typ, ID: id}, nil
		},
		ScopeResolver: scopeResolver,
		Now:           clk.Now,
		Rand:          sim.RandReader(sim.NewDetRand(42)),
	})
	if err != nil {
		t.Fatalf("wire.New: %v", err)
	}

	mn := sim.NewMemNet()
	ln, err := mn.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("memnet listen: %v", err)
	}
	srv := &http.Server{Handler: h}
	wire.ConfigureServer(srv, true)
	go func() {
		_ = srv.Serve(ln)
	}()

	nh := &nayutarHarness{
		store:         st,
		registry:      reg,
		caches:        caches,
		liveness:      liveness.NewRegistryWithClock(st, clk),
		schemas:       schemas,
		scopeResolver: scopeResolver,
		clock:         clk,
		net:           mn,
		baseURL:       "http://" + ln.Addr().String(),
		server:        srv,
	}
	t.Cleanup(func() {
		for _, c := range nh.clients {
			c.CloseIdleConnections()
		}
		_ = srv.Close()
		_ = ln.Close()
		caches.Close()
		_ = mn.Close()
	})
	return nh
}

func (nh *nayutarHarness) newControllerClients(t *testing.T, tenantName string) (*controller.ScopedClient, *controller.ScopedClient) {
	t.Helper()
	view, err := nh.registry.View(context.Background(), tenantName)
	if err != nil {
		t.Fatalf("registry.View(%s): %v", tenantName, err)
	}
	objs := resource.NewObjects(view, resource.Config{
		Tenant:        tenantName,
		Schemas:       nh.schemas,
		Authorizer:    allowAllRefsAuth{},
		ScopeResolver: nh.scopeResolver,
		Now:           nh.clock.Now,
		Rand:          sim.RandReader(sim.NewDetRand(99)),
	})
	backend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
		tenantName: {Objects: objs, Store: view},
	}, nh.liveness)
	wlClient, err := controller.NewScopedClient(controller.ClientConfig{
		Scope:     controller.WorkloadControllerScope(tenantName),
		Principal: refs.Principal{Type: "controller", ID: "workload"},
		Backend:   backend,
		Clock:     nh.clock,
		Rand:      sim.NewDetRand(101),
	})
	if err != nil {
		t.Fatalf("NewScopedClient(workload): %v", err)
	}
	plClient, err := controller.NewScopedClient(controller.ClientConfig{
		Scope:     controller.UnitPlacementControllerScope(tenantName),
		Principal: refs.Principal{Type: "controller", ID: "placement"},
		Backend:   backend,
		Clock:     nh.clock,
		Rand:      sim.NewDetRand(202),
	})
	if err != nil {
		t.Fatalf("NewScopedClient(placement): %v", err)
	}
	return wlClient, plClient
}

func (nh *nayutarHarness) registerTenant(t *testing.T, name string) {
	t.Helper()
	if err := nh.registry.Register(context.Background(), name); err != nil {
		t.Fatalf("register tenant %s: %v", name, err)
	}
}

func (nh *nayutarHarness) clientFor(actor string) *wire.Client {
	c := wire.NewH2CClientWithNet(nh.baseURL, nh.net)
	c.BeforeRequest = func(r *http.Request) {
		r.Header.Set(actorHeader, actor)
	}
	nh.clients = append(nh.clients, c)
	return c
}

func recField(rec lkal.Record, key string) (lkal.Value, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

func recRecord(rec lkal.Record, key string) (lkal.Record, bool) {
	v, ok := recField(rec, key)
	if !ok {
		return lkal.Record{}, false
	}
	r, ok := v.(lkal.Record)
	return r, ok
}

func recString(rec lkal.Record, key string) string {
	v, ok := recField(rec, key)
	if !ok {
		return ""
	}
	s, _ := v.(lkal.String)
	return string(s)
}

func recInt(rec lkal.Record, key string) int64 {
	v, ok := recField(rec, key)
	if !ok {
		return 0
	}
	n, _ := v.(lkal.Int)
	return int64(n)
}

func metaRecord(group, kind, name string, labels map[string]string, uid string, rev int64) lkal.Record {
	fields := make([]lkal.Field, 0, 6)
	if group != "" && group != keyspace.CoreGroup {
		fields = append(fields, lkal.Field{Key: "group", Value: lkal.String(group)})
	}
	fields = append(fields,
		lkal.Field{Key: "kind", Value: lkal.String(kind)},
		lkal.Field{Key: "name", Value: lkal.String(name)},
	)
	if uid != "" {
		fields = append(fields, lkal.Field{Key: "uid", Value: lkal.String(uid)})
	}
	if rev > 0 {
		fields = append(fields, lkal.Field{Key: "revision", Value: lkal.Int(rev)})
	}
	if len(labels) > 0 {
		keys := make([]string, 0, len(labels))
		for k := range labels {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		lf := make([]lkal.Field, len(keys))
		for i, k := range keys {
			lf[i] = lkal.Field{Key: k, Value: lkal.String(labels[k])}
		}
		fields = append(fields, lkal.Field{Key: "labels", Value: lkal.Record{Fields: lf}})
	}
	return lkal.Record{Fields: fields}
}

func configMapEnvelope(name string, labels map[string]string, data map[string]string, uid string, rev int64) lkal.Record {
	spec, _ := work.EncodeConfigMapSpec(work.ConfigMapSpec{Data: data})
	fields := []lkal.Field{{Key: "meta", Value: metaRecord(keyspace.CoreGroup, work.KindConfigMap, name, labels, uid, rev)}}
	if len(spec.Fields) > 0 {
		fields = append(fields, lkal.Field{Key: "spec", Value: spec})
	}
	return lkal.Record{Fields: fields}
}

func secretEnvelope(name string, labels map[string]string, data map[string]string, uid string, rev int64) lkal.Record {
	spec, _ := work.EncodeSecretSpec(work.SecretSpec{Data: data})
	fields := []lkal.Field{{Key: "meta", Value: metaRecord(keyspace.CoreGroup, work.KindSecret, name, labels, uid, rev)}}
	if len(spec.Fields) > 0 {
		fields = append(fields, lkal.Field{Key: "spec", Value: spec})
	}
	return lkal.Record{Fields: fields}
}

func workloadEnvelope(name string, labels map[string]string, replicas int64, image string, uid string, rev int64) lkal.Record {
	spec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
		Replicas: replicas,
		Template: work.ContainerTemplate{Image: image},
	})
	if err != nil {
		panic(err)
	}
	return lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: metaRecord(work.GroupWork, work.KindWorkload, name, labels, uid, rev)},
		{Key: "spec", Value: spec},
	}}
}

func nayutarMeta(rec lkal.Record) (uid string, rev, gen int64, labels map[string]string) {
	m, ok := recRecord(rec, "meta")
	if !ok {
		return "", 0, 0, nil
	}
	uid = recString(m, "uid")
	rev = recInt(m, "revision")
	gen = recInt(m, "generation")
	if lRec, ok := recRecord(m, "labels"); ok && len(lRec.Fields) > 0 {
		labels = make(map[string]string, len(lRec.Fields))
		for _, f := range lRec.Fields {
			if s, ok := f.Value.(lkal.String); ok {
				labels[f.Key] = string(s)
			}
		}
	}
	return uid, rev, gen, labels
}

func nayutarConfigMapData(rec lkal.Record) map[string]string {
	spec, ok := recRecord(rec, "spec")
	if !ok {
		return nil
	}
	cm, err := work.DecodeConfigMapSpec(spec)
	if err != nil {
		return nil
	}
	return cm.Data
}

func nayutarSecretData(rec lkal.Record) map[string]string {
	spec, ok := recRecord(rec, "spec")
	if !ok {
		return nil
	}
	sec, err := work.DecodeSecretSpec(spec)
	if err != nil {
		return nil
	}
	return sec.Data
}

func k8sConfigMapData(obj map[string]any) map[string]string {
	v, ok := K8sNested(obj, "data")
	if !ok {
		return nil
	}
	raw, ok := v.(map[string]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, val := range raw {
		if s, ok := val.(string); ok {
			out[k] = s
		}
	}
	return out
}

func k8sConfigMap(ns, name string, data map[string]string) map[string]any {
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]any{
			"name":      name,
			"namespace": ns,
		},
		"data": data,
	}
}

func k8sDeployment(ns, name string, replicas int64, image string, paused bool, labels map[string]string) map[string]any {
	meta := map[string]any{
		"name":      name,
		"namespace": ns,
	}
	if len(labels) > 0 {
		meta["labels"] = labels
	}
	return map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata":   meta,
		"spec": map[string]any{
			"replicas": replicas,
			"paused":   paused,
			"selector": map[string]any{
				"matchLabels": map[string]string{"app": name},
			},
			"template": map[string]any{
				"metadata": map[string]any{
					"labels": map[string]string{"app": name},
				},
				"spec": map[string]any{
					"containers": []map[string]any{
						{
							"name":  "app",
							"image": image,
						},
					},
				},
			},
		},
	}
}

func mustParsePrefix(t *testing.T, cidr string) netpol.Prefix {
	t.Helper()
	p, err := netpol.ParsePrefix(cidr)
	if err != nil {
		t.Fatalf("netpol.ParsePrefix(%q): %v", cidr, err)
	}
	return p
}

func ipv4Lo(ip string) uint64 {
	addr := netip.MustParseAddr(ip).As4()
	return uint64(binary.BigEndian.Uint32(addr[:]))
}

func collectK8sStream(stream *K8sWatchStream, done <-chan struct{}, stop func(ev StreamEvent) bool) ([]StreamEvent, error) {
	var out []StreamEvent
	for {
		select {
		case <-done:
			return out, nil
		default:
		}
		ev, ok := stream.Next()
		if !ok {
			return out, stream.Err()
		}
		rev, err := ParseRev(K8sMetaString(ev.Object, "resourceVersion"))
		if err != nil {
			return out, err
		}
		se := StreamEvent{
			Type:             StreamEventType(ev.Type),
			Key:              K8sMetaString(ev.Object, "name"),
			Rev:              rev,
			InitialEventsEnd: IsInitialEventsEnd(ev),
			Fingerprint:      k8sConfigMapData(ev.Object)["v"],
		}
		out = append(out, se)
		if stop != nil && stop(se) {
			return out, nil
		}
	}
}

func collectNayutarStream(stream *wire.WatchStream, done <-chan struct{}, stop func(ev StreamEvent) bool) ([]StreamEvent, error) {
	var out []StreamEvent
	seenKeys := make(map[string]bool)
	for {
		select {
		case <-done:
			return out, nil
		default:
		}
		ev, ok := stream.Next()
		if !ok {
			return out, stream.Err()
		}
		var se StreamEvent
		switch ev.Type {
		case wire.EventBookmark:
			se = StreamEvent{
				Type:             StreamBookmark,
				Rev:              int64(ev.Revision),
				InitialEventsEnd: ev.InitialEventsEnd,
			}
		case wire.EventPut:
			obj, err := envelope.Object(*ev.Object)
			if err != nil {
				return out, err
			}
			typ := StreamAdded
			if seenKeys[obj.Name] {
				typ = StreamModified
			}
			seenKeys[obj.Name] = true
			se = StreamEvent{
				Type:        typ,
				Key:         obj.Name,
				Rev:         int64(ev.Revision),
				Fingerprint: nayutarConfigMapData(*ev.Object)["v"],
			}
		case wire.EventDelete:
			delete(seenKeys, ev.Target.Name)
			se = StreamEvent{
				Type: StreamDeleted,
				Key:  ev.Target.Name,
				Rev:  int64(ev.Revision),
			}
		}
		out = append(out, se)
		if stop != nil && stop(se) {
			return out, nil
		}
	}
}

func krmToMap(t *testing.T, obj k8smap.KrmObject) map[string]any {
	t.Helper()
	raw, err := k8smap.MarshalKrmJSON(obj)
	if err != nil {
		t.Fatalf("k8smap.MarshalKrmJSON: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("json.Unmarshal KRM: %v", err)
	}
	return out
}

func mapToKrm(t *testing.T, m map[string]any) k8smap.KrmObject {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("json.Marshal map: %v", err)
	}
	obj, err := k8smap.ParseKrmJSON(raw)
	if err != nil {
		t.Fatalf("k8smap.ParseKrmJSON: %v", err)
	}
	return obj
}

func k8sConfigMapViaK8sMap(t *testing.T, ns string, doc lkal.Record) map[string]any {
	t.Helper()
	res, err := k8smap.ToKRM(ns, doc)
	if err != nil {
		t.Fatalf("k8smap.ToKRM(configmap): %v", err)
	}
	return krmToMap(t, res.Primary)
}

func k8sSecretViaK8sMap(t *testing.T, ns string, doc lkal.Record) map[string]any {
	t.Helper()
	res, err := k8smap.ToKRM(ns, doc)
	if err != nil {
		t.Fatalf("k8smap.ToKRM(secret): %v", err)
	}
	return krmToMap(t, res.Primary)
}

func projectK8sViaK8sMap(t *testing.T, raw map[string]any) k8smap.FromKRMResult {
	t.Helper()
	res, err := k8smap.FromKRM(k8smap.ModeOracleProject, mapToKrm(t, raw))
	if err != nil {
		t.Fatalf("k8smap.FromKRM(ModeOracleProject): %v", err)
	}
	return res
}

func projectPodSpecViaK8sMap(t *testing.T, raw map[string]any) k8smap.FromKRMResult {
	t.Helper()
	stripped := make(map[string]any, len(raw))
	for k, v := range raw {
		if k == "status" {
			continue
		}
		stripped[k] = v
	}
	return projectK8sViaK8sMap(t, stripped)
}

func k8sNetpolViaK8sMap(t *testing.T, ns string, doc lkal.Record) (map[string]any, map[string]any) {
	t.Helper()
	res, err := k8smap.ToKRM(ns, doc)
	if err != nil {
		t.Fatalf("k8smap.ToKRM(networkpolicy): %v", err)
	}
	if res.Baseline == nil {
		t.Fatalf("k8smap.ToKRM(networkpolicy) returned nil Baseline")
	}
	return krmToMap(t, *res.Baseline), krmToMap(t, res.Primary)
}

// =============================================================================
// Domain 1: Store, Watch, WatchList, Compaction & Tenant Isolation (S01 - S06)
// =============================================================================

func TestK8sDiff_S01_ConsistentReadAfterWrite(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s01", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	// Kubernetes: Create -> Get -> Update -> Get using k8smap KRM <-> LKAL projection.
	cmBase := "/api/v1/namespaces/" + ns + "/configmaps"
	nCand1 := configMapEnvelope("cm-1", nil, map[string]string{"k": "v1"}, "", 0)
	kCreated, _, err := k8s.Create(ctx, cmBase, k8sConfigMapViaK8sMap(t, ns, nCand1))
	if err != nil {
		t.Fatalf("k8s create: %v", err)
	}
	kRev1, err := ParseRev(K8sMetaString(kCreated, "resourceVersion"))
	if err != nil {
		t.Fatalf("k8s rev1: %v", err)
	}
	kRead1, _, err := k8s.Get(ctx, cmBase+"/cm-1")
	if err != nil {
		t.Fatalf("k8s get1: %v", err)
	}
	kProj1 := projectK8sViaK8sMap(t, kRead1)
	if kProj1.Tenant != ns {
		t.Fatalf("k8smap projected tenant %q != %q", kProj1.Tenant, ns)
	}
	kCreated["data"] = map[string]string{"k": "v2"}
	kUpdated, _, err := k8s.Put(ctx, cmBase+"/cm-1", kCreated)
	if err != nil {
		t.Fatalf("k8s update: %v", err)
	}
	kRev2, err := ParseRev(K8sMetaString(kUpdated, "resourceVersion"))
	if err != nil {
		t.Fatalf("k8s rev2: %v", err)
	}
	if err := CheckStrictIncrease(kRev1, kRev2); err != nil {
		t.Fatalf("k8s revision order: %v", err)
	}
	kRead2, _, err := k8s.Get(ctx, cmBase+"/cm-1")
	if err != nil {
		t.Fatalf("k8s get2: %v", err)
	}
	kProj2 := projectK8sViaK8sMap(t, kRead2)
	kUID1, _, _, _ := nayutarMeta(kProj1.Doc)
	kUID2, _, _, _ := nayutarMeta(kProj2.Doc)

	// Nayutar: Create -> Get -> Update -> Get
	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "cm-1"}
	nCreated, err := nc.Create(ctx, ns, keyspace.CoreGroup, work.KindConfigMap, nCand1)
	if err != nil {
		t.Fatalf("nayutar create: %v", err)
	}
	nUID, nRev1, _, _ := nayutarMeta(nCreated)
	nRead1, err := nc.Get(ctx, ns, obj, 0)
	if err != nil {
		t.Fatalf("nayutar get1: %v", err)
	}
	nUpdated, err := nc.Update(ctx, ns, obj, configMapEnvelope("cm-1", nil, map[string]string{"k": "v2"}, nUID, nRev1))
	if err != nil {
		t.Fatalf("nayutar update: %v", err)
	}
	_, nRev2, _, _ := nayutarMeta(nUpdated)
	if err := CheckStrictIncrease(nRev1, nRev2); err != nil {
		t.Fatalf("nayutar revision order: %v", err)
	}
	nRead2, err := nc.Get(ctx, ns, obj, 0)
	if err != nil {
		t.Fatalf("nayutar get2: %v", err)
	}

	kNorm := NewUIDNormalizer()
	nNorm := NewUIDNormalizer()
	kRes := CanonicalResult{
		Status: "ok",
		Objects: []CanonicalObject{
			{Name: "cm-1-r1", UIDAlias: kNorm.Normalize(kUID1), Data: nayutarConfigMapData(kProj1.Doc)},
			{Name: "cm-1-r2", UIDAlias: kNorm.Normalize(kUID2), Data: nayutarConfigMapData(kProj2.Doc)},
		},
	}
	nRes := CanonicalResult{
		Status: "ok",
		Objects: []CanonicalObject{
			{Name: "cm-1-r1", UIDAlias: nNorm.Normalize(nUID), Data: nayutarConfigMapData(nRead1)},
			{Name: "cm-1-r2", UIDAlias: nNorm.Normalize(nUID), Data: nayutarConfigMapData(nRead2)},
		},
	}
	if err := CompareEquiv("S01", kRes, nRes); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S02_WatchListInitialEventsAndDelta(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{BookmarkInterval: 50 * time.Millisecond})
	ns := newIsolatedNamespace(t, k8s, "s02", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 25*time.Second)
	defer cancel()

	cmBase := "/api/v1/namespaces/" + ns + "/configmaps"
	if _, _, err := k8s.Create(ctx, cmBase, k8sConfigMap(ns, "a", map[string]string{"v": "1"})); err != nil {
		t.Fatalf("k8s create a: %v", err)
	}
	if _, _, err := k8s.Create(ctx, cmBase, k8sConfigMap(ns, "b", map[string]string{"v": "1"})); err != nil {
		t.Fatalf("k8s create b: %v", err)
	}
	nA, err := nc.Create(ctx, ns, keyspace.CoreGroup, work.KindConfigMap, configMapEnvelope("a", nil, map[string]string{"v": "1"}, "", 0))
	if err != nil {
		t.Fatalf("nayutar create a: %v", err)
	}
	nB, err := nc.Create(ctx, ns, keyspace.CoreGroup, work.KindConfigMap, configMapEnvelope("b", nil, map[string]string{"v": "1"}, "", 0))
	if err != nil {
		t.Fatalf("nayutar create b: %v", err)
	}

	// Open raw WatchList streams on both systems.
	kCtx, kCancel := sim.WithTimeout(ctx, k8s.Clock(), 15*time.Second)
	defer kCancel()
	kStream, _, err := k8s.WatchRaw(kCtx, cmBase, url.Values{
		"sendInitialEvents":    {"true"},
		"resourceVersionMatch": {"NotOlderThan"},
		"allowWatchBookmarks":  {"true"},
	})
	if err != nil {
		t.Fatalf("k8s WatchRaw: %v", err)
	}
	defer func() { _ = kStream.Close() }()

	nCtx, nCancel := sim.WithTimeout(ctx, k8s.Clock(), 15*time.Second)
	defer nCancel()
	nStream, err := nc.Watch(nCtx, ns, keyspace.CoreGroup, work.KindConfigMap, wire.WatchOptions{SendInitialEvents: true})
	if err != nil {
		t.Fatalf("nayutar Watch: %v", err)
	}
	defer func() { _ = nStream.Close() }()

	// Drain initial events until initial-events-end bookmark on both streams.
	kInit, err := collectK8sStream(kStream, kCtx.Done(), func(ev StreamEvent) bool { return ev.InitialEventsEnd })
	if err != nil {
		t.Fatalf("k8s initial watchlist: %v", err)
	}
	nInit, err := collectNayutarStream(nStream, nCtx.Done(), func(ev StreamEvent) bool { return ev.InitialEventsEnd })
	if err != nil {
		t.Fatalf("nayutar initial watchlist: %v", err)
	}

	// Mutate identically on both: create c=1, update a=2, delete b.
	if _, _, err := k8s.Create(ctx, cmBase, k8sConfigMap(ns, "c", map[string]string{"v": "1"})); err != nil {
		t.Fatalf("k8s create c: %v", err)
	}
	kA, _, err := k8s.Get(ctx, cmBase+"/a")
	if err != nil {
		t.Fatalf("k8s get a: %v", err)
	}
	kA["data"] = map[string]string{"v": "2"}
	if _, _, err := k8s.Put(ctx, cmBase+"/a", kA); err != nil {
		t.Fatalf("k8s update a: %v", err)
	}
	if _, err := k8s.Delete(ctx, cmBase+"/b", nil); err != nil {
		t.Fatalf("k8s delete b: %v", err)
	}

	if _, err := nc.Create(ctx, ns, keyspace.CoreGroup, work.KindConfigMap, configMapEnvelope("c", nil, map[string]string{"v": "1"}, "", 0)); err != nil {
		t.Fatalf("nayutar create c: %v", err)
	}
	aUID, aRev, _, _ := nayutarMeta(nA)
	if _, err := nc.Update(ctx, ns, keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "a"}, configMapEnvelope("a", nil, map[string]string{"v": "2"}, aUID, aRev)); err != nil {
		t.Fatalf("nayutar update a: %v", err)
	}
	_, bRev, _, _ := nayutarMeta(nB)
	if err := nc.Delete(ctx, ns, keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "b"}, bRev); err != nil {
		t.Fatalf("nayutar delete b: %v", err)
	}

	kDelta, err := collectK8sStream(kStream, kCtx.Done(), func(ev StreamEvent) bool { return ev.Type == StreamDeleted && ev.Key == "b" })
	if err != nil {
		t.Fatalf("k8s delta watch: %v", err)
	}
	nDelta, err := collectNayutarStream(nStream, nCtx.Done(), func(ev StreamEvent) bool { return ev.Type == StreamDeleted && ev.Key == "b" })
	if err != nil {
		t.Fatalf("nayutar delta watch: %v", err)
	}

	exp := WatchOracleExpectation{
		ExpectWatchList: true,
		ExpectedInitial: map[string]string{"a": "1", "b": "1"},
		ExpectedAfter: map[string][]string{
			"c": {"1"},
			"a": {"2"},
			"b": {""},
		},
		ExpectedFinal:    map[string]string{"a": "2", "c": "1"},
		RequireBookmarks: true,
	}
	kAll := append(kInit, kDelta...)
	nAll := append(nInit, nDelta...)
	if err := VerifyK8sWatchStream(kAll, exp); err != nil {
		t.Fatalf("k8s VerifyK8sWatchStream: %v", err)
	}
	if err := VerifyNayutarWatchStream(nAll, exp); err != nil {
		t.Fatalf("nayutar VerifyNayutarWatchStream: %v", err)
	}
	nSum, err := SummarizeNayutarWatchStream(nAll, true)
	if err != nil {
		t.Fatalf("SummarizeNayutarWatchStream: %v", err)
	}

	if err := CompareEquiv("S02", SummarizeK8sWatchStream(kAll, true), nSum); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S03_BookmarkMonotonicity(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{BookmarkInterval: 30 * time.Millisecond})
	ns := newIsolatedNamespace(t, k8s, "s03", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	cmBase := "/api/v1/namespaces/" + ns + "/configmaps"
	kCtx, kCancel := sim.WithTimeout(ctx, k8s.Clock(), 12*time.Second)
	defer kCancel()
	kStream, _, err := k8s.WatchRaw(kCtx, cmBase, url.Values{
		"sendInitialEvents":    {"true"},
		"resourceVersionMatch": {"NotOlderThan"},
		"allowWatchBookmarks":  {"true"},
		"timeoutSeconds":       {"4"},
	})
	if err != nil {
		t.Fatalf("k8s watch: %v", err)
	}
	defer func() { _ = kStream.Close() }()

	nCtx, nCancel := sim.WithTimeout(ctx, k8s.Clock(), 12*time.Second)
	defer nCancel()
	nStream, err := nc.Watch(nCtx, ns, keyspace.CoreGroup, work.KindConfigMap, wire.WatchOptions{SendInitialEvents: true})
	if err != nil {
		t.Fatalf("nayutar watch: %v", err)
	}
	defer func() { _ = nStream.Close() }()

	kEvents, err := collectK8sStream(kStream, kCtx.Done(), func(ev StreamEvent) bool { return ev.InitialEventsEnd })
	if err != nil {
		t.Fatalf("k8s initial: %v", err)
	}
	nEvents, err := collectNayutarStream(nStream, nCtx.Done(), func(ev StreamEvent) bool { return ev.InitialEventsEnd })
	if err != nil {
		t.Fatalf("nayutar initial: %v", err)
	}

	if _, _, err := k8s.Create(ctx, cmBase, k8sConfigMap(ns, "bm-1", map[string]string{"v": "1"})); err != nil {
		t.Fatalf("k8s create: %v", err)
	}
	if _, err := nc.Create(ctx, ns, keyspace.CoreGroup, work.KindConfigMap, configMapEnvelope("bm-1", nil, map[string]string{"v": "1"}, "", 0)); err != nil {
		t.Fatalf("nayutar create: %v", err)
	}

	// Read remaining events until K8s timeoutSeconds emits end bookmark (or EOF) and Nayutar emits post-write bookmark.
	kRest, err := collectK8sStream(kStream, kCtx.Done(), nil)
	if err != nil {
		t.Fatalf("k8s bookmark tail: %v", err)
	}
	seenPut := false
	nRest, err := collectNayutarStream(nStream, nCtx.Done(), func(ev StreamEvent) bool {
		if ev.Type == StreamAdded && ev.Key == "bm-1" {
			seenPut = true
		}
		return seenPut && ev.Type == StreamBookmark
	})
	if err != nil {
		t.Fatalf("nayutar bookmark tail: %v", err)
	}

	exp := WatchOracleExpectation{
		ExpectWatchList:  true,
		ExpectedInitial:  map[string]string{},
		ExpectedAfter:    map[string][]string{"bm-1": {"1"}},
		ExpectedFinal:    map[string]string{"bm-1": "1"},
		RequireBookmarks: true,
	}
	kAll := append(kEvents, kRest...)
	nAll := append(nEvents, nRest...)
	if err := VerifyK8sWatchStream(kAll, exp); err != nil {
		t.Fatalf("k8s VerifyK8sWatchStream: %v", err)
	}
	if err := VerifyNayutarWatchStream(nAll, exp); err != nil {
		t.Fatalf("nayutar VerifyNayutarWatchStream: %v", err)
	}
	nSum, err := SummarizeNayutarWatchStream(nAll, true)
	if err != nil {
		t.Fatalf("SummarizeNayutarWatchStream: %v", err)
	}
	if err := CompareEquiv("S03", SummarizeK8sWatchStream(kAll, true), nSum); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S04_WatchUpdateDeleteOrderNoDup(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s04", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	cmBase := "/api/v1/namespaces/" + ns + "/configmaps"
	kList, _, err := k8s.List(ctx, cmBase, nil)
	if err != nil {
		t.Fatalf("k8s list: %v", err)
	}
	kStartRV := K8sMetaString(kList, "resourceVersion")
	nList, err := nc.List(ctx, ns, keyspace.CoreGroup, work.KindConfigMap, resource.ListOptions{})
	if err != nil {
		t.Fatalf("nayutar list: %v", err)
	}

	kCtx, kCancel := sim.WithTimeout(ctx, k8s.Clock(), 12*time.Second)
	defer kCancel()
	kStream, _, err := k8s.WatchRaw(kCtx, cmBase, url.Values{"resourceVersion": {kStartRV}})
	if err != nil {
		t.Fatalf("k8s watch: %v", err)
	}
	defer func() { _ = kStream.Close() }()

	nCtx, nCancel := sim.WithTimeout(ctx, k8s.Clock(), 12*time.Second)
	defer nCancel()
	nStream, err := nc.Watch(nCtx, ns, keyspace.CoreGroup, work.KindConfigMap, wire.WatchOptions{FromRev: nList.Revision + 1})
	if err != nil {
		t.Fatalf("nayutar watch: %v", err)
	}
	defer func() { _ = nStream.Close() }()

	// Sequence: Create v=1 -> Update v=2 -> Update v=3 -> Delete.
	kObj, _, err := k8s.Create(ctx, cmBase, k8sConfigMap(ns, "seq", map[string]string{"v": "1"}))
	if err != nil {
		t.Fatalf("k8s create: %v", err)
	}
	kObj["data"] = map[string]string{"v": "2"}
	kObj, _, err = k8s.Put(ctx, cmBase+"/seq", kObj)
	if err != nil {
		t.Fatalf("k8s update 2: %v", err)
	}
	kObj["data"] = map[string]string{"v": "3"}
	if _, _, err := k8s.Put(ctx, cmBase+"/seq", kObj); err != nil {
		t.Fatalf("k8s update 3: %v", err)
	}
	if _, err := k8s.Delete(ctx, cmBase+"/seq", nil); err != nil {
		t.Fatalf("k8s delete: %v", err)
	}

	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "seq"}
	nObj, err := nc.Create(ctx, ns, keyspace.CoreGroup, work.KindConfigMap, configMapEnvelope("seq", nil, map[string]string{"v": "1"}, "", 0))
	if err != nil {
		t.Fatalf("nayutar create: %v", err)
	}
	uid, rev, _, _ := nayutarMeta(nObj)
	nObj, err = nc.Update(ctx, ns, obj, configMapEnvelope("seq", nil, map[string]string{"v": "2"}, uid, rev))
	if err != nil {
		t.Fatalf("nayutar update 2: %v", err)
	}
	_, rev, _, _ = nayutarMeta(nObj)
	nObj, err = nc.Update(ctx, ns, obj, configMapEnvelope("seq", nil, map[string]string{"v": "3"}, uid, rev))
	if err != nil {
		t.Fatalf("nayutar update 3: %v", err)
	}
	_, rev, _, _ = nayutarMeta(nObj)
	if err := nc.Delete(ctx, ns, obj, rev); err != nil {
		t.Fatalf("nayutar delete: %v", err)
	}

	kEvs, err := collectK8sStream(kStream, kCtx.Done(), func(ev StreamEvent) bool { return ev.Type == StreamDeleted && ev.Key == "seq" })
	if err != nil {
		t.Fatalf("k8s collect: %v", err)
	}
	nEvs, err := collectNayutarStream(nStream, nCtx.Done(), func(ev StreamEvent) bool { return ev.Type == StreamDeleted && ev.Key == "seq" })
	if err != nil {
		t.Fatalf("nayutar collect: %v", err)
	}

	exp := WatchOracleExpectation{
		ExpectWatchList: false,
		ExpectedAfter:   map[string][]string{"seq": {"1", "2", "3", ""}},
		ExpectedFinal:   map[string]string{},
	}
	if err := VerifyK8sWatchStream(kEvs, exp); err != nil {
		t.Fatalf("k8s VerifyK8sWatchStream: %v", err)
	}
	if err := VerifyNayutarWatchStream(nEvs, exp); err != nil {
		t.Fatalf("nayutar VerifyNayutarWatchStream: %v", err)
	}
	nSum, err := SummarizeNayutarWatchStream(nEvs, false)
	if err != nil {
		t.Fatalf("SummarizeNayutarWatchStream: %v", err)
	}
	if err := CompareEquiv("S04", SummarizeK8sWatchStream(kEvs, false), nSum); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S05_WatchCompaction410GoneAndRelist(t *testing.T) {
	const (
		maxEvents   = 3 // M >= 2 so the in-window read sees v=(n-1) and v=n.
		updateCount = maxEvents + 2
	)
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{
		MinEvents: 1,
		MaxEvents: maxEvents,
		MinAge:    time.Hour,
	})
	ns := newIsolatedNamespace(t, k8s, "s05", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 60*time.Second)
	defer cancel()

	secBase := "/api/v1/namespaces/" + ns + "/secrets"
	nObj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindSecret, Name: "s"}

	readOneK8sSecretEvent := func(afterRev int64, timeout time.Duration, mutate func()) (StreamEventType, string, map[string]string, int64) {
		t.Helper()
		wctx, wcancel := sim.WithTimeout(ctx, k8s.Clock(), timeout)
		defer wcancel()
		st, _, err := k8s.WatchRaw(wctx, secBase, url.Values{
			"resourceVersion": {fmt.Sprintf("%d", afterRev)},
		})
		if err != nil {
			t.Fatalf("k8s watch(after=%d): %v", afterRev, err)
		}
		defer func() { _ = st.Close() }()
		if mutate != nil {
			mutate()
		}
		for {
			ev, ok := st.Next()
			if !ok {
				t.Fatalf("k8s watch(after=%d) ended without event: %v", afterRev, st.Err())
			}
			if ev.Type == "BOOKMARK" {
				continue
			}
			evRev, err := ParseRev(K8sMetaString(ev.Object, "resourceVersion"))
			if err != nil {
				t.Fatalf("k8s parse event rev: %v", err)
			}
			proj := projectK8sViaK8sMap(t, ev.Object)
			return StreamEventType(ev.Type), K8sMetaString(ev.Object, "name"), nayutarSecretData(proj.Doc), evRev
		}
	}

	readOneNayutarSecretEvent := func(afterRev int64, timeout time.Duration, seenNames map[string]bool, mutate func()) (StreamEventType, string, map[string]string, int64) {
		t.Helper()
		wctx, wcancel := sim.WithTimeout(ctx, k8s.Clock(), timeout)
		defer wcancel()
		st, err := nc.Watch(wctx, ns, keyspace.CoreGroup, work.KindSecret, wire.WatchOptions{
			FromRev: store.Rev(afterRev + 1),
		})
		if err != nil {
			t.Fatalf("nayutar watch(from=%d): %v", afterRev+1, err)
		}
		defer func() { _ = st.Close() }()
		if mutate != nil {
			mutate()
		}
		for {
			ev, ok := st.Next()
			if !ok {
				t.Fatalf("nayutar watch(from=%d) ended without event: %v", afterRev+1, st.Err())
			}
			if ev.Type == wire.EventBookmark {
				continue
			}
			if ev.Type != wire.EventPut || ev.Object == nil {
				t.Fatalf("nayutar watch(from=%d) unexpected event type %v", afterRev+1, ev.Type)
			}
			metaObj, err := envelope.Object(*ev.Object)
			if err != nil {
				t.Fatalf("envelope.Object: %v", err)
			}
			evType := StreamAdded
			if seenNames[metaObj.Name] {
				evType = StreamModified
			}
			return evType, metaObj.Name, nayutarSecretData(*ev.Object), int64(ev.Revision)
		}
	}

	// Step 1: initial List on both systems (must be empty; primes Nayutar watch cache before X).
	kInitList, _, err := k8s.List(ctx, secBase, nil)
	if err != nil {
		t.Fatalf("k8s step1 list: %v", err)
	}
	if items, _ := kInitList["items"].([]any); len(items) != 0 {
		t.Fatalf("k8s step1 list expected 0 secrets in fresh namespace, got %d", len(items))
	}
	nInitList, err := nc.List(ctx, ns, keyspace.CoreGroup, work.KindSecret, resource.ListOptions{})
	if err != nil {
		t.Fatalf("nayutar step1 list: %v", err)
	}
	if len(nInitList.Items) != 0 {
		t.Fatalf("nayutar step1 list expected 0 secrets, got %d", len(nInitList.Items))
	}

	// Step 2: Create Secret "s" (v=0) from one LKAL document via k8smap on K8s and wire on Nayutar.
	initDoc := secretEnvelope("s", nil, map[string]string{"v": "0"}, "", 0)
	kSec, _, err := k8s.Create(ctx, secBase, k8sSecretViaK8sMap(t, ns, initDoc))
	if err != nil {
		t.Fatalf("k8s step2 create: %v", err)
	}
	kX, err := ParseRev(K8sMetaString(kSec, "resourceVersion"))
	if err != nil {
		t.Fatalf("k8s parse X: %v", err)
	}
	kCurRV := K8sMetaString(kSec, "resourceVersion")

	nSec, err := nc.Create(ctx, ns, keyspace.CoreGroup, work.KindSecret, initDoc)
	if err != nil {
		t.Fatalf("nayutar step2 create: %v", err)
	}
	nUID, nX, _, _ := nayutarMeta(nSec)
	nCurRev := nX

	// Step 3: Write n = M + 2 updates (v=1..v=n), recording each revision.
	kRevs := make([]int64, updateCount+1)
	nRevs := make([]int64, updateCount+1)
	for i := 1; i <= updateCount; i++ {
		val := fmt.Sprintf("%d", i)
		kDoc := k8sSecretViaK8sMap(t, ns, secretEnvelope("s", nil, map[string]string{"v": val}, "", 0))
		kDoc["metadata"].(map[string]any)["resourceVersion"] = kCurRV
		kSec, _, err = k8s.Put(ctx, secBase+"/s", kDoc)
		if err != nil {
			t.Fatalf("k8s step3 put %d: %v", i, err)
		}
		kCurRV = K8sMetaString(kSec, "resourceVersion")
		kRevs[i], err = ParseRev(kCurRV)
		if err != nil {
			t.Fatalf("k8s parse rev %d: %v", i, err)
		}

		nSec, err = nc.Update(ctx, ns, nObj, secretEnvelope("s", nil, map[string]string{"v": val}, nUID, nCurRev))
		if err != nil {
			t.Fatalf("nayutar step3 put %d: %v", i, err)
		}
		_, nCurRev, _, _ = nayutarMeta(nSec)
		nRevs[i] = nCurRev
	}

	// Step 4: Catch-up List (no resourceVersion) so Nayutar's closed revision reaches the latest write.
	step4Ctx, step4Cancel := sim.WithTimeout(ctx, k8s.Clock(), 5*time.Second)
	defer step4Cancel()
	if _, _, err := k8s.List(step4Ctx, secBase, nil); err != nil {
		t.Fatalf("k8s step4 catch-up list: %v", err)
	}
	if _, err := nc.List(step4Ctx, ns, keyspace.CoreGroup, work.KindSecret, resource.ListOptions{}); err != nil {
		t.Fatalf("nayutar step4 catch-up list: %v", err)
	}

	// Step 5: In-window read after P = revs[n-2] must observe v=(n-1) without expiring.
	wantInWinVal := fmt.Sprintf("%d", updateCount-1)
	kInWinP := kRevs[updateCount-2]
	_, kInWinName, kInWinData, kInWinRev := readOneK8sSecretEvent(kInWinP, 5*time.Second, nil)
	if kInWinName != "s" || kInWinData["v"] != wantInWinVal {
		t.Fatalf("k8s step5 in-window event = (%q, %v), want (\"s\", v=%s)", kInWinName, kInWinData, wantInWinVal)
	}
	if err := CheckStrictIncrease(kInWinP, kInWinRev); err != nil {
		t.Fatalf("k8s step5 in-window rev: %v", err)
	}

	nInWinP := nRevs[updateCount-2]
	_, nInWinName, nInWinData, nInWinRev := readOneNayutarSecretEvent(nInWinP, 5*time.Second, map[string]bool{"s": true}, nil)
	if nInWinName != "s" || nInWinData["v"] != wantInWinVal {
		t.Fatalf("nayutar step5 in-window event = (%q, %v), want (\"s\", v=%s)", nInWinName, nInWinData, wantInWinVal)
	}
	if err := CheckStrictIncrease(nInWinP, nInWinRev); err != nil {
		t.Fatalf("nayutar step5 in-window rev: %v", err)
	}

	// Step 6 & 7: Wait (without requiring 410 in the predicate) until watching after X
	// terminates with a status error on each system.
	var kTermErr *K8sError
	if err := Eventually(ctx, k8s.Clock(), 25*time.Second, 1*time.Second, func(pctx context.Context) (bool, error) {
		wctx, wcancel := sim.WithTimeout(pctx, k8s.Clock(), 3*time.Second)
		defer wcancel()
		st, _, werr := k8s.WatchRaw(wctx, secBase, url.Values{
			"resourceVersion": {fmt.Sprintf("%d", kX)},
			"timeoutSeconds":  {"1"},
		})
		if werr != nil {
			var ke *K8sError
			if errors.As(werr, &ke) {
				kTermErr = ke
				return true, nil
			}
			return false, werr
		}
		defer func() { _ = st.Close() }()
		for {
			if _, ok := st.Next(); !ok {
				if serr := st.Err(); serr != nil {
					var ke *K8sError
					if errors.As(serr, &ke) {
						kTermErr = ke
						return true, nil
					}
					return false, serr
				}
				return false, nil
			}
		}
	}); err != nil || kTermErr == nil {
		t.Fatalf("k8s step7 watch(after=%d) did not terminate with status: %v", kX, err)
	}
	kTermCode := kTermErr.Status.Code
	if kTermCode == 0 {
		kTermCode = kTermErr.HTTPStatus
	}
	kNormErr := NormalizeK8sExpiryError(kTermCode, kTermErr.Status.Reason)

	var nTermErr *wire.Error
	if err := Eventually(ctx, k8s.Clock(), 25*time.Second, 1*time.Second, func(pctx context.Context) (bool, error) {
		wctx, wcancel := sim.WithTimeout(pctx, k8s.Clock(), 2*time.Second)
		defer wcancel()
		st, werr := nc.Watch(wctx, ns, keyspace.CoreGroup, work.KindSecret, wire.WatchOptions{
			FromRev: store.Rev(nX + 1),
		})
		if werr != nil {
			var we *wire.Error
			if errors.As(werr, &we) {
				nTermErr = we
				return true, nil
			}
			return false, werr
		}
		defer func() { _ = st.Close() }()
		for {
			if _, ok := st.Next(); !ok {
				if serr := st.Err(); serr != nil {
					var we *wire.Error
					if errors.As(serr, &we) {
						nTermErr = we
						return true, nil
					}
					return false, serr
				}
				return false, nil
			}
		}
	}); err != nil || nTermErr == nil {
		t.Fatalf("nayutar step7 watch(from=%d) did not terminate with status: %v", nX+1, err)
	}
	nNormErr := NormalizeNayutarExpiryError(nTermErr.Status, string(nTermErr.Kind))

	// Step 8: Re-List without resourceVersion, recording R > X and target object content.
	relistCtx, relistCancel := sim.WithTimeout(ctx, k8s.Clock(), 5*time.Second)
	defer relistCancel()
	kRelist, _, err := k8s.List(relistCtx, secBase, nil)
	if err != nil {
		t.Fatalf("k8s step8 relist: %v", err)
	}
	kR, err := ParseRev(K8sMetaString(kRelist, "resourceVersion"))
	if err != nil {
		t.Fatalf("k8s parse R: %v", err)
	}
	if err := CheckStrictIncrease(kX, kR); err != nil {
		t.Fatalf("k8s step8 R <= X: %v", err)
	}
	var kRelistData map[string]string
	var kRelistItemRV string
	if items, _ := kRelist["items"].([]any); len(items) > 0 {
		for _, it := range items {
			m, _ := it.(map[string]any)
			if K8sMetaString(m, "name") == "s" {
				// Ensure apiVersion/kind are present for k8smap.FromKRM (List items omit them).
				itemWithKind := maps.Clone(m)
				itemWithKind["apiVersion"] = "v1"
				itemWithKind["kind"] = "Secret"
				proj := projectK8sViaK8sMap(t, itemWithKind)
				kRelistData = nayutarSecretData(proj.Doc)
				kRelistItemRV = K8sMetaString(m, "resourceVersion")
			}
		}
	}
	if kRelistData == nil {
		t.Fatalf("k8s step8 relist missing secret \"s\"")
	}

	// Step 9 & 10 (Kubernetes): immediately watch after R, write v=(n+1), read 1 event.
	nextVal := fmt.Sprintf("%d", updateCount+1)
	kFirstType, kFirstName, kFirstData, kFirstRev := readOneK8sSecretEvent(kR, 10*time.Second, func() {
		kNextDoc := k8sSecretViaK8sMap(t, ns, secretEnvelope("s", nil, map[string]string{"v": nextVal}, "", 0))
		kNextDoc["metadata"].(map[string]any)["resourceVersion"] = kRelistItemRV
		if _, _, perr := k8s.Put(ctx, secBase+"/s", kNextDoc); perr != nil {
			t.Fatalf("k8s step10 put v=%s: %v", nextVal, perr)
		}
	})
	if err := CheckStrictIncrease(kR, kFirstRev); err != nil {
		t.Fatalf("k8s step10 firstEventRev <= R: %v", err)
	}
	if kFirstData["v"] != nextVal {
		t.Fatalf("k8s step10 first event data = %v, want v=%s", kFirstData, nextVal)
	}

	// Step 8, 9, 10 (Nayutar): re-List, immediately watch after R, write v=(n+1), read 1 event.
	nRelist, err := nc.List(relistCtx, ns, keyspace.CoreGroup, work.KindSecret, resource.ListOptions{})
	if err != nil {
		t.Fatalf("nayutar step8 relist: %v", err)
	}
	nR := int64(nRelist.Revision)
	if err := CheckStrictIncrease(nX, nR); err != nil {
		t.Fatalf("nayutar step8 R <= X: %v", err)
	}
	nSeen := make(map[string]bool, len(nRelist.Items))
	var nRelistData map[string]string
	var nRelistUID string
	var nRelistRev int64
	for _, it := range nRelist.Items {
		mObj, err := envelope.Object(it)
		if err != nil {
			t.Fatalf("envelope.Object(relist): %v", err)
		}
		nSeen[mObj.Name] = true
		if mObj.Name == "s" {
			nRelistData = nayutarSecretData(it)
			nRelistUID, nRelistRev, _, _ = nayutarMeta(it)
		}
	}
	if nRelistData == nil {
		t.Fatalf("nayutar step8 relist missing secret \"s\"")
	}
	nFirstType, nFirstName, nFirstData, nFirstRev := readOneNayutarSecretEvent(nR, 10*time.Second, nSeen, func() {
		if _, perr := nc.Update(ctx, ns, nObj, secretEnvelope("s", nil, map[string]string{"v": nextVal}, nRelistUID, nRelistRev)); perr != nil {
			t.Fatalf("nayutar step10 put v=%s: %v", nextVal, perr)
		}
	})
	if err := CheckStrictIncrease(nR, nFirstRev); err != nil {
		t.Fatalf("nayutar step10 firstEventRev <= R: %v", err)
	}
	if nFirstData["v"] != nextVal {
		t.Fatalf("nayutar step10 first event data = %v, want v=%s", nFirstData, nextVal)
	}

	kRes := CanonicalResult{
		Error:   &kNormErr,
		Object:  &CanonicalObject{Name: "s", Data: kRelistData},
		Objects: []CanonicalObject{{Name: kFirstName, Data: kFirstData}},
		Notes:   map[string]string{"firstEventType": string(kFirstType)},
	}
	nRes := CanonicalResult{
		Error:   &nNormErr,
		Object:  &CanonicalObject{Name: "s", Data: nRelistData},
		Objects: []CanonicalObject{{Name: nFirstName, Data: nFirstData}},
		Notes:   map[string]string{"firstEventType": string(nFirstType)},
	}
	if err := CompareEquiv("S05", kRes, nRes); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S06_MultiTenantNamespaceIsolation(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	nsA := newIsolatedNamespace(t, k8s, "s06a", nil)
	nsB := newIsolatedNamespace(t, k8s, "s06b", nil)
	nh.registerTenant(t, nsA)
	nh.registerTenant(t, nsB)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	// Create same-named ConfigMap in both namespaces/tenants with distinct values.
	if _, _, err := k8s.Create(ctx, "/api/v1/namespaces/"+nsA+"/configmaps", k8sConfigMap(nsA, "shared", map[string]string{"owner": "A"})); err != nil {
		t.Fatalf("k8s create A: %v", err)
	}
	if _, _, err := k8s.Create(ctx, "/api/v1/namespaces/"+nsB+"/configmaps", k8sConfigMap(nsB, "shared", map[string]string{"owner": "B"})); err != nil {
		t.Fatalf("k8s create B: %v", err)
	}
	if _, err := nc.Create(ctx, nsA, keyspace.CoreGroup, work.KindConfigMap, configMapEnvelope("shared", nil, map[string]string{"owner": "A"}, "", 0)); err != nil {
		t.Fatalf("nayutar create A: %v", err)
	}
	if _, err := nc.Create(ctx, nsB, keyspace.CoreGroup, work.KindConfigMap, configMapEnvelope("shared", nil, map[string]string{"owner": "B"}, "", 0)); err != nil {
		t.Fatalf("nayutar create B: %v", err)
	}

	kListA, _, err := k8s.List(ctx, "/api/v1/namespaces/"+nsA+"/configmaps", nil)
	if err != nil {
		t.Fatalf("k8s list A: %v", err)
	}
	var kRawA []CanonicalObject
	if items, ok := kListA["items"].([]any); ok {
		for _, it := range items {
			m, _ := it.(map[string]any)
			kRawA = append(kRawA, CanonicalObject{Name: K8sMetaString(m, "name"), Data: k8sConfigMapData(m)})
		}
	}
	kItemsA := ProjectK8sListObjects(kRawA)

	nListA, err := nc.List(ctx, nsA, keyspace.CoreGroup, work.KindConfigMap, resource.ListOptions{})
	if err != nil {
		t.Fatalf("nayutar list A: %v", err)
	}
	nRawA := make([]CanonicalObject, 0, len(nListA.Items))
	for _, it := range nListA.Items {
		obj, err := envelope.Object(it)
		if err != nil {
			t.Fatalf("envelope.Object: %v", err)
		}
		nRawA = append(nRawA, CanonicalObject{Name: obj.Name, Data: nayutarConfigMapData(it)})
	}
	nItemsA, err := ProjectNayutarListObjects(nRawA)
	if err != nil {
		t.Fatalf("ProjectNayutarListObjects: %v", err)
	}

	if err := CompareEquiv("S06",
		CanonicalResult{Status: "ok", Objects: kItemsA},
		CanonicalResult{Status: "ok", Objects: nItemsA},
	); err != nil {
		t.Fatal(err)
	}
}

// =============================================================================
// Domain 2: Resource Envelope, Generation, Status & Conditions (S07 - S12)
// =============================================================================

func TestK8sDiff_S07_CreateGenerationOneAndSpecBump(t *testing.T) {
	k8s := mustK8sClient(t)
	ensureDiffItemCRD(t, k8s)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s07", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	base := "/apis/" + diffCRDGroup + "/" + diffCRDVersion + "/namespaces/" + ns + "/" + diffCRDPlural
	kObj, _, err := k8s.Create(ctx, base, map[string]any{
		"apiVersion": diffCRDGroup + "/" + diffCRDVersion,
		"kind":       diffCRDKind,
		"metadata":   map[string]any{"name": "w1", "namespace": ns},
		"spec":       map[string]any{"replicas": 1, "image": "img:v1"},
	})
	if err != nil {
		t.Fatalf("k8s create: %v", err)
	}
	kGen1 := K8sMetaInt64(kObj, "generation")
	kObj["spec"] = map[string]any{"replicas": 2, "image": "img:v1"}
	kObj2, _, err := k8s.Put(ctx, base+"/w1", kObj)
	if err != nil {
		t.Fatalf("k8s update: %v", err)
	}
	kGen2 := K8sMetaInt64(kObj2, "generation")

	wObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w1"}
	nObj, err := nc.Create(ctx, ns, work.GroupWork, work.KindWorkload, workloadEnvelope("w1", nil, 1, "img:v1", "", 0))
	if err != nil {
		t.Fatalf("nayutar create: %v", err)
	}
	nUID, nRev, nGen1, _ := nayutarMeta(nObj)
	nObj2, err := nc.Update(ctx, ns, wObj, workloadEnvelope("w1", nil, 2, "img:v1", nUID, nRev))
	if err != nil {
		t.Fatalf("nayutar update: %v", err)
	}
	_, _, nGen2, _ := nayutarMeta(nObj2)

	if err := CompareEquiv("S07",
		CanonicalResult{Status: "ok", Counts: map[string]int64{"gen1": kGen1, "gen2": kGen2}},
		CanonicalResult{Status: "ok", Counts: map[string]int64{"gen1": nGen1, "gen2": nGen2}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S08_LabelsAndStatusKeepGeneration(t *testing.T) {
	k8s := mustK8sClient(t)
	ensureDiffItemCRD(t, k8s)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s08", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	base := "/apis/" + diffCRDGroup + "/" + diffCRDVersion + "/namespaces/" + ns + "/" + diffCRDPlural
	kObj, _, err := k8s.Create(ctx, base, map[string]any{
		"apiVersion": diffCRDGroup + "/" + diffCRDVersion,
		"kind":       diffCRDKind,
		"metadata":   map[string]any{"name": "w1", "namespace": ns},
		"spec":       map[string]any{"replicas": 1, "image": "img:v1"},
	})
	if err != nil {
		t.Fatalf("k8s create: %v", err)
	}
	kObj["metadata"].(map[string]any)["labels"] = map[string]string{"env": "prod"}
	kAfterLabel, _, err := k8s.Put(ctx, base+"/w1", kObj)
	if err != nil {
		t.Fatalf("k8s label update: %v", err)
	}
	kAfterLabel["status"] = map[string]any{"observedGeneration": 1, "phase": "ready"}
	kAfterStatus, _, err := k8s.Put(ctx, base+"/w1/status", kAfterLabel)
	if err != nil {
		t.Fatalf("k8s status update: %v", err)
	}

	wObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w1"}
	nObj, err := nc.Create(ctx, ns, work.GroupWork, work.KindWorkload, workloadEnvelope("w1", nil, 1, "img:v1", "", 0))
	if err != nil {
		t.Fatalf("nayutar create: %v", err)
	}
	nUID, nRev, _, _ := nayutarMeta(nObj)
	nAfterLabel, err := nc.Update(ctx, ns, wObj, workloadEnvelope("w1", map[string]string{"env": "prod"}, 1, "img:v1", nUID, nRev))
	if err != nil {
		t.Fatalf("nayutar label update: %v", err)
	}
	_, nRev2, nGenLabel, nLabels := nayutarMeta(nAfterLabel)
	stRec, err := work.EncodeWorkloadStatus(work.WorkloadStatus{
		ObservedGeneration: 1,
		DesiredUnits:       1,
		CurrentUnits:       1,
		ReadyUnits:         1,
	})
	if err != nil {
		t.Fatalf("EncodeWorkloadStatus: %v", err)
	}
	nStatusCand := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: metaRecord(work.GroupWork, work.KindWorkload, "w1", map[string]string{"env": "prod"}, nUID, nRev2)},
		{Key: "status", Value: stRec},
	}}
	nAfterStatus, err := nc.UpdateStatus(ctx, ns, wObj, nStatusCand)
	if err != nil {
		t.Fatalf("nayutar status update: %v", err)
	}
	_, _, nGenStatus, _ := nayutarMeta(nAfterStatus)

	if err := CompareEquiv("S08",
		CanonicalResult{
			Status: "ok",
			Counts: map[string]int64{
				"genAfterLabel":  K8sMetaInt64(kAfterLabel, "generation"),
				"genAfterStatus": K8sMetaInt64(kAfterStatus, "generation"),
			},
			Object: &CanonicalObject{Name: "w1", Labels: K8sMetaMap(kAfterLabel, "labels")},
		},
		CanonicalResult{
			Status: "ok",
			Counts: map[string]int64{
				"genAfterLabel":  nGenLabel,
				"genAfterStatus": nGenStatus,
			},
			Object: &CanonicalObject{Name: "w1", Labels: nLabels},
		},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S09_UIDImmutableAndOptimisticLockConflict(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s09", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	cmBase := "/api/v1/namespaces/" + ns + "/configmaps"
	nInitCand := configMapEnvelope("lock", nil, map[string]string{"k": "v1"}, "", 0)
	k1, _, err := k8s.Create(ctx, cmBase, k8sConfigMapViaK8sMap(t, ns, nInitCand))
	if err != nil {
		t.Fatalf("k8s create: %v", err)
	}
	kProj1 := projectK8sViaK8sMap(t, k1)
	kUID1, _, _, _ := nayutarMeta(kProj1.Doc)
	kStaleRV := K8sMetaString(k1, "resourceVersion")
	k1["data"] = map[string]string{"k": "v2"}
	k2, _, err := k8s.Put(ctx, cmBase+"/lock", k1)
	if err != nil {
		t.Fatalf("k8s update: %v", err)
	}
	kProj2 := projectK8sViaK8sMap(t, k2)
	kUID2, _, _, _ := nayutarMeta(kProj2.Doc)
	staleCopy := k8sConfigMapViaK8sMap(t, ns, configMapEnvelope("lock", nil, map[string]string{"k": "stale"}, "", 0))
	staleCopy["metadata"].(map[string]any)["resourceVersion"] = kStaleRV
	_, kConflictCode, kConflictErr := k8s.Put(ctx, cmBase+"/lock", staleCopy)
	if !IsK8sConflict(kConflictErr) {
		t.Fatalf("k8s stale put expected 409 Conflict, got code=%d err=%v", kConflictCode, kConflictErr)
	}

	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "lock"}
	n1, err := nc.Create(ctx, ns, keyspace.CoreGroup, work.KindConfigMap, nInitCand)
	if err != nil {
		t.Fatalf("nayutar create: %v", err)
	}
	nUID1, nStaleRev, _, _ := nayutarMeta(n1)
	n2, err := nc.Update(ctx, ns, obj, configMapEnvelope("lock", nil, map[string]string{"k": "v2"}, nUID1, nStaleRev))
	if err != nil {
		t.Fatalf("nayutar update: %v", err)
	}
	nUID2, _, _, _ := nayutarMeta(n2)
	_, nConflictErr := nc.Update(ctx, ns, obj, configMapEnvelope("lock", nil, map[string]string{"k": "stale"}, nUID1, nStaleRev))
	var we *wire.Error
	if !errors.As(nConflictErr, &we) || we.Status != http.StatusConflict {
		t.Fatalf("nayutar stale update expected 409 Conflict, got %v", nConflictErr)
	}

	kNorm := NewUIDNormalizer()
	nNorm := NewUIDNormalizer()
	if err := CompareEquiv("S09",
		CanonicalResult{
			Status:     "conflict",
			HTTPStatus: kConflictCode,
			Flags:      map[string]bool{"uidStable": kNorm.Normalize(kUID1) == kNorm.Normalize(kUID2)},
		},
		CanonicalResult{
			Status:     "conflict",
			HTTPStatus: we.Status,
			Flags:      map[string]bool{"uidStable": nNorm.Normalize(nUID1) == nNorm.Normalize(nUID2)},
		},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S10_IdempotentWritePreservesGeneration(t *testing.T) {
	k8s := mustK8sClient(t)
	ensureDiffItemCRD(t, k8s)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s10", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	base := "/apis/" + diffCRDGroup + "/" + diffCRDVersion + "/namespaces/" + ns + "/" + diffCRDPlural
	k1, _, err := k8s.Create(ctx, base, map[string]any{
		"apiVersion": diffCRDGroup + "/" + diffCRDVersion,
		"kind":       diffCRDKind,
		"metadata":   map[string]any{"name": "idem", "namespace": ns},
		"spec":       map[string]any{"replicas": 1, "image": "img:v1"},
	})
	if err != nil {
		t.Fatalf("k8s create: %v", err)
	}
	k2, _, err := k8s.Put(ctx, base+"/idem", k1)
	if err != nil {
		t.Fatalf("k8s idempotent put: %v", err)
	}

	wObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "idem"}
	n1, err := nc.Create(ctx, ns, work.GroupWork, work.KindWorkload, workloadEnvelope("idem", nil, 1, "img:v1", "", 0))
	if err != nil {
		t.Fatalf("nayutar create: %v", err)
	}
	nUID, nRev, nGen1, _ := nayutarMeta(n1)
	n2, err := nc.Update(ctx, ns, wObj, workloadEnvelope("idem", nil, 1, "img:v1", nUID, nRev))
	if err != nil {
		t.Fatalf("nayutar idempotent put: %v", err)
	}
	_, _, nGen2, _ := nayutarMeta(n2)

	if err := CompareEquiv("S10",
		CanonicalResult{Status: "ok", Counts: map[string]int64{"genBefore": K8sMetaInt64(k1, "generation"), "genAfter": K8sMetaInt64(k2, "generation")}},
		CanonicalResult{Status: "ok", Counts: map[string]int64{"genBefore": nGen1, "genAfter": nGen2}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S11_ConditionSinceTransition(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s11", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 30*time.Second)
	defer cancel()

	// Kubernetes: Deployment (replicas=0) transitions Progressing True -> (label no-op) -> Unknown (paused=true).
	depBase := "/apis/apps/v1/namespaces/" + ns + "/deployments"
	if _, _, err := k8s.Create(ctx, depBase, k8sDeployment(ns, "cond", 0, busyboxImage(), false, nil)); err != nil {
		t.Fatalf("k8s create deployment: %v", err)
	}
	var kT1 string
	if err := Eventually(ctx, k8s.Clock(), 15*time.Second, 200*time.Millisecond, func(pctx context.Context) (bool, error) {
		obj, _, err := k8s.Get(pctx, depBase+"/cond")
		if err != nil {
			return false, err
		}
		if K8sConditionStatus(obj, "Progressing") != "True" {
			return false, nil
		}
		kT1 = K8sConditionTimestamp(obj, "Progressing")
		return kT1 != "", nil
	}); err != nil {
		t.Fatalf("k8s wait initial Progressing=True: %v", err)
	}
	// Advance wall clock past 1-second RFC3339 granularity, perform label-only patch (no state change).
	if err := waitTick(ctx, k8s.Clock(), 1200*time.Millisecond); err != nil {
		t.Fatalf("wait tick: %v", err)
	}
	if _, _, err := k8s.Patch(ctx, depBase+"/cond", nil, ContentTypeMergePatch, map[string]any{
		"metadata": map[string]any{"labels": map[string]string{"touch": "1"}},
	}); err != nil {
		t.Fatalf("k8s label patch: %v", err)
	}
	kAfterSame, _, err := k8s.Get(ctx, depBase+"/cond")
	if err != nil {
		t.Fatalf("k8s get after label: %v", err)
	}
	kT2 := K8sConditionTimestamp(kAfterSame, "Progressing")

	// Flip spec.paused=true -> Progressing transitions True -> Unknown and updates lastTransitionTime.
	if _, _, err := k8s.Patch(ctx, depBase+"/cond", nil, ContentTypeMergePatch, map[string]any{
		"spec": map[string]any{"paused": true},
	}); err != nil {
		t.Fatalf("k8s pause patch: %v", err)
	}
	var kT3 string
	if err := Eventually(ctx, k8s.Clock(), 15*time.Second, 200*time.Millisecond, func(pctx context.Context) (bool, error) {
		obj, _, err := k8s.Get(pctx, depBase+"/cond")
		if err != nil {
			return false, err
		}
		if K8sConditionStatus(obj, "Progressing") != "Unknown" {
			return false, nil
		}
		kT3 = K8sConditionTimestamp(obj, "Progressing")
		return kT3 != "", nil
	}); err != nil {
		t.Fatalf("k8s wait Progressing=Unknown: %v", err)
	}

	// Nayutar: workload status condition Progressing true -> true (clock +2s) -> unknown (clock +2s).
	wObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "cond"}
	nW, err := nc.Create(ctx, ns, work.GroupWork, work.KindWorkload, workloadEnvelope("cond", nil, 0, busyboxImage(), "", 0))
	if err != nil {
		t.Fatalf("nayutar create: %v", err)
	}
	nUID, nRev, _, _ := nayutarMeta(nW)
	writeCond := func(state, reason string, rev int64) (string, int64) {
		stRec, err := work.EncodeWorkloadStatus(work.WorkloadStatus{
			ObservedGeneration: 1,
			Conditions: map[string]work.Condition{
				work.ConditionProgressing: {State: state, Reason: reason},
			},
		})
		if err != nil {
			t.Fatalf("encode status: %v", err)
		}
		updated, err := nc.UpdateStatus(ctx, ns, wObj, lkal.Record{Fields: []lkal.Field{
			{Key: "meta", Value: metaRecord(work.GroupWork, work.KindWorkload, "cond", nil, nUID, rev)},
			{Key: "status", Value: stRec},
		}})
		if err != nil {
			t.Fatalf("UpdateStatus(%s): %v", state, err)
		}
		_, nextRev, _, _ := nayutarMeta(updated)
		stVal, _ := recRecord(updated, "status")
		dec, err := work.DecodeWorkloadStatus(stVal)
		if err != nil {
			t.Fatalf("DecodeWorkloadStatus: %v", err)
		}
		return dec.Conditions[work.ConditionProgressing].Since, nextRev
	}
	nT1, nRev := writeCond("true", "NewReplicaSetAvailable", nRev)
	nh.clock.Advance(2 * time.Second)
	nT2, nRev := writeCond("true", "StillAvailable", nRev)
	nh.clock.Advance(2 * time.Second)
	nT3, _ := writeCond("unknown", "DeploymentPaused", nRev)

	pred := TimeChangePredicate{}
	kRes := CanonicalResult{
		Status: "ok",
		Notes: map[string]string{
			"t1": string(pred.Evaluate("", kT1)),
			"t2": string(pred.Evaluate(kT1, kT2)),
			"t3": string(pred.Evaluate(kT2, kT3)),
		},
	}
	nRes := CanonicalResult{
		Status: "ok",
		Notes: map[string]string{
			"t1": string(pred.Evaluate("", nT1)),
			"t2": string(pred.Evaluate(nT1, nT2)),
			"t3": string(pred.Evaluate(nT2, nT3)),
		},
	}
	if err := CompareEquiv("S11", kRes, nRes); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S12_ServerManagedFieldOnCreate_DivergeSpec(t *testing.T) {
	k8s := mustK8sClient(t)
	ensureDiffItemCRD(t, k8s)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s12", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	// Kubernetes: Create with status payload succeeds (201) and strips status.
	base := "/apis/" + diffCRDGroup + "/" + diffCRDVersion + "/namespaces/" + ns + "/" + diffCRDPlural
	kCreated, kCode, err := k8s.Create(ctx, base, map[string]any{
		"apiVersion": diffCRDGroup + "/" + diffCRDVersion,
		"kind":       diffCRDKind,
		"metadata":   map[string]any{"name": "smf", "namespace": ns},
		"spec":       map[string]any{"replicas": 1, "image": "img:v1"},
		"status":     map[string]any{"phase": "forged"},
	})
	if err != nil {
		t.Fatalf("k8s create with status unexpectedly failed: %v", err)
	}
	kHasStatus := K8sNestedString(kCreated, "status", "phase") != ""

	// Nayutar: Create with status payload is rejected with 403 Forbidden.
	stRec, _ := work.EncodeWorkloadStatus(work.WorkloadStatus{DesiredUnits: 1})
	badCand := workloadEnvelope("smf", nil, 1, "img:v1", "", 0)
	badCand.Fields = append(badCand.Fields, lkal.Field{Key: "status", Value: stRec})
	_, nErr := nc.Create(ctx, ns, work.GroupWork, work.KindWorkload, badCand)
	var we *wire.Error
	if !errors.As(nErr, &we) {
		t.Fatalf("nayutar create with status expected *wire.Error, got %v", nErr)
	}

	kGot := CanonicalResult{Status: "accepted-and-stripped", HTTPStatus: kCode, Flags: map[string]bool{"statusPresent": kHasStatus}}
	kWant := CanonicalResult{Status: "accepted-and-stripped", HTTPStatus: http.StatusCreated, Flags: map[string]bool{"statusPresent": false}}
	nGot := CanonicalResult{Status: "rejected", HTTPStatus: we.Status, Error: &CanonicalError{HTTPStatus: we.Status, Category: string(we.Kind)}}
	nWant := CanonicalResult{Status: "rejected", HTTPStatus: http.StatusForbidden, Error: &CanonicalError{HTTPStatus: http.StatusForbidden, Category: string(wire.KindForbidden)}}
	if err := CompareDivergeSpec("S12", kGot, kWant, nGot, nWant); err != nil {
		t.Fatal(err)
	}
}

// =============================================================================
// Domain 3: Leaf-Path Ownership vs Server-Side Apply (S13 - S18)
// =============================================================================

func TestK8sDiff_S13_TwoActorDisjointLeafCooperation(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s13", nil)
	nh.registerTenant(t, ns)
	alice := nh.clientFor("user:alice")
	bob := nh.clientFor("user:bob")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	cmPath := "/api/v1/namespaces/" + ns + "/configmaps/coop"
	if _, _, err := k8s.ServerSideApply(ctx, cmPath, "alice", false, k8sConfigMap(ns, "coop", map[string]string{"a": "1"})); err != nil {
		t.Fatalf("k8s ssa alice: %v", err)
	}
	kFinal, _, err := k8s.ServerSideApply(ctx, cmPath, "bob", false, k8sConfigMap(ns, "coop", map[string]string{"b": "2"}))
	if err != nil {
		t.Fatalf("k8s ssa bob: %v", err)
	}

	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "coop"}
	if _, err := alice.Apply(ctx, ns, obj, configMapEnvelope("coop", nil, map[string]string{"a": "1"}, "", 0), resource.ApplyOptions{}); err != nil {
		t.Fatalf("nayutar apply alice: %v", err)
	}
	nResObj, err := bob.Apply(ctx, ns, obj, configMapEnvelope("coop", nil, map[string]string{"b": "2"}, "", 0), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("nayutar apply bob: %v", err)
	}

	if err := CompareEquiv("S13",
		CanonicalResult{Status: "ok", Object: &CanonicalObject{Name: "coop", Data: k8sConfigMapData(kFinal)}},
		CanonicalResult{Status: "ok", Object: &CanonicalObject{Name: "coop", Data: nayutarConfigMapData(nResObj.Object)}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S14_ForeignOwnedLeafDifferentValueConflict(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s14", nil)
	nh.registerTenant(t, ns)
	alice := nh.clientFor("user:alice")
	bob := nh.clientFor("user:bob")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	cmPath := "/api/v1/namespaces/" + ns + "/configmaps/conf"
	if _, _, err := k8s.ServerSideApply(ctx, cmPath, "alice", false, k8sConfigMap(ns, "conf", map[string]string{"shared": "v1"})); err != nil {
		t.Fatalf("k8s ssa alice: %v", err)
	}
	_, kCode, kErr := k8s.ServerSideApply(ctx, cmPath, "bob", false, k8sConfigMap(ns, "conf", map[string]string{"shared": "v2"}))
	if !IsK8sConflict(kErr) {
		t.Fatalf("k8s ssa bob expected 409 conflict, got code=%d err=%v", kCode, kErr)
	}
	kRead, _, err := k8s.Get(ctx, cmPath)
	if err != nil {
		t.Fatalf("k8s get: %v", err)
	}

	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "conf"}
	if _, err := alice.Apply(ctx, ns, obj, configMapEnvelope("conf", nil, map[string]string{"shared": "v1"}, "", 0), resource.ApplyOptions{}); err != nil {
		t.Fatalf("nayutar apply alice: %v", err)
	}
	_, nErr := bob.Apply(ctx, ns, obj, configMapEnvelope("conf", nil, map[string]string{"shared": "v2"}, "", 0), resource.ApplyOptions{})
	var we *wire.Error
	if !errors.As(nErr, &we) || we.Status != http.StatusConflict {
		t.Fatalf("nayutar apply bob expected 409 conflict, got %v", nErr)
	}
	nRead, err := alice.Get(ctx, ns, obj, 0)
	if err != nil {
		t.Fatalf("nayutar get: %v", err)
	}

	if err := CompareEquiv("S14",
		CanonicalResult{Status: "conflict", HTTPStatus: kCode, Object: &CanonicalObject{Name: "conf", Data: k8sConfigMapData(kRead)}},
		CanonicalResult{Status: "conflict", HTTPStatus: we.Status, Object: &CanonicalObject{Name: "conf", Data: nayutarConfigMapData(nRead)}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S15_ForeignOwnedLeafSameValue_DivergeSpec(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s15", nil)
	nh.registerTenant(t, ns)
	alice := nh.clientFor("user:alice")
	bob := nh.clientFor("user:bob")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	// Kubernetes SSA: second manager applying the identical value succeeds (200) and shares ownership.
	cmPath := "/api/v1/namespaces/" + ns + "/configmaps/same"
	if _, _, err := k8s.ServerSideApply(ctx, cmPath, "alice", false, k8sConfigMap(ns, "same", map[string]string{"shared": "v1"})); err != nil {
		t.Fatalf("k8s ssa alice: %v", err)
	}
	_, kCode, err := k8s.ServerSideApply(ctx, cmPath, "bob", false, k8sConfigMap(ns, "same", map[string]string{"shared": "v1"}))
	if err != nil {
		t.Fatalf("k8s ssa bob same value: %v", err)
	}

	// Nayutar kisage: single-owner invariant rejects foreign-owned leaf even with identical value (409 K201).
	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "same"}
	if _, err := alice.Apply(ctx, ns, obj, configMapEnvelope("same", nil, map[string]string{"shared": "v1"}, "", 0), resource.ApplyOptions{}); err != nil {
		t.Fatalf("nayutar apply alice: %v", err)
	}
	_, nErr := bob.Apply(ctx, ns, obj, configMapEnvelope("same", nil, map[string]string{"shared": "v1"}, "", 0), resource.ApplyOptions{})
	var we *wire.Error
	if !errors.As(nErr, &we) {
		t.Fatalf("nayutar apply bob expected *wire.Error, got %v", nErr)
	}

	if err := CompareDivergeSpec("S15",
		CanonicalResult{Status: "shared-owner", HTTPStatus: kCode},
		CanonicalResult{Status: "shared-owner", HTTPStatus: http.StatusOK},
		CanonicalResult{Status: "single-owner-conflict", HTTPStatus: we.Status, Error: &CanonicalError{HTTPStatus: we.Status, Code: string(we.Code)}},
		CanonicalResult{Status: "single-owner-conflict", HTTPStatus: http.StatusConflict, Error: &CanonicalError{HTTPStatus: http.StatusConflict, Code: string(ownership.CodeOwnershipConflict)}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S16_OmittedFieldApplyVsPrune_DivergeSpec(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s16", nil)
	nh.registerTenant(t, ns)
	alice := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	// Kubernetes SSA: omitting b from alice's declaration deletes b immediately.
	cmPath := "/api/v1/namespaces/" + ns + "/configmaps/omit"
	if _, _, err := k8s.ServerSideApply(ctx, cmPath, "alice", false, k8sConfigMap(ns, "omit", map[string]string{"a": "1", "b": "2"})); err != nil {
		t.Fatalf("k8s ssa 1: %v", err)
	}
	kAfterOmit, _, err := k8s.ServerSideApply(ctx, cmPath, "alice", false, k8sConfigMap(ns, "omit", map[string]string{"a": "1"}))
	if err != nil {
		t.Fatalf("k8s ssa 2: %v", err)
	}

	// Nayutar: Apply preserves omitted b; explicit Prune deletes b.
	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "omit"}
	if _, err := alice.Apply(ctx, ns, obj, configMapEnvelope("omit", nil, map[string]string{"a": "1", "b": "2"}, "", 0), resource.ApplyOptions{}); err != nil {
		t.Fatalf("nayutar apply 1: %v", err)
	}
	nAfterApply, err := alice.Apply(ctx, ns, obj, configMapEnvelope("omit", nil, map[string]string{"a": "1"}, "", 0), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("nayutar apply 2: %v", err)
	}
	nAfterPrune, err := alice.Prune(ctx, ns, obj, configMapEnvelope("omit", nil, map[string]string{"a": "1"}, "", 0), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("nayutar prune: %v", err)
	}

	if err := CompareDivergeSpec("S16",
		CanonicalResult{Status: "deleted-on-apply", Object: &CanonicalObject{Name: "omit", Data: k8sConfigMapData(kAfterOmit)}},
		CanonicalResult{Status: "deleted-on-apply", Object: &CanonicalObject{Name: "omit", Data: map[string]string{"a": "1"}}},
		CanonicalResult{
			Status: "preserved-until-prune",
			Objects: []CanonicalObject{
				{Name: "after-apply", Data: nayutarConfigMapData(nAfterApply.Object)},
				{Name: "after-prune", Data: nayutarConfigMapData(nAfterPrune.Object)},
			},
		},
		CanonicalResult{
			Status: "preserved-until-prune",
			Objects: []CanonicalObject{
				{Name: "after-apply", Data: map[string]string{"a": "1", "b": "2"}},
				{Name: "after-prune", Data: map[string]string{"a": "1"}},
			},
		},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S17_ForceTakeoverVsExplicitReleaseAdopt_DivergeSpec(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s17", nil)
	nh.registerTenant(t, ns)
	alice := nh.clientFor("user:alice")
	bob := nh.clientFor("user:bob")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	// Kubernetes SSA: force=true transfers ownership unilaterally in 1 call.
	cmPath := "/api/v1/namespaces/" + ns + "/configmaps/takeover"
	if _, _, err := k8s.ServerSideApply(ctx, cmPath, "alice", false, k8sConfigMap(ns, "takeover", map[string]string{"k": "v1"})); err != nil {
		t.Fatalf("k8s ssa alice: %v", err)
	}
	kForced, kCode, err := k8s.ServerSideApply(ctx, cmPath, "bob", true, k8sConfigMap(ns, "takeover", map[string]string{"k": "v2"}))
	if err != nil {
		t.Fatalf("k8s ssa bob force: %v", err)
	}

	// Nayutar: no force flag; bob is blocked (K201) until alice Releases and bob Adopts + Applies.
	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "takeover"}
	if _, err := alice.Apply(ctx, ns, obj, configMapEnvelope("takeover", nil, map[string]string{"k": "v1"}, "", 0), resource.ApplyOptions{}); err != nil {
		t.Fatalf("nayutar apply alice: %v", err)
	}
	_, nBlockedErr := bob.Apply(ctx, ns, obj, configMapEnvelope("takeover", nil, map[string]string{"k": "v2"}, "", 0), resource.ApplyOptions{})
	var blockedWE *wire.Error
	if !errors.As(nBlockedErr, &blockedWE) || blockedWE.Code != ownership.CodeOwnershipConflict {
		t.Fatalf("nayutar bob apply expected K201, got %v", nBlockedErr)
	}
	exp1, err := alice.Explain(ctx, ns, obj, 0)
	if err != nil {
		t.Fatalf("explain 1: %v", err)
	}
	var leafTok string
	for _, lf := range exp1.Leaves {
		if lf.Path.String() == "spec/data/k" {
			leafTok = lf.Expect
		}
	}
	if leafTok == "" {
		t.Fatalf("missing expect token for spec/data/k in %+v", exp1.Leaves)
	}
	exp2, err := alice.Release(ctx, ns, obj, resource.ResolveOptions{
		Path:             "spec/data/k",
		Expect:           leafTok,
		ExpectedOwnerRev: store.Rev(exp1.OwnerRevision),
	})
	if err != nil {
		t.Fatalf("alice release: %v", err)
	}
	var leafTok2 string
	for _, lf := range exp2.Leaves {
		if lf.Path.String() == "spec/data/k" {
			leafTok2 = lf.Expect
		}
	}
	if _, err := bob.Adopt(ctx, ns, obj, resource.ResolveOptions{
		Path:             "spec/data/k",
		Expect:           leafTok2,
		ExpectedOwnerRev: store.Rev(exp2.OwnerRevision),
	}); err != nil {
		t.Fatalf("bob adopt: %v", err)
	}
	nFinal, err := bob.Apply(ctx, ns, obj, configMapEnvelope("takeover", nil, map[string]string{"k": "v2"}, "", 0), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("bob apply after adopt: %v", err)
	}

	if err := CompareDivergeSpec("S17",
		CanonicalResult{Status: "force-takeover", HTTPStatus: kCode, Object: &CanonicalObject{Name: "takeover", Data: k8sConfigMapData(kForced)}},
		CanonicalResult{Status: "force-takeover", HTTPStatus: http.StatusOK, Object: &CanonicalObject{Name: "takeover", Data: map[string]string{"k": "v2"}}},
		CanonicalResult{Status: "release-adopt-handoff", Flags: map[string]bool{"blockedBeforeRelease": true}, Object: &CanonicalObject{Name: "takeover", Data: nayutarConfigMapData(nFinal.Object)}},
		CanonicalResult{Status: "release-adopt-handoff", Flags: map[string]bool{"blockedBeforeRelease": true}, Object: &CanonicalObject{Name: "takeover", Data: map[string]string{"k": "v2"}}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S18_OwnershipMetadataStorageLocation_DivergeSpec(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s18", nil)
	nh.registerTenant(t, ns)
	alice := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	cmPath := "/api/v1/namespaces/" + ns + "/configmaps/loc"
	kObj, _, err := k8s.ServerSideApply(ctx, cmPath, "alice", false, k8sConfigMap(ns, "loc", map[string]string{"k": "v"}))
	if err != nil {
		t.Fatalf("k8s ssa: %v", err)
	}
	mf, hasMF := K8sNested(kObj, "metadata", "managedFields")
	mfList, _ := mf.([]any)

	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "loc"}
	if _, err := alice.Apply(ctx, ns, obj, configMapEnvelope("loc", nil, map[string]string{"k": "v"}, "", 0), resource.ApplyOptions{}); err != nil {
		t.Fatalf("nayutar apply: %v", err)
	}
	nObj, err := alice.Get(ctx, ns, obj, 0)
	if err != nil {
		t.Fatalf("nayutar get: %v", err)
	}
	metaRec, _ := recRecord(nObj, "meta")
	_, hasEmbeddedMF := recField(metaRec, "managedFields")
	exp, err := alice.Explain(ctx, ns, obj, 0)
	if err != nil {
		t.Fatalf("nayutar explain: %v", err)
	}

	if err := CompareDivergeSpec("S18",
		CanonicalResult{Status: "embedded-managedFields", Flags: map[string]bool{"embedded": hasMF && len(mfList) > 0}},
		CanonicalResult{Status: "embedded-managedFields", Flags: map[string]bool{"embedded": true}},
		CanonicalResult{Status: "out-of-band-explain", Flags: map[string]bool{"embedded": hasEmbeddedMF, "outOfBandExplain": len(exp.Leaves) > 0}},
		CanonicalResult{Status: "out-of-band-explain", Flags: map[string]bool{"embedded": false, "outOfBandExplain": true}},
	); err != nil {
		t.Fatal(err)
	}
}

// =============================================================================
// Domain 4: Ordered Record Sets & Patch / Diff (S19 - S22)
// =============================================================================

func k8sPodTemplateEnv(ns, name string, envs [][2]string) map[string]any {
	list := make([]map[string]any, len(envs))
	for i, kv := range envs {
		list[i] = map[string]any{"name": kv[0], "value": kv[1]}
	}
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "PodTemplate",
		"metadata":   map[string]any{"name": name, "namespace": ns},
		"template": map[string]any{
			"spec": map[string]any{
				"containers": []map[string]any{
					{
						"name":  "app",
						"image": busyboxImage(),
						"env":   list,
					},
				},
			},
		},
	}
}

func extractK8sPodTemplateEnv(obj map[string]any) ([]string, map[string]string) {
	v, ok := K8sNested(obj, "template", "spec", "containers")
	if !ok {
		return nil, nil
	}
	cs, _ := v.([]any)
	if len(cs) == 0 {
		return nil, nil
	}
	c0, _ := cs[0].(map[string]any)
	rawEnv, _ := c0["env"].([]any)
	keys := make([]string, 0, len(rawEnv))
	vals := make(map[string]string, len(rawEnv))
	for _, it := range rawEnv {
		m, _ := it.(map[string]any)
		k, _ := m["name"].(string)
		val, _ := m["value"].(string)
		keys = append(keys, k)
		vals[k] = val
	}
	return keys, vals
}

func entryListEnvelope(name string, items []orderedset.Item, uid string, rev int64) lkal.Record {
	setRec, err := orderedset.FromItems(items)
	if err != nil {
		panic(err)
	}
	return lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: metaRecord(orderedGroup, orderedKind, name, nil, uid, rev)},
		{Key: "spec", Value: lkal.Record{Fields: []lkal.Field{{Key: "items", Value: setRec}}}},
	}}
}

func extractNayutarEntries(rec lkal.Record) ([]string, map[string]string, error) {
	spec, _ := recRecord(rec, "spec")
	itemsRec, _ := recRecord(spec, "items")
	entries, err := orderedset.Entries(itemsRec)
	if err != nil {
		return nil, nil, err
	}
	keys := make([]string, 0, len(entries))
	vals := make(map[string]string, len(entries))
	for _, e := range entries {
		keys = append(keys, e.Key)
		vals[e.Key] = recString(e.Value, "value")
	}
	return keys, vals, nil
}

func TestK8sDiff_S19_OrderedSetAddUpdateDeleteOrder(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s19", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	// Start [a=1, b=2], add c=3, update b=22, delete a -> [b=22, c=3].
	ptBase := "/api/v1/namespaces/" + ns + "/podtemplates"
	if _, _, err := k8s.Create(ctx, ptBase, k8sPodTemplateEnv(ns, "os1", [][2]string{{"a", "1"}, {"b", "2"}})); err != nil {
		t.Fatalf("k8s create podtemplate: %v", err)
	}
	kUpdated, _, err := k8s.Patch(ctx, ptBase+"/os1", nil, ContentTypeJSONPatch, []map[string]any{
		{"op": "add", "path": "/template/spec/containers/0/env/-", "value": map[string]any{"name": "c", "value": "3"}},
		{"op": "replace", "path": "/template/spec/containers/0/env/1/value", "value": "22"},
		{"op": "remove", "path": "/template/spec/containers/0/env/0"},
	})
	if err != nil {
		t.Fatalf("k8s json patch: %v", err)
	}
	kKeys, kVals := extractK8sPodTemplateEnv(kUpdated)

	obj := keyspace.Object{Group: orderedGroup, Kind: orderedKind, Name: "os1"}
	n1, err := nc.Create(ctx, ns, orderedGroup, orderedKind, entryListEnvelope("os1", []orderedset.Item{
		{Key: "a", Value: lkal.Record{Fields: []lkal.Field{{Key: "value", Value: lkal.String("1")}}}},
		{Key: "b", Value: lkal.Record{Fields: []lkal.Field{{Key: "value", Value: lkal.String("2")}}}},
	}, "", 0))
	if err != nil {
		t.Fatalf("nayutar create: %v", err)
	}
	_, rev, _, _ := nayutarMeta(n1)
	n2, err := nc.Patch(ctx, ns, obj, []patch.Op{
		{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(rev)},
		{Kind: patch.OpSet, Path: "spec/items/c", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "order", Value: lkal.Int(30)},
			{Key: "value", Value: lkal.String("3")},
		}}},
		{Kind: patch.OpSet, Path: "spec/items/b/value", Value: lkal.String("22")},
		{Kind: patch.OpDel, Path: "spec/items/a"},
	})
	if err != nil {
		t.Fatalf("nayutar patch: %v", err)
	}
	nKeys, nVals, err := extractNayutarEntries(n2)
	if err != nil {
		t.Fatalf("extractNayutarEntries: %v", err)
	}

	if err := CompareEquiv("S19",
		CanonicalResult{Status: "ok", Object: &CanonicalObject{Name: "os1", OrderedKeys: kKeys, Data: kVals}},
		CanonicalResult{Status: "ok", Object: &CanonicalObject{Name: "os1", OrderedKeys: nKeys, Data: nVals}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S20_OrderedSetReorderEntries(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s20", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	// Start [a=1, b=2, c=3], move c before a -> [c=3, a=1, b=2].
	ptBase := "/api/v1/namespaces/" + ns + "/podtemplates"
	k1, _, err := k8s.Create(ctx, ptBase, k8sPodTemplateEnv(ns, "os2", [][2]string{{"a", "1"}, {"b", "2"}, {"c", "3"}}))
	if err != nil {
		t.Fatalf("k8s create: %v", err)
	}
	k1["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)["env"] = []map[string]any{
		{"name": "c", "value": "3"},
		{"name": "a", "value": "1"},
		{"name": "b", "value": "2"},
	}
	k2, _, err := k8s.Put(ctx, ptBase+"/os2", k1)
	if err != nil {
		t.Fatalf("k8s reorder put: %v", err)
	}
	kKeys, kVals := extractK8sPodTemplateEnv(k2)

	obj := keyspace.Object{Group: orderedGroup, Kind: orderedKind, Name: "os2"}
	n1, err := nc.Create(ctx, ns, orderedGroup, orderedKind, entryListEnvelope("os2", []orderedset.Item{
		{Key: "a", Value: lkal.Record{Fields: []lkal.Field{{Key: "value", Value: lkal.String("1")}}}},
		{Key: "b", Value: lkal.Record{Fields: []lkal.Field{{Key: "value", Value: lkal.String("2")}}}},
		{Key: "c", Value: lkal.Record{Fields: []lkal.Field{{Key: "value", Value: lkal.String("3")}}}},
	}, "", 0))
	if err != nil {
		t.Fatalf("nayutar create: %v", err)
	}
	_, rev, _, _ := nayutarMeta(n1)
	// Move c before a (order 10) by setting c.order = 5.
	n2, err := nc.Patch(ctx, ns, obj, []patch.Op{
		{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(rev)},
		{Kind: patch.OpSet, Path: "spec/items/c/order", Value: lkal.Int(5)},
	})
	if err != nil {
		t.Fatalf("nayutar reorder patch: %v", err)
	}
	nKeys, nVals, err := extractNayutarEntries(n2)
	if err != nil {
		t.Fatalf("extractNayutarEntries: %v", err)
	}

	if err := CompareEquiv("S20",
		CanonicalResult{Status: "ok", Object: &CanonicalObject{Name: "os2", OrderedKeys: kKeys, Data: kVals}},
		CanonicalResult{Status: "ok", Object: &CanonicalObject{Name: "os2", OrderedKeys: nKeys, Data: nVals}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S21_ConditionalPatchTestConflict(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s21", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	cmBase := "/api/v1/namespaces/" + ns + "/configmaps"
	if _, _, err := k8s.Create(ctx, cmBase, k8sConfigMap(ns, "ptest", map[string]string{"k": "actual"})); err != nil {
		t.Fatalf("k8s create: %v", err)
	}
	_, _, kPatchErr := k8s.Patch(ctx, cmBase+"/ptest", nil, ContentTypeJSONPatch, []map[string]any{
		{"op": "test", "path": "/data/k", "value": "wrong"},
		{"op": "replace", "path": "/data/k", "value": "mutated"},
	})
	kRead, _, err := k8s.Get(ctx, cmBase+"/ptest")
	if err != nil {
		t.Fatalf("k8s get: %v", err)
	}

	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "ptest"}
	if _, err := nc.Create(ctx, ns, keyspace.CoreGroup, work.KindConfigMap, configMapEnvelope("ptest", nil, map[string]string{"k": "actual"}, "", 0)); err != nil {
		t.Fatalf("nayutar create: %v", err)
	}
	_, nPatchErr := nc.Patch(ctx, ns, obj, []patch.Op{
		{Kind: patch.OpTest, Path: "spec/data/k", Value: lkal.String("wrong")},
		{Kind: patch.OpSet, Path: "spec/data/k", Value: lkal.String("mutated")},
	})
	nRead, err := nc.Get(ctx, ns, obj, 0)
	if err != nil {
		t.Fatalf("nayutar get: %v", err)
	}

	if err := CompareEquiv("S21",
		CanonicalResult{
			Status: "rejected",
			Flags:  map[string]bool{"rejected": kPatchErr != nil},
			Object: &CanonicalObject{Name: "ptest", Data: k8sConfigMapData(kRead)},
		},
		CanonicalResult{
			Status: "rejected",
			Flags:  map[string]bool{"rejected": errors.Is(nPatchErr, wire.ErrConflict)},
			Object: &CanonicalObject{Name: "ptest", Data: nayutarConfigMapData(nRead)},
		},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S22_EmptyPatchDiffIdempotence(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s22", nil)
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 20*time.Second)
	defer cancel()

	cmBase := "/api/v1/namespaces/" + ns + "/configmaps"
	if _, _, err := k8s.Create(ctx, cmBase, k8sConfigMap(ns, "empty", map[string]string{"k": "v1"})); err != nil {
		t.Fatalf("k8s create: %v", err)
	}
	kAfter, kCode, err := k8s.Patch(ctx, cmBase+"/empty", nil, ContentTypeJSONPatch, []map[string]any{})
	if err != nil {
		t.Fatalf("k8s empty json patch: %v", err)
	}

	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindConfigMap, Name: "empty"}
	n1, err := nc.Create(ctx, ns, keyspace.CoreGroup, work.KindConfigMap, configMapEnvelope("empty", nil, map[string]string{"k": "v1"}, "", 0))
	if err != nil {
		t.Fatalf("nayutar create: %v", err)
	}
	ops, err := patch.Diff(n1, n1)
	if err != nil {
		t.Fatalf("patch.Diff: %v", err)
	}
	if len(ops) != 0 {
		t.Fatalf("patch.Diff(doc, doc) = %v, want empty", ops)
	}
	nAfter, err := nc.Patch(ctx, ns, obj, ops)
	if err != nil {
		t.Fatalf("nayutar empty patch: %v", err)
	}

	if err := CompareEquiv("S22",
		CanonicalResult{Status: "ok", HTTPStatus: kCode, Object: &CanonicalObject{Name: "empty", Data: k8sConfigMapData(kAfter)}},
		CanonicalResult{Status: "ok", HTTPStatus: http.StatusOK, Object: &CanonicalObject{Name: "empty", Data: nayutarConfigMapData(nAfter)}},
	); err != nil {
		t.Fatal(err)
	}
}

// =============================================================================
// Domain 5: Default-Deny Network Policy (S23 - S28)
// =============================================================================

type netpolPod struct {
	ns   string
	name string
	ip   string
}

func startEchoPod(t *testing.T, k8s *K8sClient, ctx context.Context, ns, name string, ports []int) netpolPod {
	t.Helper()
	var cmds []string
	for _, p := range ports {
		cmds = append(cmds, fmt.Sprintf("nc -lk -p %d -e echo ok &", p))
	}
	cmds = append(cmds, "wait")
	_, _, err := k8s.Create(ctx, "/api/v1/namespaces/"+ns+"/pods", map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata": map[string]any{
			"name":      name,
			"namespace": ns,
			"labels":    map[string]string{"app": name},
		},
		"spec": map[string]any{
			"containers": []map[string]any{
				{
					"name":            "net",
					"image":           busyboxImage(),
					"imagePullPolicy": "IfNotPresent",
					"command":         []string{"sh", "-c", strings.Join(cmds, " ")},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("create pod %s/%s: %v", ns, name, err)
	}
	ip, err := k8s.WaitPodReadyWithIP(ctx, ns, name, 45*time.Second)
	if err != nil {
		t.Fatalf("wait pod %s/%s: %v", ns, name, err)
	}
	return netpolPod{ns: ns, name: name, ip: ip}
}

const netpolControlPort = 9099

// startUnrestrictedControlPod starts an echo pod in a policy-free namespace and
// verifies its listener is reachable before it is used for per-pod negative-control
// barriers (ADR 0075).
func startUnrestrictedControlPod(t *testing.T, k8s *K8sClient, ctx context.Context, prefix string) netpolPod {
	t.Helper()
	nsCtrl := newIsolatedNamespace(t, k8s, prefix, nil)
	ctrl := startEchoPod(t, k8s, ctx, nsCtrl, "ctrl", []int{netpolControlPort})
	if err := k8s.WaitNetworkPolicyReady(ctx, nsCtrl, ctrl.name, ctrl.ip, netpolControlPort, 15*time.Second); err != nil {
		t.Fatalf("unrestricted control listener %s/%s:%d not reachable: %v", nsCtrl, ctrl.name, netpolControlPort, err)
	}
	return ctrl
}

func installControlPathRule(t *testing.T, k8s *K8sClient, ctx context.Context, ns string, controlPort int) {
	t.Helper()
	_, _, err := k8s.Create(ctx, "/apis/networking.k8s.io/v1/namespaces/"+ns+"/networkpolicies", map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   map[string]any{"name": "allow-control-probe", "namespace": ns},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []string{"Ingress", "Egress"},
			"ingress": []map[string]any{
				{
					"from":  []map[string]any{{"podSelector": map[string]any{}}},
					"ports": []map[string]any{{"protocol": "TCP", "port": controlPort}},
				},
			},
			"egress": []map[string]any{
				{
					"to":    []map[string]any{{"podSelector": map[string]any{}}},
					"ports": []map[string]any{{"protocol": "TCP", "port": controlPort}},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("install control probe policy in %s: %v", ns, err)
	}
}

func evalNayutarTCP(t *testing.T, bundle netpol.PolicyBundle, srcIP, dstIP string, port int, cs netpol.ConnState) bool {
	t.Helper()
	cp, cerr := netpol.Compile(bundle)
	if cerr != nil {
		t.Fatalf("netpol.Compile: %v", cerr)
	}
	return netpol.Evaluate(cp, netpol.Packet{
		Family:    netpol.FamilyIPv4,
		SrcLo:     ipv4Lo(srcIP),
		DstLo:     ipv4Lo(dstIP),
		Protocol:  netpol.PacketProtoTCP,
		DstPort:   port,
		ConnState: cs,
	}) == netpol.VerdictAccept
}

func TestK8sDiff_S23_IntraTenantAllowedUnderBaseline(t *testing.T) {
	k8s := mustK8sClient(t)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 90*time.Second)
	defer cancel()

	nsA := newIsolatedNamespace(t, k8s, "s23a", nil)
	nsB := newIsolatedNamespace(t, k8s, "s23b", nil)
	if err := k8s.ApplyDefaultDenyAll(ctx, nsA); err != nil {
		t.Fatalf("default-deny nsA: %v", err)
	}
	if err := k8s.ApplyDefaultDenyAll(ctx, nsB); err != nil {
		t.Fatalf("default-deny nsB: %v", err)
	}
	// Allow intra-namespace traffic in nsA (models Nayutar IntraTenantAllow).
	if _, _, err := k8s.Create(ctx, "/apis/networking.k8s.io/v1/namespaces/"+nsA+"/networkpolicies", map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   map[string]any{"name": "intra-allow", "namespace": nsA},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []string{"Ingress", "Egress"},
			"ingress":     []map[string]any{{"from": []map[string]any{{"podSelector": map[string]any{}}}}},
			"egress":      []map[string]any{{"to": []map[string]any{{"podSelector": map[string]any{}}}}},
		},
	}); err != nil {
		t.Fatalf("intra-allow nsA: %v", err)
	}

	a1 := startEchoPod(t, k8s, ctx, nsA, "a1", []int{8080})
	a2 := startEchoPod(t, k8s, ctx, nsA, "a2", []int{8080})
	b1 := startEchoPod(t, k8s, ctx, nsB, "b1", []int{8080})
	ctrl := startUnrestrictedControlPod(t, k8s, ctx, "s23c")

	// Positive-control barrier: prove intra-tenant path works before asserting cross-tenant drop.
	if err := k8s.WaitNetworkPolicyReady(ctx, nsA, a1.name, a2.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("positive-control barrier: %v", err)
	}
	// Per-pod negative-control barriers (ADR 0075): prove both a1 egress and b1 ingress are enforced.
	if err := k8s.WaitNetworkPolicyDenied(ctx, nsA, a1.name, ctrl.ip, netpolControlPort, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier a1 egress: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, ctrl.ns, ctrl.name, b1.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier b1 ingress: %v", err)
	}
	kIntra, err := k8s.ProbeTCPFromPod(ctx, nsA, a1.name, a2.ip, 8080)
	if err != nil {
		t.Fatalf("probe intra: %v", err)
	}
	if err := k8s.AssertNetworkPolicyDeniedConsistently(ctx, nsA, a1.name, b1.ip, 8080); err != nil {
		t.Fatalf("consistent deny cross: %v", err)
	}
	kCross := false

	bundle := netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{Tenant: "ta", IntraTenant: netpol.IntraTenantAllow, CIDRs: []netpol.Prefix{mustParsePrefix(t, "10.200.1.0/24")}},
			{Tenant: "tb", IntraTenant: netpol.IntraTenantAllow, CIDRs: []netpol.Prefix{mustParsePrefix(t, "10.200.2.0/24")}},
		},
	}
	nIntra := evalNayutarTCP(t, bundle, "10.200.1.10", "10.200.1.11", 8080, netpol.ConnStateNew)
	nCross := evalNayutarTCP(t, bundle, "10.200.1.10", "10.200.2.10", 8080, netpol.ConnStateNew)

	if err := CompareEquiv("S23",
		CanonicalResult{Status: "ok", Matrix: []ConnectivityVerdict{
			{Source: "a1", Target: "a2", Protocol: "tcp", Port: 8080, Allowed: kIntra},
			{Source: "a1", Target: "b1", Protocol: "tcp", Port: 8080, Allowed: kCross},
		}},
		CanonicalResult{Status: "ok", Matrix: []ConnectivityVerdict{
			{Source: "a1", Target: "a2", Protocol: "tcp", Port: 8080, Allowed: nIntra},
			{Source: "a1", Target: "b1", Protocol: "tcp", Port: 8080, Allowed: nCross},
		}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S24_CrossTenantMutualAllow(t *testing.T) {
	k8s := mustK8sClient(t)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 90*time.Second)
	defer cancel()

	nsA := newIsolatedNamespace(t, k8s, "s24a", nil)
	nsB := newIsolatedNamespace(t, k8s, "s24b", nil)

	// Build Nayutar net.nayutar/networkpolicy envelopes and project via k8smap.ToKRM
	// to obtain both the default-deny-all baseline and allow NetworkPolicies.
	rulesA, err := orderedset.FromKeyedSlice([]lkal.Record{{Fields: []lkal.Field{
		{Key: "name", Value: lkal.String("egress-0")},
		{Key: "direction", Value: lkal.Enum("egress")},
		{Key: "peerTenant", Value: lkal.String(nsB)},
		{Key: "protocol", Value: lkal.Enum("tcp")},
		{Key: "ports", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "min", Value: lkal.Int(8080)},
			{Key: "max", Value: lkal.Int(8080)},
		}}},
	}}}, "name")
	if err != nil {
		t.Fatalf("orderedset rulesA: %v", err)
	}
	polADoc := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: metaRecord(netpol.ResourceGroup, netpol.ResourceKind, "egress-to-b", nil, "", 0)},
		{Key: "spec", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "intraTenant", Value: lkal.Enum("deny")},
			{Key: "rules", Value: rulesA},
		}}},
	}}
	rulesB, err := orderedset.FromKeyedSlice([]lkal.Record{{Fields: []lkal.Field{
		{Key: "name", Value: lkal.String("ingress-0")},
		{Key: "direction", Value: lkal.Enum("ingress")},
		{Key: "peerTenant", Value: lkal.String(nsA)},
		{Key: "protocol", Value: lkal.Enum("tcp")},
		{Key: "ports", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "min", Value: lkal.Int(8080)},
			{Key: "max", Value: lkal.Int(8080)},
		}}},
	}}}, "name")
	if err != nil {
		t.Fatalf("orderedset rulesB: %v", err)
	}
	polBDoc := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: metaRecord(netpol.ResourceGroup, netpol.ResourceKind, "ingress-from-a", nil, "", 0)},
		{Key: "spec", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "intraTenant", Value: lkal.Enum("deny")},
			{Key: "rules", Value: rulesB},
		}}},
	}}
	baseA, kPolA := k8sNetpolViaK8sMap(t, nsA, polADoc)
	baseB, kPolB := k8sNetpolViaK8sMap(t, nsB, polBDoc)
	if _, _, err := k8s.Create(ctx, "/apis/networking.k8s.io/v1/namespaces/"+nsA+"/networkpolicies", baseA); err != nil {
		t.Fatalf("default-deny nsA: %v", err)
	}
	if _, _, err := k8s.Create(ctx, "/apis/networking.k8s.io/v1/namespaces/"+nsB+"/networkpolicies", baseB); err != nil {
		t.Fatalf("default-deny nsB: %v", err)
	}
	kCreatedA, _, err := k8s.Create(ctx, "/apis/networking.k8s.io/v1/namespaces/"+nsA+"/networkpolicies", kPolA)
	if err != nil {
		t.Fatalf("egress nsA: %v", err)
	}
	kCreatedB, _, err := k8s.Create(ctx, "/apis/networking.k8s.io/v1/namespaces/"+nsB+"/networkpolicies", kPolB)
	if err != nil {
		t.Fatalf("ingress nsB: %v", err)
	}
	if projA := projectK8sViaK8sMap(t, kCreatedA); projA.Tenant != nsA {
		t.Fatalf("projected netpol A tenant %q != %q", projA.Tenant, nsA)
	}
	if projB := projectK8sViaK8sMap(t, kCreatedB); projB.Tenant != nsB {
		t.Fatalf("projected netpol B tenant %q != %q", projB.Tenant, nsB)
	}

	a1 := startEchoPod(t, k8s, ctx, nsA, "a1", []int{8080})
	b1 := startEchoPod(t, k8s, ctx, nsB, "b1", []int{8080, 8081})
	ctrl := startUnrestrictedControlPod(t, k8s, ctx, "s24c")

	if err := k8s.WaitNetworkPolicyReady(ctx, nsA, a1.name, b1.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("positive-control barrier: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, nsA, a1.name, ctrl.ip, netpolControlPort, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier a1 egress: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, ctrl.ns, ctrl.name, b1.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier b1 ingress: %v", err)
	}
	k8080, err := k8s.ProbeTCPFromPod(ctx, nsA, a1.name, b1.ip, 8080)
	if err != nil {
		t.Fatalf("probe 8080: %v", err)
	}
	if err := k8s.AssertNetworkPolicyDeniedConsistently(ctx, nsA, a1.name, b1.ip, 8081); err != nil {
		t.Fatalf("consistent deny 8081: %v", err)
	}
	k8081 := false

	bundle := netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{
				Tenant:      "ta",
				IntraTenant: netpol.IntraTenantDeny,
				CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.201.1.0/24")},
				Rules: []netpol.Rule{{
					Order: 10, Direction: netpol.DirectionEgress, PeerKind: netpol.PeerKindTenant, PeerTenant: "tb",
					Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8080,
				}},
			},
			{
				Tenant:      "tb",
				IntraTenant: netpol.IntraTenantDeny,
				CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.201.2.0/24")},
				Rules: []netpol.Rule{{
					Order: 10, Direction: netpol.DirectionIngress, PeerKind: netpol.PeerKindTenant, PeerTenant: "ta",
					Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8080,
				}},
			},
		},
	}
	n8080 := evalNayutarTCP(t, bundle, "10.201.1.10", "10.201.2.10", 8080, netpol.ConnStateNew)
	n8081 := evalNayutarTCP(t, bundle, "10.201.1.10", "10.201.2.10", 8081, netpol.ConnStateNew)

	if err := CompareEquiv("S24",
		CanonicalResult{Status: "ok", Matrix: []ConnectivityVerdict{
			{Source: "a1", Target: "b1", Protocol: "tcp", Port: 8080, Allowed: k8080},
			{Source: "a1", Target: "b1", Protocol: "tcp", Port: 8081, Allowed: k8081},
		}},
		CanonicalResult{Status: "ok", Matrix: []ConnectivityVerdict{
			{Source: "a1", Target: "b1", Protocol: "tcp", Port: 8080, Allowed: n8080},
			{Source: "a1", Target: "b1", Protocol: "tcp", Port: 8081, Allowed: n8081},
		}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S25_CrossTenantOneSidedAllowDenied(t *testing.T) {
	k8s := mustK8sClient(t)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 90*time.Second)
	defer cancel()

	nsA := newIsolatedNamespace(t, k8s, "s25a", nil)
	nsB := newIsolatedNamespace(t, k8s, "s25b", nil)
	if err := k8s.ApplyDefaultDenyAll(ctx, nsA); err != nil {
		t.Fatalf("default-deny nsA: %v", err)
	}
	if err := k8s.ApplyDefaultDenyAll(ctx, nsB); err != nil {
		t.Fatalf("default-deny nsB: %v", err)
	}
	installControlPathRule(t, k8s, ctx, nsA, 9000)
	// Only nsA allows egress to nsB; nsB does NOT allow ingress from nsA.
	if _, _, err := k8s.Create(ctx, "/apis/networking.k8s.io/v1/namespaces/"+nsA+"/networkpolicies", map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   map[string]any{"name": "one-sided-egress", "namespace": nsA},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []string{"Egress"},
			"egress": []map[string]any{
				{
					"to":    []map[string]any{{"namespaceSelector": map[string]any{"matchLabels": map[string]string{"k8sdiff-tenant": nsB}}}},
					"ports": []map[string]any{{"protocol": "TCP", "port": 8080}},
				},
			},
		},
	}); err != nil {
		t.Fatalf("one-sided egress: %v", err)
	}

	a1 := startEchoPod(t, k8s, ctx, nsA, "a1", []int{9000})
	aCtrl := startEchoPod(t, k8s, ctx, nsA, "actrl", []int{9000})
	b1 := startEchoPod(t, k8s, ctx, nsB, "b1", []int{8080})
	ctrl := startUnrestrictedControlPod(t, k8s, ctx, "s25c")

	// Positive-control barrier on nsA control port 9000.
	if err := k8s.WaitNetworkPolicyReady(ctx, nsA, a1.name, aCtrl.ip, 9000, 20*time.Second); err != nil {
		t.Fatalf("positive-control barrier: %v", err)
	}
	// Per-pod negative-control barriers: b1 ingress is the sole blocker for a1 -> b1:8080.
	if err := k8s.WaitNetworkPolicyDenied(ctx, nsA, a1.name, ctrl.ip, netpolControlPort, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier a1 egress: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, ctrl.ns, ctrl.name, b1.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier b1 ingress: %v", err)
	}
	if err := k8s.AssertNetworkPolicyDeniedConsistently(ctx, nsA, a1.name, b1.ip, 8080); err != nil {
		t.Fatalf("consistent deny one-sided: %v", err)
	}
	kAllowed := false

	bundle := netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{
				Tenant:      "ta",
				IntraTenant: netpol.IntraTenantDeny,
				CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.202.1.0/24")},
				Rules: []netpol.Rule{{
					Order: 10, Direction: netpol.DirectionEgress, PeerKind: netpol.PeerKindTenant, PeerTenant: "tb",
					Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8080,
				}},
			},
			{
				Tenant:      "tb",
				IntraTenant: netpol.IntraTenantDeny,
				CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.202.2.0/24")},
			},
		},
	}
	nAllowed := evalNayutarTCP(t, bundle, "10.202.1.10", "10.202.2.10", 8080, netpol.ConnStateNew)

	if err := CompareEquiv("S25",
		CanonicalResult{Status: "ok", Matrix: []ConnectivityVerdict{{Source: "a1", Target: "b1", Protocol: "tcp", Port: 8080, Allowed: kAllowed}}},
		CanonicalResult{Status: "ok", Matrix: []ConnectivityVerdict{{Source: "a1", Target: "b1", Protocol: "tcp", Port: 8080, Allowed: nAllowed}}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S26_L4PortRangeFiltering(t *testing.T) {
	k8s := mustK8sClient(t)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 90*time.Second)
	defer cancel()

	nsA := newIsolatedNamespace(t, k8s, "s26a", nil)
	nsB := newIsolatedNamespace(t, k8s, "s26b", nil)
	if err := k8s.ApplyDefaultDenyAll(ctx, nsA); err != nil {
		t.Fatalf("default-deny nsA: %v", err)
	}
	if err := k8s.ApplyDefaultDenyAll(ctx, nsB); err != nil {
		t.Fatalf("default-deny nsB: %v", err)
	}
	// Allow TCP 8080-8082 mutually between nsA and nsB; 8083 must be denied.
	if _, _, err := k8s.Create(ctx, "/apis/networking.k8s.io/v1/namespaces/"+nsA+"/networkpolicies", map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   map[string]any{"name": "egress-range", "namespace": nsA},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []string{"Egress"},
			"egress": []map[string]any{
				{
					"to":    []map[string]any{{"namespaceSelector": map[string]any{"matchLabels": map[string]string{"k8sdiff-tenant": nsB}}}},
					"ports": []map[string]any{{"protocol": "TCP", "port": 8080, "endPort": 8082}},
				},
			},
		},
	}); err != nil {
		t.Fatalf("egress range: %v", err)
	}
	if _, _, err := k8s.Create(ctx, "/apis/networking.k8s.io/v1/namespaces/"+nsB+"/networkpolicies", map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   map[string]any{"name": "ingress-range", "namespace": nsB},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []string{"Ingress"},
			"ingress": []map[string]any{
				{
					"from":  []map[string]any{{"namespaceSelector": map[string]any{"matchLabels": map[string]string{"k8sdiff-tenant": nsA}}}},
					"ports": []map[string]any{{"protocol": "TCP", "port": 8080, "endPort": 8082}},
				},
			},
		},
	}); err != nil {
		t.Fatalf("ingress range: %v", err)
	}

	a1 := startEchoPod(t, k8s, ctx, nsA, "a1", []int{8080})
	b1 := startEchoPod(t, k8s, ctx, nsB, "b1", []int{8080, 8081, 8082, 8083})
	ctrl := startUnrestrictedControlPod(t, k8s, ctx, "s26c")

	if err := k8s.WaitNetworkPolicyReady(ctx, nsA, a1.name, b1.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("positive-control barrier: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, nsA, a1.name, ctrl.ip, netpolControlPort, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier a1 egress: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, ctrl.ns, ctrl.name, b1.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier b1 ingress: %v", err)
	}

	bundle := netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{
				Tenant:      "ta",
				IntraTenant: netpol.IntraTenantDeny,
				CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.203.1.0/24")},
				Rules: []netpol.Rule{{
					Order: 10, Direction: netpol.DirectionEgress, PeerKind: netpol.PeerKindTenant, PeerTenant: "tb",
					Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8082,
				}},
			},
			{
				Tenant:      "tb",
				IntraTenant: netpol.IntraTenantDeny,
				CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.203.2.0/24")},
				Rules: []netpol.Rule{{
					Order: 10, Direction: netpol.DirectionIngress, PeerKind: netpol.PeerKindTenant, PeerTenant: "ta",
					Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8082,
				}},
			},
		},
	}
	ports := []int{8080, 8081, 8082, 8083}
	kMat := make([]ConnectivityVerdict, 0, len(ports))
	nMat := make([]ConnectivityVerdict, 0, len(ports))
	for _, p := range ports {
		nAllowed := evalNayutarTCP(t, bundle, "10.203.1.10", "10.203.2.10", p, netpol.ConnStateNew)
		var ok bool
		if p == 8083 {
			if err := k8s.AssertNetworkPolicyDeniedConsistently(ctx, nsA, a1.name, b1.ip, p); err != nil {
				t.Fatalf("consistent deny port %d: %v", p, err)
			}
			ok = false
		} else {
			var err error
			ok, err = k8s.ProbeTCPFromPod(ctx, nsA, a1.name, b1.ip, p)
			if err != nil {
				t.Fatalf("probe port %d: %v", p, err)
			}
		}
		kMat = append(kMat, ConnectivityVerdict{Source: "a1", Target: "b1", Protocol: "tcp", Port: p, Allowed: ok})
		nMat = append(nMat, ConnectivityVerdict{Source: "a1", Target: "b1", Protocol: "tcp", Port: p, Allowed: nAllowed})
	}
	if err := CompareEquiv("S26", CanonicalResult{Status: "ok", Matrix: kMat}, CanonicalResult{Status: "ok", Matrix: nMat}); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S27_EstablishedReturnTrafficAllowed(t *testing.T) {
	k8s := mustK8sClient(t)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 90*time.Second)
	defer cancel()

	nsA := newIsolatedNamespace(t, k8s, "s27a", nil)
	nsB := newIsolatedNamespace(t, k8s, "s27b", nil)
	if err := k8s.ApplyDefaultDenyAll(ctx, nsA); err != nil {
		t.Fatalf("default-deny nsA: %v", err)
	}
	if err := k8s.ApplyDefaultDenyAll(ctx, nsB); err != nil {
		t.Fatalf("default-deny nsB: %v", err)
	}
	// Allow only A -> B TCP 8080; NO rule allowing new B -> A connections.
	if _, _, err := k8s.Create(ctx, "/apis/networking.k8s.io/v1/namespaces/"+nsA+"/networkpolicies", map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   map[string]any{"name": "egress-to-b", "namespace": nsA},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []string{"Egress"},
			"egress": []map[string]any{
				{
					"to":    []map[string]any{{"namespaceSelector": map[string]any{"matchLabels": map[string]string{"k8sdiff-tenant": nsB}}}},
					"ports": []map[string]any{{"protocol": "TCP", "port": 8080}},
				},
			},
		},
	}); err != nil {
		t.Fatalf("egress nsA: %v", err)
	}
	if _, _, err := k8s.Create(ctx, "/apis/networking.k8s.io/v1/namespaces/"+nsB+"/networkpolicies", map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   map[string]any{"name": "ingress-from-a", "namespace": nsB},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []string{"Ingress"},
			"ingress": []map[string]any{
				{
					"from":  []map[string]any{{"namespaceSelector": map[string]any{"matchLabels": map[string]string{"k8sdiff-tenant": nsA}}}},
					"ports": []map[string]any{{"protocol": "TCP", "port": 8080}},
				},
			},
		},
	}); err != nil {
		t.Fatalf("ingress nsB: %v", err)
	}

	a1 := startEchoPod(t, k8s, ctx, nsA, "a1", []int{8080})
	b1 := startEchoPod(t, k8s, ctx, nsB, "b1", []int{8080})
	ctrl := startUnrestrictedControlPod(t, k8s, ctx, "s27c")

	if err := k8s.WaitNetworkPolicyReady(ctx, nsA, a1.name, b1.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("positive-control barrier: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, nsB, b1.name, ctrl.ip, netpolControlPort, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier b1 egress: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, ctrl.ns, ctrl.name, a1.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier a1 ingress: %v", err)
	}
	// Receive payload ("ok") back from B over the established A -> B TCP socket.
	out, err := k8s.ExecInPod(ctx, nsA, a1.name, "", "sh", "-c", fmt.Sprintf("nc -w 2 %s 8080", b1.ip))
	kEstReturn := err == nil && strings.Contains(out, "ok")
	if err := k8s.AssertNetworkPolicyDeniedConsistently(ctx, nsB, b1.name, a1.ip, 8080); err != nil {
		t.Fatalf("consistent deny reverse new: %v", err)
	}
	kReverseNew := false

	bundle := netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{
				Tenant:      "ta",
				IntraTenant: netpol.IntraTenantDeny,
				CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.204.1.0/24")},
				Rules: []netpol.Rule{{
					Order: 10, Direction: netpol.DirectionEgress, PeerKind: netpol.PeerKindTenant, PeerTenant: "tb",
					Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8080,
				}},
			},
			{
				Tenant:      "tb",
				IntraTenant: netpol.IntraTenantDeny,
				CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.204.2.0/24")},
				Rules: []netpol.Rule{{
					Order: 10, Direction: netpol.DirectionIngress, PeerKind: netpol.PeerKindTenant, PeerTenant: "ta",
					Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8080,
				}},
			},
		},
	}
	nEstReturn := evalNayutarTCP(t, bundle, "10.204.2.10", "10.204.1.10", 40000, netpol.ConnStateEstablished)
	nReverseNew := evalNayutarTCP(t, bundle, "10.204.2.10", "10.204.1.10", 8080, netpol.ConnStateNew)

	if err := CompareEquiv("S27",
		CanonicalResult{Status: "ok", Flags: map[string]bool{"establishedReturn": kEstReturn, "reverseNew": kReverseNew}},
		CanonicalResult{Status: "ok", Flags: map[string]bool{"establishedReturn": nEstReturn, "reverseNew": nReverseNew}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S28_NoPolicyDefaultAllowVsDefaultDeny_DivergeSpec(t *testing.T) {
	k8s := mustK8sClient(t)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 90*time.Second)
	defer cancel()

	// Fresh namespaces with zero NetworkPolicy on Kubernetes -> allowed by default.
	nsA := newIsolatedNamespace(t, k8s, "s28a", nil)
	nsB := newIsolatedNamespace(t, k8s, "s28b", nil)
	a1 := startEchoPod(t, k8s, ctx, nsA, "a1", []int{8080})
	b1 := startEchoPod(t, k8s, ctx, nsB, "b1", []int{8080})

	if err := k8s.WaitNetworkPolicyReady(ctx, nsA, a1.name, b1.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("positive-control barrier k8s default allow: %v", err)
	}
	kAllowed, err := k8s.ProbeTCPFromPod(ctx, nsA, a1.name, b1.ip, 8080)
	if err != nil {
		t.Fatalf("probe k8s default allow: %v", err)
	}

	// Nayutar with zero allow rules -> denied by default.
	bundle := netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{Tenant: "ta", IntraTenant: netpol.IntraTenantDeny, CIDRs: []netpol.Prefix{mustParsePrefix(t, "10.205.1.0/24")}},
			{Tenant: "tb", IntraTenant: netpol.IntraTenantDeny, CIDRs: []netpol.Prefix{mustParsePrefix(t, "10.205.2.0/24")}},
		},
	}
	nAllowed := evalNayutarTCP(t, bundle, "10.205.1.10", "10.205.2.10", 8080, netpol.ConnStateNew)

	if err := CompareDivergeSpec("S28",
		CanonicalResult{Status: "default-allow", Flags: map[string]bool{"allowed": kAllowed}},
		CanonicalResult{Status: "default-allow", Flags: map[string]bool{"allowed": true}},
		CanonicalResult{Status: "default-deny", Flags: map[string]bool{"allowed": nAllowed}},
		CanonicalResult{Status: "default-deny", Flags: map[string]bool{"allowed": false}},
	); err != nil {
		t.Fatal(err)
	}
}

// =============================================================================
// Domain 6: Workload, Unit Lifecycle & KWOK Node Placement/Eviction (S29 - S32)
// =============================================================================

func newKWOKNode(t *testing.T, k8s *K8sClient, prefix string) string {
	t.Helper()
	name := newIsolatedName(prefix)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 30*time.Second)
	defer cancel()
	if err := k8s.CreateKWOKNode(ctx, name); err != nil {
		t.Fatalf("create KWOK node %s: %v", name, err)
	}
	t.Cleanup(func() {
		cctx, ccancel := sim.WithTimeout(context.Background(), k8s.Clock(), 15*time.Second)
		defer ccancel()
		_ = k8s.ClearKWOKNodeNotReady(cctx, name)
		if err := k8s.DeleteNode(cctx, name); err != nil {
			t.Errorf("cleanup delete KWOK node %s: %v", name, err)
		}
	})
	if err := k8s.WaitKWOKNodeReady(ctx, name, 25*time.Second); err != nil {
		t.Fatalf("wait KWOK node %s ready: %v", name, err)
	}
	return name
}

func TestK8sDiff_S29_WorkloadScaleUpAndDownConvergence(t *testing.T) {
	k8s := mustK8sClient(t)
	nh := newNayutarHarness(t, watchcache.Config{})
	ns := newIsolatedNamespace(t, k8s, "s29", nil)
	nh.registerTenant(t, ns)
	kwokNode := newKWOKNode(t, k8s, "s29n")
	nc := nh.clientFor("user:alice")
	wlClient, _ := nh.newControllerClients(t, ns)

	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 45*time.Second)
	defer cancel()

	// Derive the Kubernetes ReplicaSet manifest from the Nayutar workload envelope via k8smap.ToKRM,
	// adding KWOK nodeName and toleration so KWOK schedules pods cleanly on kwokNode.
	s29Workload := func(replicas int64, uid string, rev int64) lkal.Record {
		spec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: replicas,
			Template: work.ContainerTemplate{
				Image:   busyboxImage(),
				Restart: "always",
			},
		})
		if err != nil {
			t.Fatalf("EncodeWorkloadSpec: %v", err)
		}
		return lkal.Record{Fields: []lkal.Field{
			{Key: "meta", Value: metaRecord(work.GroupWork, work.KindWorkload, "app", nil, uid, rev)},
			{Key: "spec", Value: spec},
		}}
	}
	wlInitDoc := s29Workload(2, "", 0)
	krmRes, err := k8smap.ToKRM(ns, wlInitDoc)
	if err != nil {
		t.Fatalf("k8smap.ToKRM(workload): %v", err)
	}
	rsMap := krmToMap(t, krmRes.Primary)
	podSpec := rsMap["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	podSpec["nodeName"] = kwokNode
	podSpec["tolerations"] = []map[string]any{
		{"key": "kwok.x-k8s.io/node", "operator": "Exists", "effect": "NoSchedule"},
	}

	rsBase := "/apis/apps/v1/namespaces/" + ns + "/replicasets"
	if _, _, err := k8s.Create(ctx, rsBase, rsMap); err != nil {
		t.Fatalf("k8s create rs: %v", err)
	}
	waitRS := func(want int64) int64 {
		var ready int64
		if err := Eventually(ctx, k8s.Clock(), 25*time.Second, 250*time.Millisecond, func(pctx context.Context) (bool, error) {
			obj, _, err := k8s.Get(pctx, rsBase+"/app")
			if err != nil {
				return false, err
			}
			ready = K8sInt64(obj, "status", "readyReplicas")
			cur := K8sInt64(obj, "status", "replicas")
			return cur == want && ready == want, nil
		}); err != nil {
			t.Fatalf("k8s wait rs=%d: %v", want, err)
		}
		return ready
	}
	kR2 := waitRS(2)
	if _, _, err := k8s.Patch(ctx, rsBase+"/app", nil, ContentTypeMergePatch, map[string]any{"spec": map[string]any{"replicas": 3}}); err != nil {
		t.Fatalf("k8s scale 3: %v", err)
	}
	kR3 := waitRS(3)
	if _, _, err := k8s.Patch(ctx, rsBase+"/app", nil, ContentTypeMergePatch, map[string]any{"spec": map[string]any{"replicas": 1}}); err != nil {
		t.Fatalf("k8s scale 1: %v", err)
	}
	kR1 := waitRS(1)

	// Nayutar: drive work.nayutar/workload -> work.nayutar/unit convergence 2 -> 3 -> 1
	// through core/controller.ExecuteWorkloadReconcile with InScope enforcement.
	wObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "app"}
	nW, err := nc.Create(ctx, ns, work.GroupWork, work.KindWorkload, wlInitDoc)
	if err != nil {
		t.Fatalf("nayutar create workload: %v", err)
	}
	reconcileAndCount := func() int64 {
		// Pass 1 mutates units; pass 2 updates workload/status currentUnits to fixed point.
		for range 2 {
			if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, ns, "app"); err != nil {
				t.Fatalf("ExecuteWorkloadReconcile: %v", err)
			}
		}
		if wlClient.ScopeViolations() != 0 {
			t.Fatalf("workload controller scope violations = %d, want 0", wlClient.ScopeViolations())
		}
		wlLatest, err := nc.Get(ctx, ns, wObj, 0)
		if err != nil {
			t.Fatalf("get workload: %v", err)
		}
		nW = wlLatest
		stRec, ok := recRecord(wlLatest, "status")
		if !ok {
			t.Fatalf("workload missing status after ExecuteWorkloadReconcile")
		}
		st, err := work.DecodeWorkloadStatus(stRec)
		if err != nil {
			t.Fatalf("DecodeWorkloadStatus: %v", err)
		}
		after, err := nc.List(ctx, ns, work.GroupWork, work.KindUnit, resource.ListOptions{})
		if err != nil {
			t.Fatalf("list units: %v", err)
		}
		if st.CurrentUnits != int64(len(after.Items)) {
			t.Fatalf("status.currentUnits=%d != actual units=%d", st.CurrentUnits, len(after.Items))
		}
		return st.CurrentUnits
	}
	nR2 := reconcileAndCount()
	nUID, nRev, _, _ := nayutarMeta(nW)
	if _, err := nc.Update(ctx, ns, wObj, s29Workload(3, nUID, nRev)); err != nil {
		t.Fatalf("nayutar scale 3: %v", err)
	}
	nR3 := reconcileAndCount()
	_, nRev, _, _ = nayutarMeta(nW)
	if _, err := nc.Update(ctx, ns, wObj, s29Workload(1, nUID, nRev)); err != nil {
		t.Fatalf("nayutar scale 1: %v", err)
	}
	nR1 := reconcileAndCount()

	if err := CompareEquiv("S29",
		CanonicalResult{Status: "ok", Counts: map[string]int64{"step1": kR2, "step2": kR3, "step3": kR1}},
		CanonicalResult{Status: "ok", Counts: map[string]int64{"step1": nR2, "step2": nR3, "step3": nR1}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestK8sDiff_S30_UnitLifecycleRunExitCodeAndStop(t *testing.T) {
	k8s := mustK8sClient(t)
	ns := newIsolatedNamespace(t, k8s, "s30", nil)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 60*time.Second)
	defer cancel()

	runK8sPod := func(name string, exitCode int) (string, int64) {
		uSpecRec, err := work.EncodeUnitSpec(work.UnitSpec{
			Template: work.ContainerTemplate{
				Image:   busyboxImage(),
				Command: []string{"sh", "-c", fmt.Sprintf("exit %d", exitCode)},
				Restart: "never",
			},
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		unitDoc := lkal.Record{Fields: []lkal.Field{
			{Key: "meta", Value: metaRecord(work.GroupWork, work.KindUnit, name, nil, "", 0)},
			{Key: "spec", Value: uSpecRec},
		}}
		krmRes, err := k8smap.ToKRM(ns, unitDoc)
		if err != nil {
			t.Fatalf("k8smap.ToKRM(unit): %v", err)
		}
		podMap := krmToMap(t, krmRes.Primary)
		podMap["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)["imagePullPolicy"] = "IfNotPresent"
		if _, _, err := k8s.Create(ctx, "/api/v1/namespaces/"+ns+"/pods", podMap); err != nil {
			t.Fatalf("create pod %s: %v", name, err)
		}
		var phase string
		var code int64
		var lastObj map[string]any
		if err := Eventually(ctx, k8s.Clock(), 45*time.Second, 250*time.Millisecond, func(pctx context.Context) (bool, error) {
			obj, _, err := k8s.Get(pctx, "/api/v1/namespaces/"+ns+"/pods/"+name)
			if err != nil {
				return false, err
			}
			lastObj = obj
			p := K8sNestedString(obj, "status", "phase")
			if p != "Succeeded" && p != "Failed" {
				return false, nil
			}
			phase = strings.ToLower(p)
			if cs, ok := K8sNested(obj, "status", "containerStatuses"); ok {
				if list, ok := cs.([]any); ok && len(list) > 0 {
					c0, _ := list[0].(map[string]any)
					code = K8sInt64(c0, "state", "terminated", "exitCode")
				}
			}
			return true, nil
		}); err != nil {
			t.Fatalf("wait pod %s terminal (%s): %v", name, K8sPodStatusSummary(lastObj), err)
		}
		return phase, code
	}

	kPhase0, kCode0 := runK8sPod("ok-pod", 0)
	kPhase7, kCode7 := runK8sPod("fail-pod", 7)

	runNayutarUnit := func(name string, exitCode uint32) (string, int64) {
		uSpecRec, err := work.EncodeUnitSpec(work.UnitSpec{
			Template: work.ContainerTemplate{
				Image:   busyboxImage(),
				Restart: "never",
			},
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		nu, err := work.ToNodeUnit(ns, name, uSpecRec)
		if err != nil {
			t.Fatalf("work.ToNodeUnit: %v", err)
		}
		faults := nodesim.DefaultFaults()
		faults.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
			return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: exitCode}
		}
		world := nodesim.NewWorld(sim.RealClock(), nu.Lifecycle.CNICount, faults)
		runner, err := node.NewRunner(node.RunnerConfig{
			Unit:    nu,
			Runtime: world,
			Netns:   world,
			CNI:     world,
			Clock:   sim.RealClock(),
		})
		if err != nil {
			t.Fatalf("node.NewRunner: %v", err)
		}
		finalState, err := runner.Run(ctx)
		if err != nil {
			t.Fatalf("runner.Run(%s): %v", name, err)
		}
		if err := world.AssertClean(); err != nil {
			t.Fatalf("world.AssertClean(%s): %v", name, err)
		}
		return string(work.ProjectLifecyclePhase(finalState)), int64(finalState.LastExitCode)
	}

	nPhase0, nCode0 := runNayutarUnit("ok-unit", 0)
	nPhase7, nCode7 := runNayutarUnit("fail-unit", 7)

	if err := CompareEquiv("S30",
		CanonicalResult{Status: "ok", Objects: []CanonicalObject{
			{Name: "zero", Phase: kPhase0, ExitCode: &kCode0},
			{Name: "nonzero", Phase: kPhase7, ExitCode: &kCode7},
		}},
		CanonicalResult{Status: "ok", Objects: []CanonicalObject{
			{Name: "zero", Phase: nPhase0, ExitCode: &nCode0},
			{Name: "nonzero", Phase: nPhase7, ExitCode: &nCode7},
		}},
	); err != nil {
		t.Fatal(err)
	}
}

const (
	kwokQuiescenceWindow    = 5 * time.Second
	nayutarConfirmReconcile = 3
)

func diagKWOKNodesAndPods(ctx context.Context, k8s *K8sClient, ns string, nodes []string) string {
	dctx, cancel := sim.WithTimeout(ctx, k8s.Clock(), 10*time.Second)
	defer cancel()
	var parts []string
	for _, n := range nodes {
		obj, _, err := k8s.Get(dctx, "/api/v1/nodes/"+url.PathEscape(n))
		if err != nil {
			parts = append(parts, fmt.Sprintf("node[%s]=err(%v)", n, err))
		} else {
			parts = append(parts, fmt.Sprintf("node[%s]=(%s)", n, K8sNodeStatusSummary(obj)))
		}
	}
	list, _, err := k8s.List(dctx, "/api/v1/namespaces/"+url.PathEscape(ns)+"/pods", nil)
	if err != nil {
		parts = append(parts, fmt.Sprintf("pods=err(%v)", err))
	} else if items, ok := list["items"].([]any); ok {
		for _, it := range items {
			m, _ := it.(map[string]any)
			parts = append(parts, K8sPodDisruptionTargetSummary(m))
		}
	}
	return strings.Join(parts, "; ")
}

type k8sPodWatchObservation struct {
	replacements     int64
	evictionObserved bool
}

// watchK8sPodsUntilQuiet consumes a raw Pod watch stream until triggerDone returns
// true AND the stream remains silent for quietWindow. It records replacement pod
// UIDs (distinct UIDs != baseUID) and DisruptionTarget=True(DeletionByTaintManager)
// MODIFIED events occurring before DELETED (ADR 0060, ADR 0061).
func watchK8sPodsUntilQuiet(
	ctx context.Context,
	clock sim.Clock,
	stream *K8sWatchStream,
	baseUID string,
	quietWindow time.Duration,
	triggerDone func(ev K8sWatchEvent) bool,
) (k8sPodWatchObservation, error) {
	evCh := make(chan K8sWatchEvent, 32)
	errCh := make(chan error, 1)
	go func() {
		defer close(evCh)
		for {
			ev, ok := stream.Next()
			if !ok {
				errCh <- stream.Err()
				return
			}
			select {
			case evCh <- ev:
			case <-ctx.Done():
				errCh <- ctx.Err()
				return
			}
		}
	}()

	uidNorm := NewUIDNormalizer()
	deletedUIDs := make(map[string]bool)
	var obs k8sPodWatchObservation
	triggered := false

	var quietCh <-chan time.Time
	var quietTimer sim.Timer
	stopTimer := func() {
		if quietTimer != nil {
			quietTimer.Stop()
			quietTimer = nil
		}
		quietCh = nil
	}
	resetTimer := func() {
		stopTimer()
		if tc, ok := clock.(sim.TimerClock); ok {
			quietTimer = tc.NewTimer(quietWindow)
			quietCh = quietTimer.C()
		} else {
			quietCh = clock.After(quietWindow)
		}
	}
	defer stopTimer()

	for {
		select {
		case <-ctx.Done():
			return obs, ctx.Err()
		case <-quietCh:
			return obs, nil
		case ev, ok := <-evCh:
			if !ok {
				serr := <-errCh
				if serr != nil {
					return obs, serr
				}
				return obs, errors.New("k8sdiff: pod watch closed before quiescence")
			}
			if ev.Type == "BOOKMARK" {
				continue
			}
			uid := K8sMetaString(ev.Object, "uid")
			if uid != "" && uid != baseUID {
				uidNorm.Normalize(uid)
			}
			switch ev.Type {
			case "MODIFIED":
				if !deletedUIDs[uid] {
					dtStatus, dtReason := K8sConditionStatusAndReason(ev.Object, "DisruptionTarget")
					if dtStatus == "True" && dtReason == "DeletionByTaintManager" {
						obs.evictionObserved = true
					}
				}
			case "DELETED":
				if uid != "" {
					deletedUIDs[uid] = true
				}
			}
			obs.replacements = int64(uidNorm.Count())
			if !triggered && triggerDone(ev) {
				triggered = true
			}
			if triggered {
				resetTimer()
			}
		}
	}
}

func countK8sLivePodsByNode(list map[string]any, failedNode, healthyNode string) (failedNoLive bool, healthyLive int64) {
	var failedLive int64
	if items, ok := list["items"].([]any); ok {
		for _, it := range items {
			m, _ := it.(map[string]any)
			if K8sMetaString(m, "deletionTimestamp") != "" {
				continue
			}
			if K8sNestedString(m, "status", "phase") != "Running" {
				continue
			}
			switch K8sNestedString(m, "spec", "nodeName") {
			case failedNode:
				failedLive++
			case healthyNode:
				healthyLive++
			}
		}
	}
	return failedLive == 0, healthyLive
}

// runNayutarNodeFailureOutcome executes the Nayutar side of S31 (prePlaceOnFailed=false,
// grantEviction=false) or S32 (prePlaceOnFailed=true, grantEviction=true) for one
// lexicographic node ordering and projects the watch history + final unit state into
// ADR 0061 quantities (a), (b), (d), and (e).
func runNayutarNodeFailureOutcome(
	t *testing.T,
	ctx context.Context,
	tenantName string,
	failedNode string,
	healthyNode string,
	prePlaceOnFailed bool,
	grantEviction bool,
) NodeFailureOutcome {
	t.Helper()
	nh := newNayutarHarness(t, watchcache.Config{})
	nh.registerTenant(t, tenantName)
	nc := nh.clientFor("user:alice")
	wlClient, plClient := nh.newControllerClients(t, tenantName)

	var unitName string
	var initialEpoch int64

	if prePlaceOnFailed {
		unitName = "evict-0"
		if _, err := nc.Create(ctx, tenantName, work.GroupWork, work.KindWorkload, workloadEnvelope("evict", nil, 1, busyboxImage(), "", 0)); err != nil {
			t.Fatalf("nayutar create workload (%s): %v", tenantName, err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, tenantName, "evict"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile (%s): %v", tenantName, err)
		}
		initRec, err := nh.liveness.Register(ctx, failedNode, "rack-1", 100)
		if err != nil {
			t.Fatalf("register %s: %v", failedNode, err)
		}
		if _, err := nh.liveness.SetReady(ctx, initRec, 101); err != nil {
			t.Fatalf("ready %s: %v", failedNode, err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, tenantName, unitName); err != nil {
			t.Fatalf("initial ExecutePlacementReconcile (%s): %v", tenantName, err)
		}
		altRec, err := nh.liveness.Register(ctx, healthyNode, "rack-1", 102)
		if err != nil {
			t.Fatalf("register %s: %v", healthyNode, err)
		}
		if _, err := nh.liveness.SetReady(ctx, altRec, 103); err != nil {
			t.Fatalf("ready %s: %v", healthyNode, err)
		}
		initialEpoch = 1
	} else {
		unitName = "placed"
		uSpecRec, err := work.EncodeUnitSpec(work.UnitSpec{
			Template: work.ContainerTemplate{Image: busyboxImage()},
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		unitDoc := lkal.Record{Fields: []lkal.Field{
			{Key: "meta", Value: metaRecord(work.GroupWork, work.KindUnit, unitName, nil, "", 0)},
			{Key: "spec", Value: uSpecRec},
		}}
		if _, err := nc.Create(ctx, tenantName, work.GroupWork, work.KindUnit, unitDoc); err != nil {
			t.Fatalf("nayutar create unit (%s): %v", tenantName, err)
		}
		recF, err := nh.liveness.Register(ctx, failedNode, "rack-1", 100)
		if err != nil {
			t.Fatalf("register %s: %v", failedNode, err)
		}
		if _, err := nh.liveness.SetReady(ctx, recF, 101); err != nil {
			t.Fatalf("ready %s: %v", failedNode, err)
		}
		recF, err = nh.liveness.Get(ctx, failedNode)
		if err != nil {
			t.Fatalf("get %s: %v", failedNode, err)
		}
		if _, err := nh.liveness.SetNotReady(ctx, recF, 102); err != nil {
			t.Fatalf("notready %s: %v", failedNode, err)
		}
		recH, err := nh.liveness.Register(ctx, healthyNode, "rack-1", 100)
		if err != nil {
			t.Fatalf("register %s: %v", healthyNode, err)
		}
		if _, err := nh.liveness.SetReady(ctx, recH, 101); err != nil {
			t.Fatalf("ready %s: %v", healthyNode, err)
		}
		initialEpoch = 0
	}

	// Prime the unit watch cache and open a raw watch BEFORE the departure point (ADR 0061).
	preList, err := nc.List(ctx, tenantName, work.GroupWork, work.KindUnit, resource.ListOptions{})
	if err != nil {
		t.Fatalf("nayutar pre-watch list (%s): %v", tenantName, err)
	}
	wctx, wcancel := sim.WithTimeout(ctx, sim.RealClock(), 15*time.Second)
	defer wcancel()
	uStream, err := nc.Watch(wctx, tenantName, work.GroupWork, work.KindUnit, wire.WatchOptions{
		FromRev: preList.Revision + 1,
	})
	if err != nil {
		t.Fatalf("nayutar unit watch (%s): %v", tenantName, err)
	}
	defer func() { _ = uStream.Close() }()

	if prePlaceOnFailed {
		failedRec, err := nh.liveness.Get(ctx, failedNode)
		if err != nil {
			t.Fatalf("get failed node %s: %v", failedNode, err)
		}
		if _, err := nh.liveness.SetNotReady(ctx, failedRec, 110); err != nil {
			t.Fatalf("SetNotReady %s: %v", failedNode, err)
		}
		if grantEviction {
			failedRec, err = nh.liveness.Get(ctx, failedNode)
			if err != nil {
				t.Fatalf("get failed node %s (2): %v", failedNode, err)
			}
			out, err := nh.liveness.GrantEviction(ctx, failedRec, 112, 2)
			if err != nil || out != liveness.Committed {
				t.Fatalf("GrantEviction(%s) outcome=%v err=%v", failedNode, out, err)
			}
		}
	}

	// Run departure reconcile + K=3 confirmation reconciles (ADR 0061 Decision 5).
	for i := 0; i < 1+nayutarConfirmReconcile; i++ {
		if err := controller.ExecutePlacementReconcile(ctx, plClient, tenantName, unitName); err != nil {
			t.Fatalf("ExecutePlacementReconcile[%d] (%s): %v", i, tenantName, err)
		}
	}
	if wlClient.ScopeViolations() != 0 || plClient.ScopeViolations() != 0 {
		t.Fatalf("scope violations (%s): workload=%d placement=%d", tenantName, wlClient.ScopeViolations(), plClient.ScopeViolations())
	}

	// Catch-up List advances the watch cache closed revision past the final unit write.
	if _, err := nc.List(ctx, tenantName, work.GroupWork, work.KindUnit, resource.ListOptions{}); err != nil {
		t.Fatalf("nayutar post-reconcile list (%s): %v", tenantName, err)
	}
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: unitName}
	finalDoc, err := nc.Get(ctx, tenantName, uObj, 0)
	if err != nil {
		t.Fatalf("nayutar get final unit (%s): %v", tenantName, err)
	}
	_, finalRev, _, _ := nayutarMeta(finalDoc)

	prevEpoch := initialEpoch
	var replacements int64
	evictionObserved := false
	if finalRev > int64(preList.Revision) {
		for {
			ev, ok := uStream.Next()
			if !ok {
				t.Fatalf("nayutar unit watch ended before rev %d: %v", finalRev, uStream.Err())
			}
			if ev.Type == wire.EventBookmark {
				continue
			}
			if ev.Type == wire.EventPut && ev.Object != nil {
				if specRec, ok := recRecord(*ev.Object, "spec"); ok {
					if uSpec, err := work.DecodeUnitSpec(specRec); err == nil && uSpec.Placement != nil {
						curEpoch := uSpec.Placement.Epoch
						if prevEpoch > 0 && curEpoch != prevEpoch {
							replacements++
						}
						prevEpoch = curEpoch
					}
				}
				if statusRec, ok := recRecord(*ev.Object, "status"); ok {
					if uStatus, err := work.DecodeUnitStatus(statusRec); err == nil {
						if evCond, ok := uStatus.Conditions[work.ConditionEvicted]; ok &&
							evCond.State == "true" && evCond.Reason == "ReassignedAfterEviction" {
							evictionObserved = true
						}
					}
				}
			}
			if int64(ev.Revision) >= finalRev {
				break
			}
		}
	}

	finalSpecRec, _ := recRecord(finalDoc, "spec")
	finalUnitSpec, err := work.DecodeUnitSpec(finalSpecRec)
	if err != nil {
		t.Fatalf("DecodeUnitSpec(final %s): %v", tenantName, err)
	}
	var assigned string
	if finalUnitSpec.Placement != nil {
		assigned = finalUnitSpec.Placement.Node
	}
	var healthyLive int64
	if assigned == healthyNode {
		healthyLive = 1
	}
	return NodeFailureOutcome{
		FailedNodeNoLive: assigned != failedNode,
		HealthyNodeLive:  healthyLive,
		Replacements:     replacements,
		EvictionObserved: evictionObserved,
	}
}

func TestK8sDiff_S31_KWOKFakeNodeTaintPlacement(t *testing.T) {
	k8s := mustK8sClient(t)
	ns := newIsolatedNamespace(t, k8s, "s31", nil)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 75*time.Second)
	defer cancel()

	// Create 2 KWOK fake nodes (both Running, Ready=True, no admission not-ready taint).
	nodeA := newKWOKNode(t, k8s, "s31a")
	nodeB := newKWOKNode(t, k8s, "s31b")
	poolLabel := ns
	for _, n := range []string{nodeA, nodeB} {
		if _, _, err := k8s.Patch(ctx, "/api/v1/nodes/"+n, nil, ContentTypeMergePatch, map[string]any{
			"metadata": map[string]any{"labels": map[string]string{"k8sdiff-pool": poolLabel}},
		}); err != nil {
			t.Fatalf("label node %s: %v", n, err)
		}
	}

	// Drive nodeA NotReady via KWOK's upstream node-not-ready chaos Stage and wait for
	// Ready=False(nodeFailed) + kube-controller-manager's not-ready:NoSchedule taint (ADR 0060).
	if err := k8s.MarkKWOKNodeNotReady(ctx, nodeA); err != nil {
		t.Fatalf("mark nodeA not-ready label: %v", err)
	}
	if err := k8s.WaitKWOKNodeFailedWithNoSchedule(ctx, nodeA, 25*time.Second); err != nil {
		t.Fatalf("wait nodeA failed+NoSchedule (%s): %v", diagKWOKNodesAndPods(ctx, k8s, ns, []string{nodeA, nodeB}), err)
	}

	// Open raw Pod Watch before creating the Pod (ADR 0061).
	podsBase := "/api/v1/namespaces/" + ns + "/pods"
	initList, _, err := k8s.List(ctx, podsBase, nil)
	if err != nil {
		t.Fatalf("k8s list pods: %v", err)
	}
	wctx, wcancel := sim.WithTimeout(ctx, k8s.Clock(), 35*time.Second)
	defer wcancel()
	podStream, _, err := k8s.WatchRaw(wctx, podsBase, url.Values{
		"resourceVersion": {K8sMetaString(initList, "resourceVersion")},
	})
	if err != nil {
		t.Fatalf("k8s watch pods: %v", err)
	}
	defer func() { _ = podStream.Close() }()

	uSpecRec, err := work.EncodeUnitSpec(work.UnitSpec{
		Template: work.ContainerTemplate{Image: busyboxImage()},
	})
	if err != nil {
		t.Fatalf("EncodeUnitSpec: %v", err)
	}
	unitDoc := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: metaRecord(work.GroupWork, work.KindUnit, "placed", nil, "", 0)},
		{Key: "spec", Value: uSpecRec},
	}}
	krmRes, err := k8smap.ToKRM(ns, unitDoc)
	if err != nil {
		t.Fatalf("k8smap.ToKRM(unit): %v", err)
	}
	podMap := krmToMap(t, krmRes.Primary)
	podMap["spec"].(map[string]any)["nodeSelector"] = map[string]string{"k8sdiff-pool": poolLabel}
	podMap["spec"].(map[string]any)["tolerations"] = []map[string]any{
		{"key": "kwok.x-k8s.io/node", "operator": "Exists", "effect": "NoSchedule"},
	}
	createdPod, _, err := k8s.Create(ctx, podsBase, podMap)
	if err != nil {
		t.Fatalf("k8s create pod: %v", err)
	}
	createdUID := K8sMetaString(createdPod, "uid")

	// Wait until Pod is Running on any node AND watch is quiet for kwokQuiescenceWindow.
	obs, err := watchK8sPodsUntilQuiet(wctx, k8s.Clock(), podStream, createdUID, kwokQuiescenceWindow, func(ev K8sWatchEvent) bool {
		return K8sMetaString(ev.Object, "uid") == createdUID &&
			K8sNestedString(ev.Object, "spec", "nodeName") != "" &&
			K8sNestedString(ev.Object, "status", "phase") == "Running"
	})
	if err != nil {
		t.Fatalf("k8s wait pod running+quiescence (%s): %v", diagKWOKNodesAndPods(ctx, k8s, ns, []string{nodeA, nodeB}), err)
	}
	_ = podStream.Close()

	// Verify k8smap.FromKRM projection on the scheduled Pod and read post-quiescence counts.
	kPodObj, _, err := k8s.Get(ctx, podsBase+"/placed")
	if err != nil {
		t.Fatalf("k8s get placed pod: %v", err)
	}
	kProj := projectPodSpecViaK8sMap(t, kPodObj)
	kSpecRec, _ := recRecord(kProj.Doc, "spec")
	if kUnitSpec, err := work.DecodeUnitSpec(kSpecRec); err != nil || kUnitSpec.Placement == nil {
		t.Fatalf("DecodeUnitSpec(projected k8s pod): spec=%+v err=%v", kUnitSpec, err)
	}
	finalList, _, err := k8s.List(ctx, podsBase, nil)
	if err != nil {
		t.Fatalf("k8s list final pods: %v", err)
	}
	kFailedNoLive, kHealthyLive := countK8sLivePodsByNode(finalList, nodeA, nodeB)
	kRes := ProjectNodeFailureOutcome(NodeFailureOutcome{
		FailedNodeNoLive: kFailedNoLive,
		HealthyNodeLive:  kHealthyLive,
		Replacements:     obs.replacements,
		EvictionObserved: obs.evictionObserved,
	})

	// Nayutar side: run BOTH lexicographic orderings (failed-first and failed-last, ADR 0061 Decision 2).
	nFirst := ProjectNodeFailureOutcome(runNayutarNodeFailureOutcome(t, ctx, ns+"-ff", "node-a", "node-b", false, false))
	nLast := ProjectNodeFailureOutcome(runNayutarNodeFailureOutcome(t, ctx, ns+"-fl", "node-z", "node-b", false, false))

	if err := CompareEquiv("S31-failed-first", kRes, nFirst); err != nil {
		t.Fatalf("%v (%s)", err, diagKWOKNodesAndPods(ctx, k8s, ns, []string{nodeA, nodeB}))
	}
	if err := CompareEquiv("S31-failed-last", kRes, nLast); err != nil {
		t.Fatalf("%v (%s)", err, diagKWOKNodesAndPods(ctx, k8s, ns, []string{nodeA, nodeB}))
	}
}

func TestK8sDiff_S32_KWOKNodeNotReadyEvictionAndReplacement(t *testing.T) {
	k8s := mustK8sClient(t)
	ns := newIsolatedNamespace(t, k8s, "s32", nil)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 95*time.Second)
	defer cancel()

	// Two KWOK nodes (both Running, Ready=True, no admission not-ready taint).
	nodeA := newKWOKNode(t, k8s, "s32a")
	nodeB := newKWOKNode(t, k8s, "s32b")
	poolLabel := ns
	for _, n := range []string{nodeA, nodeB} {
		if _, _, err := k8s.Patch(ctx, "/api/v1/nodes/"+n, nil, ContentTypeMergePatch, map[string]any{
			"metadata": map[string]any{"labels": map[string]string{"k8sdiff-pool": poolLabel}},
		}); err != nil {
			t.Fatalf("label node %s: %v", n, err)
		}
	}

	rsBase := "/apis/apps/v1/namespaces/" + ns + "/replicasets"
	_, _, err := k8s.Create(ctx, rsBase, map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "ReplicaSet",
		"metadata":   map[string]any{"name": "evict-rs", "namespace": ns},
		"spec": map[string]any{
			"replicas": 1,
			"selector": map[string]any{"matchLabels": map[string]string{"app": "s32"}},
			"template": map[string]any{
				"metadata": map[string]any{"labels": map[string]string{"app": "s32"}},
				"spec": map[string]any{
					"nodeSelector": map[string]string{"k8sdiff-pool": poolLabel},
					"tolerations": []map[string]any{
						{"key": "kwok.x-k8s.io/node", "operator": "Exists", "effect": "NoSchedule"},
						{"key": "node.kubernetes.io/not-ready", "operator": "Exists", "effect": "NoExecute", "tolerationSeconds": 2},
						{"key": "node.kubernetes.io/unreachable", "operator": "Exists", "effect": "NoExecute", "tolerationSeconds": 2},
					},
					"containers": []map[string]any{{"name": "c", "image": busyboxImage()}},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("create rs: %v", err)
	}

	// Wait until initial Pod is Running on one of the 2 KWOK nodes.
	podsBase := "/api/v1/namespaces/" + ns + "/pods"
	var initialNode, initialPodUID, watchStartRV string
	if err := Eventually(ctx, k8s.Clock(), 25*time.Second, 250*time.Millisecond, func(pctx context.Context) (bool, error) {
		list, _, err := k8s.List(pctx, podsBase, url.Values{"labelSelector": {"app=s32"}})
		if err != nil {
			return false, err
		}
		items, _ := list["items"].([]any)
		for _, it := range items {
			m, _ := it.(map[string]any)
			if K8sNestedString(m, "status", "phase") == "Running" {
				if n := K8sNestedString(m, "spec", "nodeName"); n != "" {
					initialNode = n
					initialPodUID = K8sMetaString(m, "uid")
					watchStartRV = K8sMetaString(list, "resourceVersion")
					return true, nil
				}
			}
		}
		return false, nil
	}); err != nil {
		t.Fatalf("k8s wait initial running pod (%s): %v", diagKWOKNodesAndPods(ctx, k8s, ns, []string{nodeA, nodeB}), err)
	}
	failedNode := initialNode
	healthyNode := nodeB
	if failedNode == nodeB {
		healthyNode = nodeA
	}

	// Open raw Pod Watch BEFORE applying the KWOK chaos label (ADR 0060, ADR 0061).
	wctx, wcancel := sim.WithTimeout(ctx, k8s.Clock(), 60*time.Second)
	defer wcancel()
	podStream, _, err := k8s.WatchRaw(wctx, podsBase, url.Values{
		"resourceVersion": {watchStartRV},
		"labelSelector":   {"app=s32"},
	})
	if err != nil {
		t.Fatalf("k8s watch pods: %v", err)
	}
	defer func() { _ = podStream.Close() }()

	// Drive failedNode NotReady via KWOK's upstream node-not-ready chaos Stage (ADR 0060).
	if err := k8s.MarkKWOKNodeNotReady(ctx, failedNode); err != nil {
		t.Fatalf("mark %s not-ready label: %v", failedNode, err)
	}

	// Wait only on non-circular conditions (ADR 0061 Decision 5):
	// (i) old Pod observed DELETED (or deletionTimestamp set) on raw Watch, AND
	// (ii) Pod watch stays silent for kwokQuiescenceWindow.
	obs, err := watchK8sPodsUntilQuiet(wctx, k8s.Clock(), podStream, initialPodUID, kwokQuiescenceWindow, func(ev K8sWatchEvent) bool {
		if K8sMetaString(ev.Object, "uid") != initialPodUID {
			return false
		}
		return ev.Type == "DELETED" || K8sMetaString(ev.Object, "deletionTimestamp") != ""
	})
	if err != nil {
		t.Fatalf("k8s wait eviction+quiescence away from %s (%s): %v", failedNode, diagKWOKNodesAndPods(ctx, k8s, ns, []string{failedNode, healthyNode}), err)
	}
	_ = podStream.Close()

	finalList, _, err := k8s.List(ctx, podsBase, url.Values{"labelSelector": {"app=s32"}})
	if err != nil {
		t.Fatalf("k8s list final pods: %v", err)
	}
	kFailedNoLive, kHealthyLive := countK8sLivePodsByNode(finalList, failedNode, healthyNode)
	kRes := ProjectNodeFailureOutcome(NodeFailureOutcome{
		FailedNodeNoLive: kFailedNoLive,
		HealthyNodeLive:  kHealthyLive,
		Replacements:     obs.replacements,
		EvictionObserved: obs.evictionObserved,
	})

	// Nayutar side: run BOTH lexicographic orderings (failed-first and failed-last, ADR 0061 Decision 2).
	nFirst := ProjectNodeFailureOutcome(runNayutarNodeFailureOutcome(t, ctx, ns+"-ff", "node-a", "node-b", true, true))
	nLast := ProjectNodeFailureOutcome(runNayutarNodeFailureOutcome(t, ctx, ns+"-fl", "node-z", "node-b", true, true))

	if err := CompareEquiv("S32-failed-first", kRes, nFirst); err != nil {
		t.Fatalf("%v (%s)", err, diagKWOKNodesAndPods(ctx, k8s, ns, []string{failedNode, healthyNode}))
	}
	if err := CompareEquiv("S32-failed-last", kRes, nLast); err != nil {
		t.Fatalf("%v (%s)", err, diagKWOKNodesAndPods(ctx, k8s, ns, []string{failedNode, healthyNode}))
	}
}

// TestK8sDiff_HarnessSelfCheck validates the tagged harness's Nayutar-side schema,
// k8smap conversions, watch summary projection, and two-layer controller wiring without
// requiring an external Kubernetes cluster.
func TestK8sDiff_HarnessSelfCheck(t *testing.T) {
	nh := newNayutarHarness(t, watchcache.Config{})
	const ns = "selfcheck-ns"
	nh.registerTenant(t, ns)
	nc := nh.clientFor("user:alice")
	wlClient, plClient := nh.newControllerClients(t, ns)
	ctx := context.Background()

	// 1. Validate entryListSchemaLKAL through wire Create + Patch + orderedset.Entries.
	elObj := keyspace.Object{Group: orderedGroup, Kind: orderedKind, Name: "el-1"}
	created, err := nc.Create(ctx, ns, orderedGroup, orderedKind, entryListEnvelope("el-1", []orderedset.Item{
		{Key: "a", Value: lkal.Record{Fields: []lkal.Field{{Key: "value", Value: lkal.String("1")}}}},
		{Key: "b", Value: lkal.Record{Fields: []lkal.Field{{Key: "value", Value: lkal.String("2")}}}},
	}, "", 0))
	if err != nil {
		t.Fatalf("create entrylist: %v", err)
	}
	_, rev, _, _ := nayutarMeta(created)
	patched, err := nc.Patch(ctx, ns, elObj, []patch.Op{
		{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(rev)},
		{Kind: patch.OpSet, Path: "spec/items/b/order", Value: lkal.Int(5)},
	})
	if err != nil {
		t.Fatalf("patch entrylist: %v", err)
	}
	keys, vals, err := extractNayutarEntries(patched)
	if err != nil {
		t.Fatalf("extractNayutarEntries: %v", err)
	}
	if !slices.Equal(keys, []string{"b", "a"}) || vals["a"] != "1" || vals["b"] != "2" {
		t.Fatalf("entrylist got keys=%v vals=%v", keys, vals)
	}

	// 2. Validate k8smap ToKRM/FromKRM helpers for ConfigMap and NetworkPolicy.
	cmDoc := configMapEnvelope("cm-sc", nil, map[string]string{"k": "v"}, "", 0)
	krmCM := k8sConfigMapViaK8sMap(t, ns, cmDoc)
	projCM := projectK8sViaK8sMap(t, krmCM)
	if projCM.Tenant != ns || nayutarConfigMapData(projCM.Doc)["k"] != "v" {
		t.Fatalf("k8smap configmap roundtrip mismatch: %+v", projCM)
	}
	rulesRec, err := orderedset.FromKeyedSlice([]lkal.Record{{Fields: []lkal.Field{
		{Key: "name", Value: lkal.String("egress-0")},
		{Key: "direction", Value: lkal.Enum("egress")},
		{Key: "peerTenant", Value: lkal.String("peer-ns")},
		{Key: "protocol", Value: lkal.Enum("tcp")},
		{Key: "ports", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "min", Value: lkal.Int(8080)},
			{Key: "max", Value: lkal.Int(8080)},
		}}},
	}}}, "name")
	if err != nil {
		t.Fatalf("orderedset netpol rule: %v", err)
	}
	npDoc := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: metaRecord(netpol.ResourceGroup, netpol.ResourceKind, "egress-0", nil, "", 0)},
		{Key: "spec", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "intraTenant", Value: lkal.Enum("deny")},
			{Key: "rules", Value: rulesRec},
		}}},
	}}
	basePol, priPol := k8sNetpolViaK8sMap(t, ns, npDoc)
	if K8sMetaString(basePol, "name") != k8smap.DefaultDenyPolicyName {
		t.Fatalf("baseline policy name = %q, want %q", K8sMetaString(basePol, "name"), k8smap.DefaultDenyPolicyName)
	}
	if projNP := projectK8sViaK8sMap(t, priPol); projNP.Tenant != ns {
		t.Fatalf("projected netpol tenant = %q, want %q", projNP.Tenant, ns)
	}

	// 3. Validate two-layer controller wiring (workload -> unit -> placement -> eviction).
	if _, err := nc.Create(ctx, ns, work.GroupWork, work.KindWorkload, workloadEnvelope("sc-wl", nil, 1, busyboxImage(), "", 0)); err != nil {
		t.Fatalf("create workload: %v", err)
	}
	for range 2 {
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, ns, "sc-wl"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile: %v", err)
		}
	}
	r0, err := nh.liveness.Register(ctx, "node-a", "rack-1", 10)
	if err != nil {
		t.Fatalf("register node-a: %v", err)
	}
	if _, err := nh.liveness.SetReady(ctx, r0, 11); err != nil {
		t.Fatalf("ready node-a: %v", err)
	}
	if err := controller.ExecutePlacementReconcile(ctx, plClient, ns, "sc-wl-0"); err != nil {
		t.Fatalf("initial placement: %v", err)
	}
	r1, err := nh.liveness.Register(ctx, "node-b", "rack-1", 12)
	if err != nil {
		t.Fatalf("register node-b: %v", err)
	}
	if _, err := nh.liveness.SetReady(ctx, r1, 13); err != nil {
		t.Fatalf("ready node-b: %v", err)
	}
	r0, _ = nh.liveness.Get(ctx, "node-a")
	if _, err := nh.liveness.SetNotReady(ctx, r0, 20); err != nil {
		t.Fatalf("notready node-a: %v", err)
	}
	r0, _ = nh.liveness.Get(ctx, "node-a")
	if out, err := nh.liveness.GrantEviction(ctx, r0, 22, 2); err != nil || out != liveness.Committed {
		t.Fatalf("GrantEviction: %v %v", out, err)
	}
	if err := controller.ExecutePlacementReconcile(ctx, plClient, ns, "sc-wl-0"); err != nil {
		t.Fatalf("eviction placement: %v", err)
	}
	if wlClient.ScopeViolations() != 0 || plClient.ScopeViolations() != 0 {
		t.Fatalf("unexpected scope violations: wl=%d pl=%d", wlClient.ScopeViolations(), plClient.ScopeViolations())
	}
	uDoc, err := nc.Get(ctx, ns, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "sc-wl-0"}, 0)
	if err != nil {
		t.Fatalf("get unit: %v", err)
	}
	uSpecRec, _ := recRecord(uDoc, "spec")
	uSpec, err := work.DecodeUnitSpec(uSpecRec)
	if err != nil || uSpec.Placement == nil || uSpec.Placement.Node != "node-b" || uSpec.Placement.Epoch != 2 {
		t.Fatalf("unexpected post-eviction placement: %+v err=%v", uSpec.Placement, err)
	}

	// 4. Validate independent SummarizeK8sWatchStream / SummarizeNayutarWatchStream projection
	//    and Secret k8smap roundtrip.
	secDoc := secretEnvelope("sec-sc", nil, map[string]string{"v": "0"}, "", 0)
	krmSec := k8sSecretViaK8sMap(t, ns, secDoc)
	projSec := projectK8sViaK8sMap(t, krmSec)
	if projSec.Tenant != ns || nayutarSecretData(projSec.Doc)["v"] != "0" {
		t.Fatalf("k8smap secret roundtrip mismatch: %+v", projSec)
	}
	evA := []StreamEvent{
		{Type: StreamAdded, Key: K8sRootCACertConfigMapName, Rev: 1, Fingerprint: ""},
		{Type: StreamAdded, Key: "a", Rev: 2, Fingerprint: "1"},
		{Type: StreamBookmark, Rev: 3, InitialEventsEnd: true},
		{Type: StreamModified, Key: "a", Rev: 4, Fingerprint: "2"},
	}
	evB := []StreamEvent{
		{Type: StreamAdded, Key: "a", Rev: 100, Fingerprint: "1"},
		{Type: StreamBookmark, Rev: 101, InitialEventsEnd: true},
		{Type: StreamModified, Key: "a", Rev: 105, Fingerprint: "2"},
	}
	nSum, err := SummarizeNayutarWatchStream(evB, true)
	if err != nil {
		t.Fatalf("SummarizeNayutarWatchStream: %v", err)
	}
	if err := CompareEquiv("selfcheck-watch", SummarizeK8sWatchStream(evA, true), nSum); err != nil {
		t.Fatalf("SummarizeK8sWatchStream/SummarizeNayutarWatchStream mismatch: %v", err)
	}
	if _, err := SummarizeNayutarWatchStream(evA, true); err == nil {
		t.Fatal("SummarizeNayutarWatchStream accepted kube-root-ca.crt")
	}

	// 5. Verify ProbeTCPFromPod propagates exec/infrastructure errors rather than returning (false, nil).
	badK8s, err := NewK8sClient(K8sConfig{
		Server:         "https://127.0.0.1:9",
		KubeconfigPath: "/nonexistent/kubeconfig-selfcheck",
		Clock:          sim.RealClock(),
	})
	if err != nil {
		t.Fatalf("NewK8sClient(selfcheck): %v", err)
	}
	if ok, perr := badK8s.ProbeTCPFromPod(ctx, "default", "missing", "127.0.0.1", 8080); perr == nil || ok {
		t.Fatalf("ProbeTCPFromPod(broken kubeconfig) = (%v, %v), want (false, non-nil error)", ok, perr)
	}

	// 6. Verify ADR 0061 Nayutar-side role-projected S31 and S32 outcomes in both lexicographic orderings.
	wantS31 := NodeFailureOutcome{FailedNodeNoLive: true, HealthyNodeLive: 1, Replacements: 0, EvictionObserved: false}
	wantS32 := NodeFailureOutcome{FailedNodeNoLive: true, HealthyNodeLive: 1, Replacements: 1, EvictionObserved: true}
	if got := runNayutarNodeFailureOutcome(t, ctx, "sc-s31-ff", "node-a", "node-b", false, false); got != wantS31 {
		t.Fatalf("S31 failed-first = %+v, want %+v", got, wantS31)
	}
	if got := runNayutarNodeFailureOutcome(t, ctx, "sc-s31-fl", "node-z", "node-b", false, false); got != wantS31 {
		t.Fatalf("S31 failed-last = %+v, want %+v", got, wantS31)
	}
	if got := runNayutarNodeFailureOutcome(t, ctx, "sc-s32-ff", "node-a", "node-b", true, true); got != wantS32 {
		t.Fatalf("S32 failed-first = %+v, want %+v", got, wantS32)
	}
	if got := runNayutarNodeFailureOutcome(t, ctx, "sc-s32-fl", "node-z", "node-b", true, true); got != wantS32 {
		t.Fatalf("S32 failed-last = %+v, want %+v", got, wantS32)
	}
}
