// Package nodesim provides a deterministic single-seed simulator and invariant-checking
// fake NetnsManager, CNIRunner, and Runtime for core/node.
package nodesim

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

// TaskScript controls one simulated task execution's lifetime and signal behavior.
type TaskScript struct {
	RunDuration   time.Duration // <= 0 means run until signaled
	ExitCode      uint32
	IgnoreSIGTERM bool
	TermDelay     time.Duration
}

// Faults configures deterministic failure injection for World.
type Faults struct {
	FailCreateNetns              bool
	FailAddCNIStep               int  // < 0 disables
	LeakIPBeforeStep1Fail        bool // allocates IPAM lease before step 1 fails to test rollback DEL
	FailEnsureImage              bool
	FailEnsureImageIndex         int // < 0 disables
	FailCreateContainer          bool
	FailCreateContainerIndex     int // < 0 disables
	FailStartTask                bool
	FailStartTaskIndex           int  // < 0 disables
	LeakTaskOnStartFail          bool // leaves a non-running task in w.tasks and wraps node.ErrTaskNotDeleted
	FailDeleteTask               bool
	FailDeleteTaskIndex          int // < 0 disables
	FailDeleteTaskTransientCount int // if > 0, fails only the first N DeleteTask calls per matching containerID
	FailDeleteContainer          bool
	FailDeleteContainerIndex     int // < 0 disables
	FailDelCNIStep               int // < 0 disables
	FailRemoveNetns              bool
	VanishNetnsAfterStart        bool // simulates externally disappeared netns before teardown
	TaskBehavior                 func(attempt int, spec node.ContainerSpec) TaskScript
}

// DefaultFaults returns a Faults value with no failures enabled.
func DefaultFaults() Faults {
	return Faults{
		FailAddCNIStep:           -1,
		FailEnsureImageIndex:     -1,
		FailCreateContainerIndex: -1,
		FailStartTaskIndex:       -1,
		FailDeleteTaskIndex:      -1,
		FailDeleteContainerIndex: -1,
		FailDelCNIStep:           -1,
	}
}

// OpRecord records one external adapter operation observed by World.
type OpRecord struct {
	TimeMs int64
	Op     string
	Detail string
	OK     bool
}

type simTask struct {
	running bool
	exited  bool
	exitCh  chan node.ExitResult
	sigCh   chan syscall.Signal
	signals []syscall.Signal
}

// World implements node.NetnsManager, node.CNIRunner, and node.Runtime in memory
// while checking strict setup/teardown ordering invariants and leak absence.
type World struct {
	// Runtimes is the allowed runtimeClass -> shim mapping enforced by CreateContainer.
	Runtimes map[string]string
	// MountPolicy is the node mount allowlist and tmpfs cap policy enforced by CreateContainer.
	MountPolicy *node.MountPolicy
	// HostPathVerifier optionally verifies host bind mount sources during CreateContainer.
	HostPathVerifier node.HostPathVerifier

	mu       sync.Mutex
	clock    node.Clock
	start    time.Time
	cniCount int
	faults   Faults

	netns              map[string]string
	netnsVanished      map[string]bool
	cniSteps           map[string]map[int]bool
	ipamLeases         map[string]string
	images             map[string]bool
	containers         map[string]node.ContainerSpec
	containerUnit      map[string]string
	containerIndex     map[string]int
	containerAttempts  map[string]int
	tasks              map[string]*simTask
	taskUnit           map[string]string
	deleteTaskFailures map[string]int
	ensureImageCalls   int
	nextIP             int
	ops                []OpRecord
	violations         []string
	activeWaiters      sync.WaitGroup
}

// NewWorld constructs an in-memory simulated environment with cniCount plugins and fault rules.
func NewWorld(clk node.Clock, cniCount int, faults Faults) *World {
	if clk == nil {
		clk = node.RealClock()
	}
	return &World{
		Runtimes: map[string]string{
			node.DefaultRuntimeClass: node.DefaultRuntimeShim,
		},
		clock:              clk,
		start:              clk.Now(),
		cniCount:           cniCount,
		faults:             faults,
		netns:              make(map[string]string),
		netnsVanished:      make(map[string]bool),
		cniSteps:           make(map[string]map[int]bool),
		ipamLeases:         make(map[string]string),
		images:             make(map[string]bool),
		containers:         make(map[string]node.ContainerSpec),
		containerUnit:      make(map[string]string),
		containerIndex:     make(map[string]int),
		containerAttempts:  make(map[string]int),
		tasks:              make(map[string]*simTask),
		taskUnit:           make(map[string]string),
		deleteTaskFailures: make(map[string]int),
		nextIP:             2,
	}
}

