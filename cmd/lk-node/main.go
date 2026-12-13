package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Kaikei-e/Nayutar/core/hostport"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/cgroup"
	"github.com/Kaikei-e/Nayutar/core/node/cni"
	ctrd "github.com/Kaikei-e/Nayutar/core/node/containerd"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/node/netns"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

type unitReconciler interface {
	ReconcileUnit(ctx context.Context, unitID string, containerIDs []string) error
}

var _ unitReconciler = (*ctrd.Adapter)(nil)

type runtimeDeps struct {
	checkCgroupV2      func() error
	signalContext      func(context.Context) (context.Context, context.CancelFunc)
	buildAdapters      func(node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error)
	buildNetpol        func(node.NetpolConfig) (netpol.NftRunner, error)
	buildStatusClient  func(endpoint string) (unitStatusAPI, func(), error)
	clock              node.Clock
	rand               sim.Rand
	net                sim.Net
	disk               sim.Disk
	sysctl             sim.Disk
	statusCoalesce     time.Duration
	statusFlushTimeout time.Duration
	statusLimiter      *statusTokenBucket
	listenPorts        []hostport.ListenPort
}

func defaultDeps() runtimeDeps {
	return runtimeDeps{
		checkCgroupV2: func() error {
			return node.CheckCgroupV2(cgroup.OSProbe())
		},
		signalContext: func(parent context.Context) (context.Context, context.CancelFunc) {
			return signal.NotifyContext(parent, syscall.SIGINT, syscall.SIGTERM)
		},
		buildAdapters: buildRealAdapters,
		buildNetpol: func(cfg node.NetpolConfig) (netpol.NftRunner, error) {
			return netpol.NewExecNftRunner(cfg.NftBin)
		},
		clock: node.RealClock(),
		rand:  sim.CryptoRand(),
		net:   sim.RealNet(),
		disk:  sim.OSDisk(),
	}
}

func containerdConfigFromNodeConfig(cfg node.Config) ctrd.Config {
	return ctrd.Config{
		Address:     cfg.Containerd.Socket,
		Namespace:   cfg.Containerd.Namespace,
		Snapshotter: cfg.Containerd.Snapshotter,
		Runtimes:    cfg.Runtimes,
		CDISpecDirs: cfg.CDISpecDirs,
		MountPolicy: cfg.MountPolicy,
	}
}

func buildRealAdapters(cfg node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
	nsMgr, err := netns.NewManager(cfg.CNI.NetnsDir)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	ranges := make([]cni.IPRange, len(cfg.CNI.Ranges))
	for i, r := range cfg.CNI.Ranges {
		ranges[i] = cni.IPRange{
			Subnet:     r.Subnet,
			Gateway:    r.Gateway,
			RangeStart: r.RangeStart,
			RangeEnd:   r.RangeEnd,
		}
	}
	cniChain, err := cni.NewBridgeChain(cni.BridgeConfig{
		BinDir:      cfg.CNI.BinDir,
		NetworkName: cfg.CNI.Network,
		Bridge:      cfg.CNI.Bridge,
		DataDir:     cfg.CNI.DataDir,
		Ranges:      ranges,
	})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	adapter, err := ctrd.New(containerdConfigFromNodeConfig(cfg))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return adapter, nsMgr, cniChain, adapter.Close, nil
}

func main() {
	os.Exit(runMain(context.Background(), os.Args[1:], os.Stdout, os.Stderr, defaultDeps()))
}

func runMain(ctx context.Context, args []string, stdout, stderr io.Writer, d runtimeDeps) int {
	fs := flag.NewFlagSet("lk-node", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "path to LKAL unit configuration file")
	rawStatusCfg := registerStatusWriterFlags(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *configPath == "" {
		_, _ = fmt.Fprintln(stderr, "lk-node: -config flag is required")
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "lk-node: unexpected positional arguments: %v\n", fs.Args())
		return 2
	}
	statusCfg, err := resolveStatusWriterFlags(fs, rawStatusCfg)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "lk-node: %v\n", err)
		return 2
	}

	code, err := runFile(ctx, *configPath, statusCfg, stdout, stderr, d)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "lk-node: %v\n", err)
		if code == 0 {
			return 1
		}
	}
	return code
}

