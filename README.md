# Nayutar

**English** | [日本語](README.ja.md)

Nayutar is a container orchestrator that aims to be a **full alternative to Kubernetes**. It is at an early stage: the core libraries, minimal workload/controller libraries and single-unit container execution are built and verified, while the control-plane server binary, full scheduler and cluster CLI are not built yet.

> [!IMPORTANT]
> **You cannot deploy cluster workloads with Nayutar yet.** There is no API server binary, no cluster CLI and no full scheduler; the workload and placement controllers exist only as Go libraries today.
>
> Today Nayutar is a set of Go libraries — store, tenant isolation, watch cache, node failure detection, resource model with leaf-path ownership, HTTP/2 wire layer, simulation boundaries, containerd execution, default-deny `nftables` network policy, minimal workload kinds, a two-layer controller SDK and KRM-to-LKAL mapping — plus `lk-node`, which runs one container unit from a local `.lkal` file. You can call the libraries from Go and run the checks that verify them. This README shows how.

## Contents

- [Get started](#get-started)
- [Words you will meet](#words-you-will-meet)
- [What exists and what does not](#what-exists-and-what-does-not)
- [How Nayutar is verified](#how-nayutar-is-verified)
- [Roadmap](#roadmap)
- [Repository layout](#repository-layout)
- [Learn more](#learn-more)
- [Prior art](#prior-art)

## Get started

Steps 1 and 2 need only Go 1.27.3 or newer. Steps 3 and 4 are optional and need one more tool each.

### 1. Get the code and run the tests

```sh
git clone https://github.com/Kaikei-e/Nayutar.git
cd Nayutar
go test ./...
```

Every package should end with `ok`. This step needs no etcd and no Lean.

### 2. Store your first objects

This program registers a tenant, declares two kinds of resource, and stores one object of each. It uses the in-memory store, so nothing needs to be running.

Save it as `tour/main.go` inside the clone:

```go
package main

import (
	"context"
	"fmt"
	"log"

	lkal "github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
)

// A schema says what a kind of resource may contain.
const workloadSchema = `@lkal "0.1"
lkal-schema = "0.3"

root {
  field "spec" {
    type = .record
    field "replicas" { type = .int, min = 0, default = 2 }
    field "image" { type = .string, required = true }
    field "creds" { type = .ref, targets = [&secret] }
  }
}
`

const secretSchema = `@lkal "0.1"
lkal-schema = "0.3"

root {
  field "spec" {
    type = .record
    field "data" { type = .string }
  }
}
`

// A declaration is what a person writes.
const secret = `@lkal "0.1"

meta { kind = "secret", name = "db-creds" }
spec { data = "s3cr3t" }
`

const workload = `@lkal "0.1"

meta { kind = "workload", name = "web" }
spec {
  image = "ghcr.io/acme/web:1.5.0"
  creds = &secret/%s
}
`

type allowAll struct{}

func (allowAll) Authorize(refs.Request) bool { return true }

func main() {
	ctx := context.Background()

	registry := tenant.NewRegistry(memstore.New())
	must(registry.Register(ctx, "acme"))
	view, err := registry.View(ctx, "acme")
	must(err)

	objects := resource.NewObjects(view, resource.Config{
		Tenant: "acme",
		Schemas: resource.Schemas{
			"workload": kind("workload.schema.lkal", workloadSchema),
			"secret":   kind("secret.schema.lkal", secretSchema),
		},
		Authorizer: allowAll{},
	})
	alice := identity.Principal{Type: "User", ID: "alice"}

	// A reference to an object that does not exist is rejected.
	_, err = objects.Create(ctx, alice, parse(fmt.Sprintf(workload, "missing")))
	fmt.Println("dangling reference:", err)

	_, err = objects.Create(ctx, alice, parse(secret))
	must(err)
	created, err := objects.Create(ctx, alice, parse(fmt.Sprintf(workload, "db-creds")))
	must(err)

	out, err := resource.Encode(created)
	must(err)
	fmt.Printf("created: %s\n", out)
}

func kind(name, src string) *resource.KindSchema {
	ks, err := resource.CompileKindSchema(name, []byte(src))
	must(err)
	return ks
}

func parse(src string) lkal.Record {
	f, err := lkal.Parse("input.lkal", []byte(src))
	must(err)
	return f.Data()
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
```

Run it:

```sh
go run ./tour
```

```text
dangling reference: refs: notFound: spec/creds &secret/missing: target object not found
created: {"$lkal":"0.1","meta":{"kind":"workload","name":"web","uid":"bad176a3-5652-4b0b-92a2-fe9ad3e8b27c","generation":1,"revision":4},"spec":{"image":"ghcr.io/acme/web:1.5.0","creds":{"$ref":"secret/db-creds"},"replicas":2}}
```

The `uid` differs on every run. Three things happened that the declaration did not ask for:

- **The broken reference was refused.** The first workload pointed at a secret that did not exist, so the write failed and nothing was stored.
- **The default was filled in.** The declaration has no `replicas`. The schema says the default is 2, and the stored object has `replicas: 2`.
- **The server set its own fields.** `uid`, `generation` and `revision` come from the store. A write that tries to set them is rejected.

The example allows every reference. [`core/resource/refcedar`](core/resource/refcedar) provides an authorizer that decides with [Cedar](https://docs.cedarpolicy.com/) policies.

Delete the `tour` directory when you are done. The API is not stable and will change.

### 3. Run the same program on etcd (optional)

The store is a contract, and etcd is one implementation of it. This step needs etcd v3.6.16.

Download etcd and point Nayutar at it (Linux x86-64 shown):

```sh
curl -fsSL https://github.com/etcd-io/etcd/releases/download/v3.6.16/etcd-v3.6.16-linux-amd64.tar.gz | tar xz
export NAYUTAR_ETCD_BIN="$PWD/etcd-v3.6.16-linux-amd64/etcd"
```

Start a local 3-member cluster and leave it running. Its members are declared in [`config/dev.lkal`](config/dev.lkal).

```sh
go run ./cmd/dev-etcd -data-dir "$(mktemp -d)"
```

In `tour/main.go`, replace the `memstore` import with these two:

```go
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore"
	clientv3 "go.etcd.io/etcd/client/v3"
```

and replace the line that creates the registry with:

```go
	client, err := clientv3.New(clientv3.Config{Endpoints: []string{"http://127.0.0.1:12379"}})
	must(err)
	defer client.Close()
	registry := tenant.NewRegistry(etcdstore.New(client))
```

Run `go run ./tour` in another terminal. The output is the same, and the keys are now in etcd:

```sh
etcd-v3.6.16-linux-amd64/etcdctl --endpoints=http://127.0.0.1:12379 get --prefix / --keys-only
```

```text
/sys/tenants/acme
/t/acme/o/core/secret/db-creds
/t/acme/o/core/workload/web
/t/acme/own/core/secret/db-creds
/t/acme/own/core/workload/web
/t/acme/ref/secret/db-creds/workload/web
```

Everything the tenant owns is under `/t/acme/`: `o/` holds the objects, `own/` records who owns each leaf path (written in the same transaction), and `ref/` is the back-reference index recording that `web` refers to `db-creds`.

With etcd available you can also run the tests that kill members and partition the network:

```sh
go test -tags etcd ./core/store/... ./core/liveness/ ./core/resource/ ./core/wire/ ./core/controller/
```

### 4. Check the specifications (optional)

The behaviour you saw in step 2 is specified in Lean 4. This step needs Lean through [`elan`](https://github.com/leanprover/elan), which installs the version the repository pins.

```sh
# Build the Lean models and proofs
(cd spec && lake build)

# Run random operations on both the Go code and the Lean models, and compare
go test -tags drt ./core/drt/...
```

One more check confirms that every proof proves the theorem as the maintainer stated it. It needs `bwrap` ([bubblewrap](https://github.com/containers/bubblewrap), with unprivileged user namespaces):

```sh
(cd spec && lake comparator)
```

The complete list of verification commands is in [`AGENTS.md`](AGENTS.md#検証コマンド).

## Words you will meet

| Word | Meaning |
| --- | --- |
| **LKAL** | The language for declarations and configuration (`.lkal`). Nayutar uses it where Kubernetes uses YAML. See [LKAL](https://github.com/Kaikei-e/LKAL). |
| **Tenant** | The unit of isolation. Every key a tenant owns is under `/t/<tenant>/`. |
| **Kind** | A type of resource, such as `workload` or `secret`. A schema defines each kind. |
| **Envelope** | The fixed shape of every resource: `meta` (identity), `spec` (what you want) and `status` (what was observed). |
| **Reference** | A typed pointer from one object to another, written `&secret/db-creds`. It is checked when it is written and cannot leave its tenant. |
| **Leaf-path ownership** | At most one actor owns each leaf field in `meta/labels` and `spec`, stored under `/t/<tenant>/own/...` so several actors can `apply` and `prune` one object without overwriting each other. |
| **Store contract** | The interface every backend implements: a subset of the etcd v3 API without leases. `memstore` and `etcdstore` implement it. |
| **DRT** | Differential random testing. The same random operations run on the Go code and on the Lean model, and the results must match. |
| **Verification gate** | A stage of the project, G0 to G4, that is passed by meeting measurable criteria. |
| **ADR** | A decision record in [`docs/ADR/`](docs/ADR/). Every design decision is written there before the code. |

## What exists and what does not

These are Go libraries with tests, plus `lk-node` for running a single container unit from a local `.lkal` file. There is no standalone API server binary yet.

| Area | What it does | Code |
| --- | --- | --- |
| Store contract | A subset of the etcd v3 API without leases, with an in-memory implementation and an etcd v3.6 adapter (`ErrTooLarge` and `ErrInvalidArgument` are guaranteed unapplied). | [`core/store`](core/store) |
| Encryption at rest | Wraps `store.Store` with `NYTRENC1` single-envelope AES-256-GCM encryption at rest (encrypting tenant `core/secret` and `/sys/ca/signers/` keys by default), local KEK keyrings, and re-encryption helpers. | [`core/store/crypto`](core/store/crypto) |
| Tenant keyspace | Puts every key of a tenant under one prefix. A registry fences writes, so a write that arrives after its tenant is deleted is refused. | [`core/store/keyspace`](core/store/keyspace), [`core/store/tenant`](core/store/tenant) |
| Watch cache | Serves reads, snapshots at an exact revision and watches from memory, with one cache per tenant and kind. | [`core/store/watchcache`](core/store/watchcache) |
| Lease-free leader election | Implements lease-free two-key CAS leader election under `/sys/leaders`, term `modRev` fencing, and gate replica heartbeat tracking ([ADR 0110](docs/ADR/0110-decide-how-control-plane-controllers-and-the-scheduler-run-replicated-without-store-leases.md), `accepted`). | [`core/leader`](core/leader) |
| Built-in CA & join tokens | Implements the built-in two-tier PKI profile, X.509-SVID issuance and verification, PKCS #10 CSR verification, one-time node join tokens, four-phase CA rotation, and renewal scheduling helpers. | [`core/ca`](core/ca) |
| Workload identity & SPIFFE ID | Pure canonical SPIFFE ID parsing and formatting across all 7 principal kinds, 1:1 mapping to the Cedar `Principal`, prefix-partitioned injective ownership `ActorID` mapping (`DefaultActorID` / `ValidateActorBinding`) enforced across all 8 ownership write entrances with non-`Nayutar::Unit` static Cedar `Nayutar::Tenant` ancestors forbidden ([ADR 0131](docs/ADR/0131-enforce-injective-prefix-partitioned-actorid-mapping-at-ownership-entrances-and-forbid-non-unit-cedar-tenant-ancestors.md), `accepted`), `CheckTenant`, and `IsReservedPrincipalType` (paired with a Lean model and DRT). | [`core/identity`](core/identity) |
| Node liveness | Detects failed nodes from in-memory heartbeats and writes only confirmed state changes to the store. | [`core/liveness`](core/liveness) |
| Node health & cordon | Manages cluster-wide node device/link health and placement cordon records under `/sys/node-health/<node>` via CAS transitions with automatic empty-record deletion. | [`core/nodehealth`](core/nodehealth) |
| Host port registry | Manages `/sys/host-ports/...` conflict-free host-port binding records, allowed-range checks, and CAS delta plans for unit placement. | [`core/hostport`](core/hostport) |
| Resource envelope & patch | Fixes the shape of every resource (`meta`, `spec`, `status`), separates writes of intent from writes of status, and applies path patches and diffs across both entrances. | [`core/resource/envelope`](core/resource/envelope), [`core/resource/patch`](core/resource/patch) |
| Kind schemas & ordered sets | Validates each kind with LKAL v0.3 schemas (including creation-only `meta` subschema checks via `KindSchema.validateMeta`), fills in defaults, derives reference rules and checks ordered record sets (`order` leaf). | [`core/resource`](core/resource), [`core/resource/orderedset`](core/resource/orderedset) |
| Reference checks | Checks each new reference (and optional Cedar policy) when it is written, in the same transaction as the object and its back-reference index. | [`core/resource/refs`](core/resource/refs), [`core/resource/refcedar`](core/resource/refcedar) |
| Leaf-path ownership & write contract | Stores per-leaf ownership in a compact trie under `/t/<tenant>/own/...` and updates object, ownership and back-references in one CAS transaction (`apply`, `apply-exact`, `prune`, `adopt`, `release`, `explain`). Across all 11 object write entrances (`Create`, `Update`, `UpdateStatus`, `Patch`, `PatchStatus`, `Apply`, `Prune`, `ApplyExact`, `Adopt`, `Release`, `Delete`; `ApplyExact` added by [ADR 0094](docs/ADR/0094-add-an-atomic-apply-and-prune-entrance-to-leaf-path-ownership-and-use-it-in-the-workload-controller.md)), failed `Txn` calls return indeterminate `K502` excluding the 5 exclusion classes fixed by [ADR 0126](docs/ADR/0126-map-post-rejection-tenant-and-leader-fence-read-failures-to-errreadfailed-instead-of-k502-across-all-eleven-write-entrances.md) (`leader.ErrStaleTerm` per [ADR 0110](docs/ADR/0110-decide-how-control-plane-controllers-and-the-scheduler-run-replicated-without-store-leases.md); `tenant.ErrFenced`; fence read failures `tenant.ErrFenceReadFailed` and `leader.ErrFenceReadFailed` mapped to `ErrReadFailed`; `store.ErrTooLarge`; and `store.ErrInvalidArgument`), pre-`Txn` read failures return `ErrReadFailed`, versioned `Apply`/`ApplyExact`/`Prune` on absent targets returns CAS conflict, and `Apply` supports a `CreateOnly` precondition ([ADR 0052](docs/ADR/0052-extend-object-writes-with-indeterminate-outcomes-on-every-entrance-a-revision-conflict-for-absent-targets-and-a-create-only-apply-precondition.md), 0094, 0110, 0126, all `accepted`). | [`core/resource/ownership`](core/resource/ownership), [`core/resource`](core/resource) |
| HTTP/2 wire layer | Serves and watches resources, patches and ownership subresources over HTTP/2 (`h2` and prior-knowledge `h2c`) in single-line LKAL-JSON, with a Go client; maps `K502` to HTTP 503 with code, `ErrReadFailed` to HTTP 503 without code, `leader.ErrStaleTerm` to HTTP 412 `staleTerm`, and versioned `Apply`/`ApplyExact`/`Prune` absent targets or `createOnly` collisions to HTTP 409 `casConflict`. | [`core/wire`](core/wire) |
| Node container execution | Drives containerd v2.3 (the LTS line) directly without CRI or `PodSandbox`, chaining Linux `netns` and CNI plugins with LIFO teardown on failure; restricts workload mounts to `bind`/`tmpfs` with forced `nosuid`/`nodev`, tenant-scoped `mountPolicy` allowlists and Linux `openat2` host-path verification ([ADR 0127](docs/ADR/0127-restrict-workload-mount-types-options-host-bind-paths-with-a-tenant-scoped-node-allowlist-and-reject-k8smap-hostpath.md), `accepted`). | [`core/node`](core/node), [`cmd/lk-node`](cmd/lk-node) |
| Default-deny network policy | Isolates tenants on per-tenant Linux bridges (`nbr-*`) without `br_netfilter`, requires mutual egress/ingress allow rules across tenants, and applies `nftables` rulesets (with source, bridge-family, host-input guards, and `fib daddr type local` plus `sim.Net.InterfaceAddrs()` local-address preflight on specific-`hostIP` host-port DNAT rules; [ADR 0128](docs/ADR/0128-require-local-address-locality-in-hostport-dnat-rules-and-node-preflight-via-sim-net.md), `accepted`) atomically via `nft -f -`. | [`core/netpol`](core/netpol) |
| Simulation boundaries | Routes clock, network, disk and randomness through `core/sim` interfaces (enforced by an AST check) and replays multi-subsystem fault scenarios on a deterministic event queue. | [`core/sim`](core/sim), [`core/sim/clustersim`](core/sim/clustersim) |
| Workload kinds | Defines minimal LKAL v0.3 schemas for `workload`, `unit`, `secret` and `configmap` (including a creation-only 59-byte `meta/name` bound in `workload.schema.lkal` so derived unit names fit the 63-byte node unit ID limit; [ADR 0071](docs/ADR/0071-bound-workload-names-to-59-bytes-so-that-every-derived-unit-name-is-a-valid-node-unit-id-and-object-name.md), [ADR 0088](docs/ADR/0088-enforce-kind-level-meta-schema-validation-on-creation-and-apply-max-length-59-to-workload-meta-name.md), `accepted`), separates owner and placement subtrees, and projects units to node definitions. | [`core/work`](core/work) |
| Controller SDK | Provides pure two-layer reconciliation cores (`workload` and `placement`) with Go `specRank` monotonicity property tests, client-boundary-only fail-closed `InScope` scoping (deep-copied scopes and `RefSourceKinds`), 3-class write-failure handling (`casConflict` / indeterminate `K502` / fail-closed) separated from read failures, 5-entrance RoC with dependent-input re-evaluation and `CreateOnly`, a synchronous `RunnerCore` with per-key exponential backoff requeue and periodic resync, and fail-closed continuation with pure-core status reason recording ([ADR 0051](docs/ADR/0051-redefine-the-controller-sdk-contract-with-client-side-scoping-three-class-write-failure-handling-with-requeue-and-a-stated-progress-assumption.md), [ADR 0069](docs/ADR/0069-factor-the-controller-runner-s-enqueue-mapping-per-key-step-and-requeue-decision-into-a-synchronous-part-shared-by-the-production-runner-and-the-clustersim-harness.md), `accepted`; not wired into a production binary yet). | [`core/controller`](core/controller) |
| KRM ↔ LKAL mapping | Pure bidirectional conversion between five Kubernetes v1.37 KRM kinds and Nayutar envelopes, rejecting silent loss in strict mode, recording dropped fields in oracle mode, and rejecting `hostPath` volumes as unsupported ([ADR 0127](docs/ADR/0127-restrict-workload-mount-types-options-host-bind-paths-with-a-tenant-scoped-node-allowlist-and-reject-k8smap-hostpath.md), `accepted`). | [`core/k8smap`](core/k8smap) |

Not built yet:

- **API server binary, authentication, server-side authorization wiring and cluster CLI.** `core/wire` provides the HTTP/2 handler and client library, `core/ca` provides the built-in CA and X.509-SVID library, `core/identity` provides the SPIFFE ID and Cedar principal mapping library, and `lk-node` reads a local `.lkal` file, but there is no control-plane server binary, server-side mTLS authentication or server-side Cedar authorization wiring ([ADR 0112](docs/ADR/0112-authenticate-every-api-call-with-spiffe-mtls-and-authorize-it-server-side-with-cedar-including-node-restriction.md), `proposed`), `/x/` schema storage, or cluster CLI yet.
- **Cross-tenant `Export` and `Binding`** with `identityHash` verification (intra-tenant reference-checked reads exist in `core/controller`; cross-tenant binding checks remain an extension point).
- **Full scheduler, runnable control-plane wiring, ADR 0046 completion (`ClassifyWriteError` unification) and verified Kubernetes differential oracle.** `core/work` and `core/controller` provide minimal workload/placement libraries, `core/sim/clustersim` implements the `iter.Pull` controller runtime verification suite (ADRs 0062–0066, 0070, 0073 and 0074, `accepted`; ADR 0066's live Lean–Go `esr` DRT run for rank/matched ops awaits CI/`lake`), and `core/k8sdiff` holds an unverified 33-scenario skeleton against Kubernetes v1.37 (scenario ADRs 0058–0061, 0068 and 0083–0086 are `accepted`, but no CI real-cluster pass is recorded yet per [ADR 0048](docs/ADR/0048-withdraw-the-realized-status-of-the-kubernetes-differential-oracle-until-every-scenario-passes-on-a-real-cluster.md)). The strengthened Lean ESR model's 19 theorems (`Nayutar.Esr`; ADRs 0053–0057, 0067, 0071 and 0072, `accepted`) are proved and checked by `lake comparator`, but per [ADR 0046](docs/ADR/0046-correct-the-esr-and-core-claims-of-adr-0039-to-the-model-actually-proved-and-fix-the-conditions-for-strengthening-it.md) the strong ESR/CORE claim is not made until D2(e) (unifying production `ClassifyWriteError` with the DRT-checked decision function) and a superseding ADR (D4) are in place; resource-aware scheduling and connecting `lk-node` to a control plane also remain.
- **Node storage (`CSI Node`), multi-container shared `netns` and multi-node routing.**
- **YAML import CLI** for Helm charts, Kubernetes manifests and Compose files (`core/k8smap` maps plain JSON KRM trees for five kinds, not YAML files).

## How Nayutar is verified

One developer builds Nayutar together with AI coding agents. One person cannot review everything the agents write, so the maintainer owns the specifications and machines check the code against them.

| Check | What it does | Scope today |
| --- | --- | --- |
| **Lean 4 proofs** | Models of the core state machines live in [`spec/`](spec), with theorems about them. `lake comparator` checks that each proof proves the theorem as stated, using only `[propext, Quot.sound, Classical.choice]`. | 118 theorems: ESR 19 (strengthened model — store-wide monotone `rev`, per-kind snapshot caches, op-by-op call discipline, weak-fairness-only two-layer model convergence, open `envBudget` specs, machine closure, non-stuttering witness and direct pure-core `InScope` theorems; ADRs 0053–0057, 0067, 0071 and 0072 `accepted`; per [ADR 0046](docs/ADR/0046-correct-the-esr-and-core-claims-of-adr-0039-to-the-model-actually-proved-and-fix-the-conditions-for-strengthening-it.md) the strong ESR/CORE claim is not made until D2(e) and a superseding ADR); ownership 16; node lifecycle 15; envelope, patch and network policy 10 each; liveness and ordered sets 9 each; references 8; KRM mapping 5; watch cache 4; framework fixture 3 |
| **Differential random testing** | Runs random operations on the Go code and the Lean model, and compares every step. | 15 suites, 1,000 cases each on pull requests and 10,000 on pushes to `main` (with 4-shard parallel etcd `store` DRT; `esr` suite has 0 known model divergences) |
| **Linearizability and fault injection** | Checks operation histories with Porcupine, in memory on every `go test` and on a real 3-member etcd cluster while members are killed, the majority is lost, or the network is partitioned. | Store, watch cache |
| **Contract tests on etcd** | Runs the same tests that pass in memory against a real 3-member etcd cluster, without faults. | Liveness registry, resource objects, HTTP/2 wire layer, Controller SDK (wired into CI `store-etcd`) |
| **Deterministic simulation** | Replays multi-fault scenarios through `core/sim` on a seeded event queue and checks 100-run trace-hash determinism, with and without the race detector. | Cluster integration (`clustersim`, including two-layer controllers), node liveness (`livesim`), node lifecycle (`nodesim`) |
| **Kernel and runtime integration** | Runs real `containerd` + `runc`, Linux `netns`, CNI bridges and `nftables` rulesets (including spoofing, intra-bridge L2 and host-input guards) on Linux in CI. | Node runtime (`containerd` 2.3 LTS), network policy (23 `nftables` tests) |
| **Known-vulnerability scan** | Runs `govulncheck` on the module and its tests, including the `drt`, `etcd`, `containerd`, `nftables` and `k8sdiff` build tags, and fails on vulnerabilities the code can reach. | Every change |
| **Kubernetes as an oracle** | Compares behaviour with Kubernetes v1.37. | Skeleton in `core/k8sdiff` (33 scenarios) and `k8s-diff.yml`; scenario ADRs 0058–0061, 0068 and 0083–0086 are `accepted`, but unverified on a real cluster in CI ([ADR 0048](docs/ADR/0048-withdraw-the-realized-status-of-the-kubernetes-differential-oracle-until-every-scenario-passes-on-a-real-cluster.md)) |

Agents may write proofs but not theorem statements, any Lean model transitively imported by `Statements/`, the agent harness, its hook wiring, `.github/`, or the theorem-guard and CI-shape checks ([ADR 0130](docs/ADR/0130-protect-agent-harness-hooks-and-ci-workflows-locally-and-gate-harness-rebuilds-on-a-source-manifest.md), `accepted`). Hooks in [`scripts/agent-harness/`](scripts/agent-harness) (launching a parity-tested Go binary in [`cmd/nayutar-harness`](cmd/nayutar-harness) rebuilt in an isolated staging directory only when its sources match the user-recorded SHA-256 manifest `scripts/agent-harness/sources.sha256`) stop an agent from editing protected files and enforce a fail-closed shell guard backed by a shared Go/Python regression corpus in [`internal/agentharness/policy`](internal/agentharness/policy) ([ADR 0129](docs/ADR/0129-harden-the-shell-guard-with-fail-closed-parsing-bypass-normalization-and-a-shared-regression-corpus.md), `accepted`), and [`cmd/check-protected-theorems`](cmd/check-protected-theorems) verifies the protected closure against Lean's own import resolver ([ADR 0042](docs/ADR/0042-protect-lean-product-models-transitively-imported-by-statements-to-close-adr-0021-review-trigger-4.md), [ADR 0049](docs/ADR/0049-derive-the-protected-model-closure-from-lean-import-resolution-and-fail-closed-on-unparsed-headers.md)). On GitHub, [`CODEOWNERS`](.github/CODEOWNERS) assigns the specifications, the workflows and the guards to the maintainer, and the CI, Lean and DRT workflows run on every pull request and every push to `main`. [`core/ci_test.go`](core/ci_test.go) fails if one of these three workflows gains a path or event filter, a branch other than `main`, or an `if:` key. [ADR 0021](docs/ADR/0021-guard-the-trust-root-of-the-theorem-statements-on-the-server-and-run-the-lean-and-drt-workflows-on-every-change.md) counts this server-side guard only once a ruleset on `main` requires these checks, and that setting lives outside the repository.

## Roadmap

Work is organised by verification gates, not by releases.

| Gate | Focus |
| --- | --- |
| **G0** (current) | Specifications and test harnesses. In progress, not passed yet. |
| **G1** | One cluster at scale: 10,000 simulated nodes |
| **G2** | Many tenants at scale: 50,000 simulated nodes and 1,000 tenants |
| **G3–G4** | Later stages. Their criteria are not written yet. |

The node counts are initial targets and may change.

### Where G0 stands

[ADR 0018](docs/ADR/0018-define-the-g0-verification-gate-pass-criteria.md) lists what G0 requires. The table shows what exists for each requirement today. It does not claim that the gate or any requirement is met.

| Requirement | Today |
| --- | --- |
| Differential tests against Kubernetes v1.37 on kind: 30 or more scenarios with no false positives | 33-scenario skeleton in `core/k8sdiff` and `k8s-diff.yml`; scenario ADRs 0058–0061, 0068 and 0083–0086 are `accepted`, but no CI real-cluster pass is recorded yet ([ADR 0048](docs/ADR/0048-withdraw-the-realized-status-of-the-kubernetes-differential-oracle-until-every-scenario-passes-on-a-real-cluster.md)) |
| Lean–Go DRT for the store and watch: 1,000 cases | The `store` and `watchcache` suites run in CI |
| Lean–Go DRT for ownership CAS: 1,000 cases | The `ownership` suite runs in CI |
| Four watch invariants proved in Lean | Proved: no loss, no duplicates, order preserved, monotone bookmarks |
| A proof of the ownership CAS protocol model | 16 protected theorems on the CAS plan and protocol |
| End-state reachability (ESR) proved on an abstract state machine in Lean | 19 protected theorems in `Nayutar.Esr` on the strengthened model (store-wide monotone `rev`, per-kind snapshot caches, op-by-op call discipline, weak-fairness-only two-layer model convergence, open `envBudget` specs, machine closure, non-stuttering witness and direct pure-core `InScope`; ADRs 0053–0057, 0067, 0071 and 0072 are `accepted`), proved and verified by `lake comparator` with `[propext, Quot.sound, Classical.choice]`, plus `clustersim` coroutine runtime verification (ADRs 0062–0066, 0070, 0073 and 0074, `accepted`; ADR 0066 live Lean–Go `esr` DRT run awaits CI/`lake`); per [ADR 0046](docs/ADR/0046-correct-the-esr-and-core-claims-of-adr-0039-to-the-model-actually-proved-and-fix-the-conditions-for-strengthening-it.md) the strong ESR/CORE claim is not made until D2(e) (production `ClassifyWriteError` unified with the DRT-checked decision function) and a superseding ADR (D4) |
| DRT volume in CI: 1,000 cases per pull request, 10,000 after merge | In place |
| A deterministic simulator (no numeric criterion) | `core/sim` with `clustersim`, `livesim` and `nodesim` |

## Repository layout

```text
.github/                CI workflows, CODEOWNERS, Dependabot
cmd/                    dev-etcd launcher, lk-node unit runner, protected-theorem checker, Go agent harness
config/                 Development environment declared in LKAL
core/
  ca/                   Built-in two-tier PKI, X.509-SVID issuance/verification, node join tokens, and CA rotation
  controller/           Controller SDK: pure reconciliation cores, InScope scoping, RoC, RunnerCore
  drt/                  Differential random tests between Go and Lean (including sharded etcd DRT)
  hostport/             Host-port binding registry (/sys/host-ports/...), range checks, and CAS delta plans
  identity/             Canonical SPIFFE ID parsing, 1:1 mapping to the Cedar Principal and a mapping to the ownership ActorID
  k8sdiff/              Kubernetes v1.37 differential oracle skeleton (unverified on a real cluster)
  k8smap/               Bidirectional Kubernetes v1.37 KRM ↔ LKAL path mapping
  leader/               Lease-free two-key CAS leader election and term fencing
  liveness/             Node liveness: detector, registry, simulator
  netpol/               Default-deny network policy compiler, LKAL schemas, nftables enforcer
  node/                 Direct containerd v2.3 runner, Linux netns, CNI chaining, simulator
  nodehealth/           Node device/link health and placement cordon registry (/sys/node-health/<node>)
  resource/             Envelope, kind schemas, references, ordered sets, patch, ownership
  sim/                  Simulation boundaries (Clock, Net, Disk, Rand), event queue, clustersim
  store/                Store contract, memstore, etcdstore, crypto, keyspace, tenant, watchcache
  wire/                 HTTP/2 LKAL-JSON handler and client
  work/                 Minimal workload kinds (workload, unit, secret, configmap) and node bridge
docs/ADR/               Decision records (in Japanese)
internal/agentharness/  Go policy engine and hook adapter for nayutar-harness
scripts/agent-harness/  Guard hooks for coding agents
scripts/tests/          Tests for the guards and the comparator's rejections
spec/                   Lean 4 models, theorem statements and proofs
```

## Learn more

- **Why each design was chosen**: the decision records in [`docs/ADR/`](docs/ADR/), starting with [the fixed premises](docs/ADR/0001-aim-for-a-full-kubernetes-replacement-on-fixed-premises.md). They are in Japanese.
- **Working on the code**: [`AGENTS.md`](AGENTS.md) is the map of the repository. It lists the rules for each area and every verification command. It is written for coding agents and is the best starting point for people too.
- **Reporting a vulnerability**: [`SECURITY.md`](SECURITY.md).

## Prior art

Nayutar builds on [LKAL](https://github.com/Kaikei-e/LKAL) for declarations, [kisage](https://github.com/Kaikei-e/kisage) for the ownership model, [DocDag](https://github.com/Kaikei-e/DocDag) for decision records, [etcd](https://etcd.io/), [containerd](https://containerd.io/), [CNI](https://www.cni.dev/), [nftables](https://www.netfilter.org/projects/nftables/), [Lean 4](https://lean-lang.org/) with [`comparator`](https://github.com/leanprover/comparator), [Cedar](https://github.com/cedar-policy/cedar-go) and [Porcupine](https://github.com/anishathalye/porcupine).

Individual designs draw on the following work. The decision records cite it in detail.

| Design | Source |
| --- | --- |
| Consistent reads from the watch cache | [KEP-2340](https://github.com/kubernetes/enhancements/blob/master/keps/sig-api-machinery/2340-Consistent-reads-from-cache/README.md) |
| Streaming watch-list | [KEP-3157](https://github.com/kubernetes/enhancements/blob/master/keps/sig-api-machinery/3157-watch-list/README.md) |
| API export, binding and identity hashes | [kcp](https://docs.kcp.io/kcp/main/concepts/apis/exporting-apis/) |
| Reference attacks across isolation boundaries | ["Breaking the Bulkhead", NDSS 2026](https://arxiv.org/abs/2507.03387) |
| φ accrual failure detector | [Hayashibara et al., SRDS 2004](https://doi.org/10.1109/RELDIS.2004.1353004), [Apache Pekko](https://github.com/apache/pekko) |
| Indirect probing | [SWIM, Das et al., DSN 2002](https://www.cs.cornell.edu/projects/Quicksilver/public_pdfs/SWIM.pdf) |
| Local health awareness | [Lifeguard, Dadgar et al., 2017](https://arxiv.org/abs/1707.00788) |
| Reproducible ChaCha8 stream generator | [C2SP `chacha8rand`](https://c2sp.org/chacha8rand) |
| Deterministic simulation and fault injection | [FoundationDB simulation testing](https://apple.github.io/foundationdb/testing.html), [TigerBeetle VOPR](https://github.com/tigerbeetle/tigerbeetle/blob/main/docs/internals/vopr.md) (design principles only; clean-room Go implementation) |
| Rely-guarantee composition of controllers | [Welder](https://doi.org/10.1145/3830418.3843868) (design principles only, no code or toolchain dependency) |

## License

Apache License 2.0. See [LICENSE](LICENSE).