func (w *World) nowMsLocked() int64 {
	return max(0, w.clock.Now().Sub(w.start).Milliseconds())
}

func (w *World) recordLocked(op, detail string, ok bool) {
	w.ops = append(w.ops, OpRecord{
		TimeMs: w.nowMsLocked(),
		Op:     op,
		Detail: detail,
		OK:     ok,
	})
}

func (w *World) violateLocked(msg string) {
	w.violations = append(w.violations, msg)
}

func (w *World) unitContainerCountLocked(unitID string) int {
	n := 0
	for cid := range w.containers {
		if w.containerUnit[cid] == unitID {
			n++
		}
	}
	return n
}

func (w *World) unitTaskCountLocked(unitID string) int {
	n := 0
	for cid := range w.tasks {
		if w.taskUnit[cid] == unitID {
			n++
		}
	}
	return n
}

// Ops returns a snapshot copy of all recorded adapter operations.
func (w *World) Ops() []OpRecord {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]OpRecord, len(w.ops))
	copy(out, w.ops)
	return out
}

// Violations returns any safety or ordering invariant violations detected during execution.
func (w *World) Violations() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, len(w.violations))
	copy(out, w.violations)
	return out
}

// TraceHash computes a deterministic SHA-256 digest of the operation trace.
func (w *World) TraceHash() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	h := sha256.New()
	var buf []byte
	for _, op := range w.ops {
		buf = buf[:0]
		buf = strconv.AppendInt(buf, op.TimeMs, 10)
		buf = append(buf, '|')
		buf = append(buf, op.Op...)
		buf = append(buf, '|')
		buf = append(buf, op.Detail...)
		buf = append(buf, '|')
		if op.OK {
			buf = append(buf, '1')
		} else {
			buf = append(buf, '0')
		}
		buf = append(buf, '\n')
		h.Write(buf)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// AssertNoViolations waits for task goroutines and checks that no ordering or safety invariants broke,
// allowing retained resources when teardown terminates fail-closed in PhaseTeardownFailed.
func (w *World) AssertNoViolations() error {
	w.activeWaiters.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.violations) > 0 {
		return errors.New("nodesim invariant failure: " + strings.Join(w.violations, "; "))
	}
	return nil
}

// AssertClean waits for task goroutines and checks that no resources leaked and no invariants broke.
func (w *World) AssertClean() error {
	w.activeWaiters.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()

	var problems []string
	problems = append(problems, w.violations...)
	if len(w.netns) > 0 {
		problems = append(problems, fmt.Sprintf("leaked netns: %v", w.netns))
	}
	for id, steps := range w.cniSteps {
		if len(steps) > 0 {
			problems = append(problems, fmt.Sprintf("leaked CNI steps for %s: %v", id, steps))
		}
	}
	if len(w.ipamLeases) > 0 {
		problems = append(problems, fmt.Sprintf("leaked IPAM leases: %v", w.ipamLeases))
	}
	if len(w.containers) > 0 {
		problems = append(problems, fmt.Sprintf("leaked containers: %d", len(w.containers)))
	}
	if len(w.containerUnit) > 0 {
		problems = append(problems, fmt.Sprintf("leaked containerUnit entries: %d", len(w.containerUnit)))
	}
	if len(w.tasks) > 0 {
		problems = append(problems, fmt.Sprintf("leaked tasks: %d", len(w.tasks)))
	}
	if len(w.taskUnit) > 0 {
		problems = append(problems, fmt.Sprintf("leaked taskUnit entries: %d", len(w.taskUnit)))
	}
	if len(problems) > 0 {
		return errors.New("nodesim invariant failure: " + strings.Join(problems, "; "))
	}
	return nil
}

// Create implements node.NetnsManager.
func (w *World) Create(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, exists := w.netns[name]; exists {
		w.violateLocked("duplicate netns create for " + name)
	}
	if w.faults.FailCreateNetns {
		w.recordLocked("create_netns", name, false)
		return "", errors.New("injected create_netns failure")
	}
	path := "/sim/netns/" + name
	w.netns[name] = path
	w.recordLocked("create_netns", path, true)
	return path, nil
}