func runFile(ctx context.Context, configPath string, statusCfg *statusWriterCLI, stdout, stderr io.Writer, d runtimeDeps) (int, error) {
	checkCgroupV2 := d.checkCgroupV2
	if checkCgroupV2 == nil {
		checkCgroupV2 = func() error {
			return node.CheckCgroupV2(cgroup.OSProbe())
		}
	}
	if err := checkCgroupV2(); err != nil {
		return 1, err
	}

	disk := d.disk
	if disk == nil {
		disk = sim.OSDisk()
	}
	src, err := disk.ReadFile(configPath)
	if err != nil {
		return 1, fmt.Errorf("read %s: %w", configPath, err)
	}
	cfg, err := node.DecodeConfig(configPath, src)
	if err != nil {
		return 1, err
	}
	if err := rejectNodeConfigPorts(configPath, src); err != nil {
		return 1, err
	}
	allowedRanges := cfg.HostPorts.AllowedRanges
	if err := allowedRanges.ValidateNoListenOverlap(effectiveNodeListenPorts(cfg.ListenPorts(), d.listenPorts)); err != nil {
		return 1, err
	}

	sigCtx, stopSig := d.signalContext(ctx)
	defer stopSig()

	clk := d.clock
	if clk == nil {
		clk = node.RealClock()
	}
	netImpl := d.net
	if netImpl == nil {
		netImpl = sim.RealNet()
	}

	runCtx, cancelRun := context.WithCancel(sigCtx)
	defer cancelRun()

	var (
		statusWriter *nodeStatusWriter
		portSpecs    []hostport.PortSpec
	)
	if statusCfg != nil {
		stderr = &syncWriter{w: stderr}
		if cfg.Unit.Tenant == "" {
			return 1, errors.New("status writer requires unit.tenant in config")
		}
		if err := keyspace.ValidateTenant(cfg.Unit.Tenant); err != nil {
			return 1, fmt.Errorf("status writer invalid unit.tenant %q: %w", cfg.Unit.Tenant, err)
		}
		if err := keyspace.ValidateName(cfg.Unit.ID); err != nil {
			return 1, fmt.Errorf("status writer invalid unit.id %q: %w", cfg.Unit.ID, err)
		}
		buildClient := d.buildStatusClient
		if buildClient == nil {
			buildClient = func(endpoint string) (unitStatusAPI, func(), error) {
				return buildDefaultStatusClient(endpoint, netImpl)
			}
		}
		apiClient, closeClient, err := buildClient(statusCfg.Endpoint)
		if err != nil {
			return 1, fmt.Errorf("build status client: %w", err)
		}
		if closeClient != nil {
			defer closeClient()
		}
		orderedNames := make([]string, len(cfg.Unit.Containers))
		for i, c := range cfg.Unit.Containers {
			orderedNames[i] = c.Name
		}
		statusWriter, err = newNodeStatusWriter(statusWriterConfig{
			Client:         apiClient,
			Tenant:         cfg.Unit.Tenant,
			UnitName:       cfg.Unit.ID,
			Fence:          statusCfg.Fence,
			OrderedNames:   orderedNames,
			RunnerSeq:      1,
			Clock:          clk,
			Rand:           d.rand,
			CoalesceWindow: d.statusCoalesce,
			RateLimiter:    d.statusLimiter,
			OnTeardown: func(terr error) {
				_, _ = fmt.Fprintf(stderr, "lk-node: placement fence lost, tearing down unit: %v\n", terr)
				cancelRun()
			},
			OnError: func(serr error) {
				_, _ = fmt.Fprintf(stderr, "lk-node: status writer: %v\n", serr)
			},
		})
		if err != nil {
			return 1, err
		}
		if err := statusWriter.VerifyInitialFence(sigCtx); err != nil {
			return 1, fmt.Errorf("verify unit placement %s: %w", cfg.Unit.ID, err)
		}
		if unitDoc, ok := statusWriter.Latest(); ok {
			portSpecs, err = deriveHostPortSpecsFromWorkDoc(unitDoc)
			if err != nil {
				return 1, fmt.Errorf("derive host ports from unit %s: %w", cfg.Unit.ID, err)
			}
		}
	}

	var (
		netpolEnforcer *netpol.Enforcer
		compiledNetpol *netpol.CompiledPolicy
		netpolSysctl   sim.Disk
		localSubnets   map[string][]netip.Prefix
	)
	if cfg.Netpol != nil {
		npSrc, err := disk.ReadFile(cfg.Netpol.PolicyFile)
		if err != nil {
			return 1, fmt.Errorf("read netpol %s: %w", cfg.Netpol.PolicyFile, err)
		}
		bundle, err := netpol.DecodeBundle(cfg.Netpol.PolicyFile, npSrc)
		if err != nil {
			return 1, err
		}
		cp, cerr := netpol.Compile(bundle)
		if cerr != nil {
			return 1, fmt.Errorf("compile netpol: %w", cerr)
		}
		subnets := make([]string, len(cfg.CNI.Ranges))
		for i, r := range cfg.CNI.Ranges {
			subnets[i] = r.Subnet
		}
		if cfg.Unit.Tenant != "" {
			if err := cp.ValidateUnitSubnets(cfg.Unit.Tenant, subnets); err != nil {
				return 1, err
			}
			localSubnets, err = parseLocalSubnets(cfg.Unit.Tenant, cfg.CNI.Ranges)
			if err != nil {
				return 1, err
			}
		} else if err := cp.ValidateUntenantedSubnets(subnets); err != nil {
			return 1, err
		}
		var localAddrs []netip.Addr
		if cfg.Unit.Tenant != "" && hasActiveHostPorts(portSpecs) {
			localAddrs, err = netImpl.InterfaceAddrs()
			if err != nil {
				return 1, fmt.Errorf("probe local interface addresses: %w", err)
			}
		}
		if err := preflightHostPorts(cfg.Unit.Tenant, portSpecs, true, cp, localSubnets, allowedRanges, localAddrs); err != nil {
			return 1, err
		}
		buildNP := d.buildNetpol
		if buildNP == nil {
			buildNP = func(nc node.NetpolConfig) (netpol.NftRunner, error) {
				return netpol.NewExecNftRunner(nc.NftBin)
			}
		}
		npRunner, err := buildNP(*cfg.Netpol)
		if err != nil {
			return 1, err
		}
		sysctl := d.sysctl
		if sysctl == nil {
			rooted, err := sim.NewRootedDisk(netpol.SysctlNetDir)
			if err != nil {
				return 1, fmt.Errorf("open %s: %w", netpol.SysctlNetDir, err)
			}
			defer func() { _ = rooted.Close() }()
			sysctl = rooted
		}
		enforcer, err := netpol.NewEnforcer(npRunner, sysctl)
		if err != nil {
			return 1, err
		}
		if err := enforcer.ApplyCompiled(sigCtx, cp); err != nil {
			return 1, fmt.Errorf("apply netpol: %w", err)
		}
		netpolEnforcer = enforcer
		compiledNetpol = cp
		netpolSysctl = sysctl
	} else if err := preflightHostPorts(cfg.Unit.Tenant, portSpecs, false, nil, nil, allowedRanges, nil); err != nil {
		return 1, err
	}

	rt, nsMgr, cniRunner, closeFn, err := d.buildAdapters(cfg)
	if err != nil {
		return 1, err
	}
	if hasActiveHostPorts(portSpecs) {
		cniRunner = &hostPortCNIRunner{
			inner:         cniRunner,
			enforcer:      netpolEnforcer,
			net:           netImpl,
			sysctl:        netpolSysctl,
			cp:            compiledNetpol,
			tenant:        cfg.Unit.Tenant,
			specs:         portSpecs,
			localSubnets:  localSubnets,
			allowedRanges: allowedRanges,
			onError: func(e error) {
				_, _ = fmt.Fprintf(stderr, "lk-node: %v\n", e)
			},
		}
	}
	if closeFn != nil {
		defer func() {
			if cerr := closeFn(); cerr != nil {
				_, _ = fmt.Fprintf(stderr, "lk-node: close runtime: %v\n", cerr)
			}
		}()
	}

	if rec, ok := rt.(unitReconciler); ok {
		cids := make([]string, len(cfg.Unit.Containers))
		for i, c := range cfg.Unit.Containers {
			cids[i] = node.ContainerID(cfg.Unit.ID, c.Name)
		}
		if err := rec.ReconcileUnit(sigCtx, cfg.Unit.ID, cids); err != nil {
			return 1, fmt.Errorf("reconcile unit %s: %w", cfg.Unit.ID, err)
		}
	}

	var onTransition func(lifecycle.State)
	if statusWriter != nil {
		statusWriter.Start()
		onTransition = statusWriter.OnTransition
	}

	runner, err := node.NewRunner(node.RunnerConfig{
		Unit:         cfg.Unit,
		Runtime:      rt,
		Netns:        nsMgr,
		CNI:          cniRunner,
		Clock:        clk,
		OnTransition: onTransition,
		OnError: func(e error) {
			_, _ = fmt.Fprintf(stderr, "lk-node: %v\n", e)
		},
	})
	if err != nil {
		if statusWriter != nil {
			flushCtx, cancelFlush := sim.WithTimeout(context.WithoutCancel(ctx), clk, effectiveFlushTimeout(d.statusFlushTimeout))
			_ = statusWriter.Close(flushCtx)
			cancelFlush()
		}
		return 1, err
	}

	st, runErr := runner.Run(runCtx)
	var statusErr error
	if statusWriter != nil {
		statusWriter.OnTransition(st)
		flushCtx, cancelFlush := sim.WithTimeout(context.WithoutCancel(ctx), clk, effectiveFlushTimeout(d.statusFlushTimeout))
		flushErr := statusWriter.Close(flushCtx)
		cancelFlush()
		if triggered, terr := statusWriter.TeardownTriggered(); triggered {
			statusErr = fmt.Errorf("placement fence lost: %w", terr)
		} else if flushErr != nil {
			statusErr = fmt.Errorf("status writer: %w", flushErr)
		}
	}
	_, _ = fmt.Fprintf(stdout, "unit=%s phase=%s restarts=%d exited=%t exitCode=%d\n",
		cfg.Unit.ID, st.Phase, st.RestartCount, st.HasExited, st.LastExitCode)
	for i, c := range cfg.Unit.Containers {
		exited := false
		var code uint32
		if i < len(st.Containers) {
			exited = st.Containers[i].HasExited
			code = st.Containers[i].LastExitCode
		}
		_, _ = fmt.Fprintf(stdout, "container=%s exited=%t exitCode=%d\n", c.Name, exited, code)
	}

	if statusErr != nil {
		return 1, errors.Join(runErr, statusErr)
	}
	if runErr != nil || st.Failed {
		if runErr == nil {
			runErr = errors.New("unit lifecycle failed")
		}
		return 1, runErr
	}
	if st.HasExited {
		if st.LastExitCode > 255 {
			return 1, nil
		}
		return int(st.LastExitCode), nil
	}
	return 0, nil
}

func effectiveFlushTimeout(d time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return defaultStatusFlushTimeout
}