// Remove implements node.NetnsManager.
func (w *World) Remove(_ context.Context, name string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if n := w.unitContainerCountLocked(name); n > 0 {
		w.violateLocked(fmt.Sprintf("remove_netns while %d containers still exist for unit %s", n, name))
	}
	if n := w.unitTaskCountLocked(name); n > 0 {
		w.violateLocked(fmt.Sprintf("remove_netns while %d tasks still exist for unit %s", n, name))
	}
	if len(w.cniSteps[name]) > 0 {
		w.violateLocked(fmt.Sprintf("remove_netns while CNI steps still active for %s: %v", name, w.cniSteps[name]))
	}
	if _, ok := w.ipamLeases[name]; ok {
		w.violateLocked("remove_netns while IPAM lease still allocated: " + name)
	}
	if w.faults.FailRemoveNetns {
		w.recordLocked("remove_netns", name, false)
		return errors.New("injected remove_netns failure")
	}
	delete(w.netns, name)
	delete(w.netnsVanished, name)
	w.recordLocked("remove_netns", name, true)
	return nil
}

// Count implements node.CNIRunner.
func (w *World) Count() int {
	return w.cniCount
}

// Add implements node.CNIRunner.
func (w *World) Add(ctx context.Context, step int, unitID, netnsPath string, prevResult []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.netns[unitID] != netnsPath {
		w.violateLocked(fmt.Sprintf("cni_add(%d) without matching netns for %s", step, unitID))
	}
	steps := w.cniSteps[unitID]
	if steps == nil {
		steps = make(map[int]bool)
		w.cniSteps[unitID] = steps
	}
	for i := range step {
		if !steps[i] {
			w.violateLocked(fmt.Sprintf("cni_add(%d) called before step %d for %s", step, i, unitID))
		}
	}
	if step == 1 && w.faults.FailAddCNIStep == 1 && w.faults.LeakIPBeforeStep1Fail {
		w.ipamLeases[unitID] = fmt.Sprintf("10.88.0.%d/24", w.nextIP)
		w.nextIP++
	}
	if step == w.faults.FailAddCNIStep {
		w.recordLocked("add_cni", fmt.Sprintf("%s:%d", unitID, step), false)
		return nil, fmt.Errorf("injected cni add failure at step %d", step)
	}
	steps[step] = true
	resObj := map[string]any{
		"cniVersion": "1.0.0",
		"step":       step,
		"hasPrev":    len(prevResult) > 0,
	}
	if step == 1 {
		ip := fmt.Sprintf("10.88.0.%d/24", w.nextIP)
		w.nextIP++
		w.ipamLeases[unitID] = ip
		resObj["ip"] = ip
	}
	raw, _ := json.Marshal(resObj)
	w.recordLocked("add_cni", fmt.Sprintf("%s:%d", unitID, step), true)
	return raw, nil
}

// Del implements node.CNIRunner.
func (w *World) Del(_ context.Context, step int, unitID, _ string, _ []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if n := w.unitContainerCountLocked(unitID); n > 0 {
		w.violateLocked(fmt.Sprintf("cni_del(%d) while %d containers still exist for unit %s", step, n, unitID))
	}
	if n := w.unitTaskCountLocked(unitID); n > 0 {
		w.violateLocked(fmt.Sprintf("cni_del(%d) while %d tasks still exist for unit %s", step, n, unitID))
	}
	for higher := step + 1; higher < w.cniCount; higher++ {
		if w.cniSteps[unitID][higher] {
			w.violateLocked(fmt.Sprintf("cni_del(%d) called before higher step %d for %s", step, higher, unitID))
		}
	}
	// IPAM release must succeed even if netns vanished externally.
	if step == 1 {
		delete(w.ipamLeases, unitID)
	}
	if steps := w.cniSteps[unitID]; steps != nil {
		delete(steps, step)
		if len(steps) == 0 {
			delete(w.cniSteps, unitID)
		}
	}
	if step == w.faults.FailDelCNIStep {
		w.recordLocked("del_cni", fmt.Sprintf("%s:%d", unitID, step), false)
		return fmt.Errorf("injected cni del failure at step %d", step)
	}
	w.recordLocked("del_cni", fmt.Sprintf("%s:%d", unitID, step), true)
	return nil
}

// EnsureImage implements node.Runtime.
func (w *World) EnsureImage(ctx context.Context, image string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	idx := w.ensureImageCalls
	w.ensureImageCalls++
	if w.faults.FailEnsureImage || idx == w.faults.FailEnsureImageIndex {
		w.recordLocked("ensure_image", image, false)
		return errors.New("injected ensure_image failure")
	}
	w.images[image] = true
	w.recordLocked("ensure_image", image, true)
	return nil
}

// CreateContainer implements node.Runtime.
func (w *World) CreateContainer(ctx context.Context, spec node.ContainerSpec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := node.ResolveRuntime(w.Runtimes, spec.RuntimeClass); err != nil {
		w.recordLocked("create_container", spec.ID, false)
		return err
	}
	evaluatedMounts, err := node.EvaluateMounts(w.MountPolicy, spec.Tenant, spec.Mounts)
	if err != nil {
		w.recordLocked("create_container", spec.ID, false)
		return err
	}
	normalizedSpec := spec
	if len(evaluatedMounts) > 0 {
		normalizedMounts := make([]node.Mount, len(evaluatedMounts))
		for i, em := range evaluatedMounts {
			m := em.Mount
			if m.Type == "bind" && w.HostPathVerifier != nil {
				verified, err := w.HostPathVerifier.VerifyHostPath(em.AllowedRoot, m.Source)
				if err != nil {
					w.recordLocked("create_container", spec.ID, false)
					return err
				}
				if verified != m.Source {
					w.recordLocked("create_container", spec.ID, false)
					return fmt.Errorf("%w: verified path %q does not match requested %q", node.ErrMountSourceEscape, verified, m.Source)
				}
				m.Source = verified
			}
			normalizedMounts[i] = m
		}
		normalizedSpec.Mounts = normalizedMounts
	}
	unitID := spec.UnitID
	if unitID == "" {
		w.violateLocked("create_container with empty unitID: " + spec.ID)
	}
	if w.netnsVanished[unitID] {
		w.recordLocked("create_container", spec.ID, false)
		return errors.New("netns disappeared externally")
	}
	if w.netns[unitID] != spec.NetnsPath {
		w.violateLocked("create_container without active netns: " + spec.ID)
	}
	if len(w.cniSteps[unitID]) != w.cniCount {
		w.violateLocked(fmt.Sprintf("create_container with %d/%d CNI steps for %s", len(w.cniSteps[unitID]), w.cniCount, unitID))
	}
	if !w.images[spec.Image] {
		w.violateLocked("create_container before ensure_image: " + spec.Image)
	}
	if _, exists := w.containers[spec.ID]; exists {
		w.violateLocked("duplicate create_container: " + spec.ID)
	}
	idx := w.unitContainerCountLocked(unitID)
	if w.faults.FailCreateContainer || idx == w.faults.FailCreateContainerIndex {
		w.recordLocked("create_container", spec.ID, false)
		return errors.New("injected create_container failure")
	}
	w.containers[spec.ID] = normalizedSpec
	w.containerUnit[spec.ID] = unitID
	w.containerIndex[spec.ID] = idx
	w.recordLocked("create_container", spec.ID, true)
	return nil
}

// StartTask implements node.Runtime.
func (w *World) StartTask(ctx context.Context, containerID string) (<-chan node.ExitResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w.mu.Lock()
	spec, ok := w.containers[containerID]
	if !ok {
		w.violateLocked("start_task without container: " + containerID)
	}
	if _, exists := w.tasks[containerID]; exists {
		w.violateLocked("duplicate start_task: " + containerID)
	}
	idx, hasIdx := w.containerIndex[containerID]
	attempt := w.containerAttempts[containerID]
	w.containerAttempts[containerID] = attempt + 1
	if w.faults.FailStartTask || (hasIdx && idx == w.faults.FailStartTaskIndex) {
		if w.faults.LeakTaskOnStartFail {
			unitID := w.containerUnit[containerID]
			w.tasks[containerID] = &simTask{
				running: false,
				exited:  true,
			}
			w.taskUnit[containerID] = unitID
			w.recordLocked("start_task", containerID, false)
			w.mu.Unlock()
			return nil, fmt.Errorf("injected start_task failure: %w", node.ErrTaskNotDeleted)
		}
		w.recordLocked("start_task", containerID, false)
		w.mu.Unlock()
		return nil, errors.New("injected start_task failure")
	}

	script := TaskScript{RunDuration: 0, ExitCode: 0}
	if w.faults.TaskBehavior != nil {
		script = w.faults.TaskBehavior(attempt, spec)
	}
	tk := &simTask{
		running: true,
		exitCh:  make(chan node.ExitResult, 1),
		sigCh:   make(chan syscall.Signal, 4),
	}
	unitID := w.containerUnit[containerID]
	w.tasks[containerID] = tk
	w.taskUnit[containerID] = unitID
	if w.faults.VanishNetnsAfterStart && attempt == 0 && !w.netnsVanished[unitID] {
		delete(w.netns, unitID)
		w.netnsVanished[unitID] = true
	}
	w.recordLocked("start_task", fmt.Sprintf("%s#%d", containerID, attempt), true)
	w.activeWaiters.Add(1)
	w.mu.Unlock()

	go w.runTask(containerID, tk, script)
	return tk.exitCh, nil
}

func (w *World) runTask(containerID string, tk *simTask, script TaskScript) {
	defer w.activeWaiters.Done()

	var runTimer <-chan time.Time
	if script.RunDuration > 0 {
		runTimer = w.clock.After(script.RunDuration)
	}

	var exitCode uint32
	var termTimer <-chan time.Time
	for {
		select {
		case <-runTimer:
			exitCode = script.ExitCode
			goto finish
		case <-termTimer:
			exitCode = 143
			goto finish
		case sig := <-tk.sigCh:
			if sig == syscall.SIGKILL {
				exitCode = 137
				goto finish
			}
			if sig == syscall.SIGTERM && !script.IgnoreSIGTERM {
				if script.TermDelay <= 0 {
					exitCode = 143
					goto finish
				}
				termTimer = w.clock.After(script.TermDelay)
			}
		}
	}

finish:
	w.mu.Lock()
	tk.running = false
	tk.exited = true
	w.recordLocked("task_exited", fmt.Sprintf("%s:%d", containerID, exitCode), true)
	w.mu.Unlock()

	tk.exitCh <- node.ExitResult{ExitCode: exitCode}
	close(tk.exitCh)
}

// SignalTask implements node.Runtime.
func (w *World) SignalTask(_ context.Context, containerID string, sig syscall.Signal) error {
	w.mu.Lock()
	tk, ok := w.tasks[containerID]
	if !ok {
		w.recordLocked("signal_task", fmt.Sprintf("%s:%d", containerID, sig), true)
		w.mu.Unlock()
		return nil
	}
	tk.signals = append(tk.signals, sig)
	w.recordLocked("signal_task", fmt.Sprintf("%s:%d", containerID, sig), true)
	w.mu.Unlock()

	select {
	case tk.sigCh <- sig:
	default:
	}
	return nil
}

// DeleteTask implements node.Runtime.
func (w *World) DeleteTask(_ context.Context, containerID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	tk, ok := w.tasks[containerID]
	if ok && tk.running {
		w.violateLocked("delete_task while task still running: " + containerID)
	}
	idx, hasIdx := w.containerIndex[containerID]
	targeted := w.faults.FailDeleteTask || (hasIdx && idx == w.faults.FailDeleteTaskIndex)
	shouldFail := false
	if w.faults.FailDeleteTaskTransientCount > 0 {
		scopeMatch := targeted || (!w.faults.FailDeleteTask && w.faults.FailDeleteTaskIndex < 0)
		if scopeMatch && w.deleteTaskFailures[containerID] < w.faults.FailDeleteTaskTransientCount {
			w.deleteTaskFailures[containerID]++
			shouldFail = true
		}
	} else if targeted {
		shouldFail = true
	}
	if shouldFail {
		w.recordLocked("delete_task", containerID, false)
		return errors.New("injected delete_task failure")
	}
	delete(w.tasks, containerID)
	delete(w.taskUnit, containerID)
	w.recordLocked("delete_task", containerID, true)
	return nil
}

// DeleteContainer implements node.Runtime.
func (w *World) DeleteContainer(_ context.Context, containerID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.tasks[containerID]; ok {
		w.violateLocked("delete_container while task still exists: " + containerID)
	}
	idx, hasIdx := w.containerIndex[containerID]
	delete(w.containers, containerID)
	delete(w.containerUnit, containerID)
	delete(w.containerIndex, containerID)
	if w.faults.FailDeleteContainer || (hasIdx && idx == w.faults.FailDeleteContainerIndex) {
		w.recordLocked("delete_container", containerID, false)
		return errors.New("injected delete_container failure")
	}
	w.recordLocked("delete_container", containerID, true)
	return nil
}

// SimReport summarizes one deterministic simulation run.
type SimReport struct {
	Seed       uint64
	FinalState lifecycle.State
	Ops        []OpRecord
	TraceHash  string
	RunErr     error
}

// RunSeed executes a single seed-reproducible multi-container workload and fault injection scenario against node.Runner.
// Callers should invoke RunSeed inside testing/synctest.Test so virtual time runs instantly and deterministically.
func RunSeed(seed uint64) (SimReport, error) {
	rng := sim.NewDetRandStream(seed, 0x6e6f646573696d)
	policies := []lifecycle.RestartPolicy{
		lifecycle.RestartNever,
		lifecycle.RestartOnFailure,
		lifecycle.RestartAlways,
	}
	policy := policies[sim.IntN(rng, len(policies))]
	containerCount := 1 + sim.IntN(rng, 4)
	stopGraceMs := int64(50 + sim.IntN(rng, 450))
	backoffBaseMs := int64(20 + sim.IntN(rng, 180))
	backoffMaxMs := backoffBaseMs * int64(1+sim.IntN(rng, 8))
	backoffResetMs := int64(200 + sim.IntN(rng, 1000))

	faults := DefaultFaults()
	switch r := sim.IntN(rng, 100); {
	case r < 10:
		faults.FailCreateNetns = true
	case r < 20:
		faults.FailAddCNIStep = 0
	case r < 30:
		faults.FailAddCNIStep = 1
		faults.LeakIPBeforeStep1Fail = true
	case r < 40:
		faults.FailEnsureImageIndex = sim.IntN(rng, containerCount)
	case r < 50:
		faults.FailCreateContainerIndex = sim.IntN(rng, containerCount)
	case r < 60:
		faults.FailStartTaskIndex = sim.IntN(rng, containerCount)
	case r < 70:
		faults.VanishNetnsAfterStart = true
	case r < 78:
		faults.FailDeleteTaskIndex = sim.IntN(rng, containerCount)
		faults.FailDeleteTaskTransientCount = 1 + sim.IntN(rng, lifecycle.DefaultDeleteTaskMaxRetries)
	case r < 85:
		faults.FailStartTaskIndex = sim.IntN(rng, containerCount)
		faults.LeakTaskOnStartFail = true
		if sim.IntN(rng, 2) == 0 {
			faults.FailDeleteTaskIndex = faults.FailStartTaskIndex
			faults.FailDeleteTaskTransientCount = 1 + sim.IntN(rng, 2)
		}
	case r < 90:
		faults.FailDeleteTaskIndex = sim.IntN(rng, containerCount)
	}

	// Pre-generate deterministic per-container scripts with disjoint mod-10 ms residues
	// so peer containers started in the same cycle never race at an identical virtual instant.
	const maxScripts = 16
	scripts := make([][]TaskScript, containerCount)
	nameToIdx := make(map[string]int, containerCount)
	containers := make([]node.UnitContainerSpec, containerCount)
	for cIdx := range containerCount {
		cname := fmt.Sprintf("c%d", cIdx)
		nameToIdx[cname] = cIdx
		containers[cIdx] = node.UnitContainerSpec{
			Name:  cname,
			Order: int64(10 * (cIdx + 1)),
			Image: fmt.Sprintf("oci.local/sim-%d:v1", cIdx),
		}
		scripts[cIdx] = make([]TaskScript, maxScripts)
		for i := range maxScripts {
			durMs := int64(0)
			if sim.IntN(rng, 100) < 80 {
				var base int64
				if sim.IntN(rng, 100) < 35 {
					base = backoffResetMs + int64(sim.IntN(rng, 300))
				} else {
					base = int64(10 + sim.IntN(rng, int(max(int64(20), backoffResetMs/2))))
				}
				durMs = (base/10)*10 + int64(cIdx+1)
			}
			code := uint32(0)
			if sim.IntN(rng, 100) < 60 {
				code = uint32(1 + sim.IntN(rng, 5))
			}
			scripts[cIdx][i] = TaskScript{
				RunDuration:   time.Duration(durMs) * time.Millisecond,
				ExitCode:      code,
				IgnoreSIGTERM: sim.IntN(rng, 100) < 40,
				TermDelay:     time.Duration(sim.IntN(rng, 30)) * time.Millisecond,
			}
		}
	}
	faults.TaskBehavior = func(attempt int, spec node.ContainerSpec) TaskScript {
		cIdx := nameToIdx[spec.Name]
		return scripts[cIdx][attempt%len(scripts[cIdx])]
	}

	// Offset context cancellation by 500us so it never ties with integer-millisecond task timers.
	stopAfter := time.Duration(300+sim.IntN(rng, 3000))*time.Millisecond + 500*time.Microsecond
	world := NewWorld(node.RealClock(), 2, faults)

	unit := node.UnitSpec{
		ID:           fmt.Sprintf("unit-%d", seed),
		RuntimeClass: node.DefaultRuntimeClass,
		Containers:   containers,
		Lifecycle: lifecycle.Spec{
			RestartPolicy:  policy,
			StopGraceMs:    stopGraceMs,
			BackoffBaseMs:  backoffBaseMs,
			BackoffMaxMs:   backoffMaxMs,
			BackoffResetMs: backoffResetMs,
			CNICount:       2,
			ContainerCount: containerCount,
		},
	}

	var transitionViolations []string
	runner, err := node.NewRunner(node.RunnerConfig{
		Unit:    unit,
		Runtime: world,
		Netns:   world,
		CNI:     world,
		OnTransition: func(st lifecycle.State) {
			if !lifecycle.WellFormed(unit.Lifecycle, st) {
				transitionViolations = append(transitionViolations, fmt.Sprintf("non-well-formed state: %+v", st))
			}
		},
	})
	if err != nil {
		return SimReport{}, err
	}

	ctx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), stopAfter)
	defer cancel()

	finalState, runErr := runner.Run(ctx)
	if len(transitionViolations) > 0 {
		world.activeWaiters.Wait()
		return SimReport{Seed: seed, FinalState: finalState, Ops: world.Ops(), TraceHash: world.TraceHash(), RunErr: runErr},
			errors.New(strings.Join(transitionViolations, "; "))
	}
	permanentDeleteTaskFail := faults.FailDeleteTask || (faults.FailDeleteTaskIndex >= 0 && faults.FailDeleteTaskTransientCount == 0)
	if permanentDeleteTaskFail && finalState.Phase == lifecycle.PhaseTeardownFailed {
		if err := world.AssertNoViolations(); err != nil {
			return SimReport{Seed: seed, FinalState: finalState, Ops: world.Ops(), TraceHash: world.TraceHash(), RunErr: runErr}, err
		}
		if runErr == nil || !finalState.Failed || finalState.DesiredRunning || finalState.ResourcesEmpty() {
			return SimReport{Seed: seed, FinalState: finalState, Ops: world.Ops(), TraceHash: world.TraceHash(), RunErr: runErr},
				fmt.Errorf("seed %d: invalid teardown_failed terminal state: st=%+v err=%v", seed, finalState, runErr)
		}
		return SimReport{
			Seed:       seed,
			FinalState: finalState,
			Ops:        world.Ops(),
			TraceHash:  world.TraceHash(),
			RunErr:     runErr,
		}, nil
	}
	if err := world.AssertClean(); err != nil {
		return SimReport{Seed: seed, FinalState: finalState, Ops: world.Ops(), TraceHash: world.TraceHash(), RunErr: runErr}, err
	}
	if finalState.Phase != lifecycle.PhaseStopped || !finalState.ResourcesEmpty() {
		return SimReport{Seed: seed, FinalState: finalState, Ops: world.Ops(), TraceHash: world.TraceHash(), RunErr: runErr},
			fmt.Errorf("seed %d: final state not cleanly stopped: %+v", seed, finalState)
	}
	return SimReport{
		Seed:       seed,
		FinalState: finalState,
		Ops:        world.Ops(),
		TraceHash:  world.TraceHash(),
		RunErr:     runErr,
	}, nil
}
