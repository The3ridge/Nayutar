package node

import (
	_ "embed"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/hostport"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/resource/orderedset"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

//go:embed node.schema.lkal
var nodeSchemaBytes []byte

var compiledNodeSchema *schema.Schema

func init() {
	s, err := schema.Compile("node.schema.lkal", nodeSchemaBytes)
	if err != nil {
		panic("node: embedded node.schema.lkal failed to compile: " + err.Error())
	}
	compiledNodeSchema = s
}

// Schema returns the compiled embedded LKAL v0.3 schema for lk-node configurations.
func Schema() *schema.Schema {
	return compiledNodeSchema
}

// ContainerdConfig holds containerd client connection settings.
type ContainerdConfig struct {
	Socket      string
	Namespace   string
	Snapshotter string
}

// CNIRangeConfig defines one host-local IPAM address range entry.
type CNIRangeConfig struct {
	Subnet     string
	Gateway    string
	RangeStart string
	RangeEnd   string
}

// CNIConfig holds CNI plugin and Linux netns settings.
type CNIConfig struct {
	BinDir   string
	NetnsDir string
	Network  string
	Bridge   string
	DataDir  string
	Ranges   []CNIRangeConfig
}

// NetpolConfig configures optional host nftables network policy enforcement before unit startup.
type NetpolConfig struct {
	PolicyFile string
	NftBin     string
}

// UnitContainerSpec describes one peer container within a UnitSpec.
type UnitContainerSpec struct {
	Name       string
	Order      int64
	Image      string
	Command    []string
	Args       []string
	Env        []string
	Mounts     []Mount
	WorkingDir string
	CDIDevices []string
}

// UnitSpec describes one managed multi-container unit and its lifecycle parameters.
type UnitSpec struct {
	ID           string
	Tenant       string
	RuntimeClass string
	Containers   []UnitContainerSpec // strictly ascending by Order
	Lifecycle    lifecycle.Spec
}

// DeviceCatalogEntry maps one node-local abstract device ID to its class and qualified CDI name.
type DeviceCatalogEntry struct {
	Class   string
	CDIName string
}

const (
	DefaultHealthListenAddr            = "127.0.0.1:10447"
	DefaultNetworkRTProto              = 120
	DefaultWireGuardListenPort  uint16 = 51820
	DefaultWireGuardDevice             = "nayutar-wg0"
	DefaultWireGuardPeerStaleMs int64  = 120000
	DefaultDNSListenPort        uint16 = 53
)

// HostPortsConfig holds node-local host-port publication allowlist ranges.
type HostPortsConfig struct {
	AllowedRanges hostport.AllowedRanges
}

// HealthListenConfig configures the node's loopback /livez and /readyz admin listener.
type HealthListenConfig struct {
	Addr string
}

// WireGuardConfig holds node-local WireGuard mesh settings.
type WireGuardConfig struct {
	ListenPort         uint16
	Device             string
	PeerStaleTimeoutMs int64
}

// NetworkConfig holds multi-node underlay and WireGuard network settings.
type NetworkConfig struct {
	Uplink        string
	MTU           int
	RTProto       int
	SNATAddressV4 string
	SNATAddressV6 string
	WireGuard     WireGuardConfig
}

// LivenessConfig holds lk-live heartbeat endpoints and dedicated liveness listener settings.
type LivenessConfig struct {
	Endpoints           []string
	ListenAddr          string
	AdvertiseAddr       string
	HeartbeatIntervalMs int64
}

// LogsConfig holds the lk-gate-only container log endpoint and local log retention settings.
type LogsConfig struct {
	ListenAddr           string
	AdvertiseAddr        string
	MaxFileBytes         int64
	MaxFiles             int
	MaxUnitTotalBytes    int64
	RetentionAfterExitMs int64
}

// Config is the validated, default-completed configuration for lk-node.
type Config struct {
	Containerd    ContainerdConfig
	CNI           CNIConfig
	Runtimes      map[string]string
	CDISpecDirs   []string
	DeviceCatalog map[string]DeviceCatalogEntry
	MountPolicy   *MountPolicy
	Unit          UnitSpec
	Netpol        *NetpolConfig
	HostPorts     HostPortsConfig
	HealthListen  HealthListenConfig
	Network       NetworkConfig
	Liveness      *LivenessConfig
	Logs          *LogsConfig
}

// ListenPorts returns all active and default node-local listen ports used for
// host-port overlap validation.
func (c Config) ListenPorts() []hostport.ListenPort {
	wgPort := c.Network.WireGuard.ListenPort
	if wgPort == 0 {
		wgPort = DefaultWireGuardListenPort
	}
	healthAddr := c.HealthListen.Addr
	if healthAddr == "" {
		healthAddr = DefaultHealthListenAddr
	}
	ports := make([]hostport.ListenPort, 0, 6)
	ports = append(ports, hostport.ListenPort{
		Name:  "network.wireguard.listenPort",
		Proto: hostport.ProtocolUDP,
		Port:  wgPort,
	})
	if c.Liveness != nil {
		ports = append(ports, listenPortFromAddr("liveness.listenAddr", c.Liveness.ListenAddr))
	}
	if c.Logs != nil {
		ports = append(ports, listenPortFromAddr("logs.listenAddr", c.Logs.ListenAddr))
	}
	ports = append(ports,
		listenPortFromAddr("healthListen.addr", healthAddr),
		hostport.ListenPort{Name: "dns", Proto: hostport.ProtocolUDP, Port: DefaultDNSListenPort},
		hostport.ListenPort{Name: "dns", Proto: hostport.ProtocolTCP, Port: DefaultDNSListenPort},
	)
	return ports
}

func listenPortFromAddr(name, addr string) hostport.ListenPort {
	lp, err := hostport.ParseListenAddr(name, hostport.ProtocolTCP, addr)
	if err != nil {
		return hostport.ListenPort{Name: name, Proto: hostport.ProtocolTCP, Port: 0}
	}
	return lp
}

// DecodeConfig parses, completes defaults, validates against Schema(), and decodes an LKAL config.
func DecodeConfig(name string, src []byte) (Config, error) {
	f, err := lkal.Parse(name, src)
	if err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", name, err)
	}
	rawBridgeExplicit := false
	if rawCNI, ok := recordField(f.Data(), "cni"); ok {
		rawBridgeExplicit = hasField(rawCNI, "bridge")
	}
	completed, err := compiledNodeSchema.Complete(f.Data())
	if err != nil {
		return Config{}, fmt.Errorf("complete %s: %w", name, err)
	}
	if err := compiledNodeSchema.ValidateValue(completed); err != nil {
		return Config{}, fmt.Errorf("validate %s: %w", name, err)
	}
	root := completed.(lkal.Record)

	ctrRec, _ := recordField(root, "containerd")
	cniRec, _ := recordField(root, "cni")
	unitRec, _ := recordField(root, "unit")

	cfg := Config{
		Containerd: ContainerdConfig{
			Socket:      mustStringField(ctrRec, "socket"),
			Namespace:   mustStringField(ctrRec, "namespace"),
			Snapshotter: mustStringField(ctrRec, "snapshotter"),
		},
		CNI: CNIConfig{
			BinDir:   mustStringField(cniRec, "binDir"),
			NetnsDir: mustStringField(cniRec, "netnsDir"),
			Network:  mustStringField(cniRec, "network"),
			Bridge:   mustStringField(cniRec, "bridge"),
			DataDir:  optionalStringField(cniRec, "dataDir"),
		},
	}

	if !filepath.IsAbs(cfg.Containerd.Socket) {
		return Config{}, fmt.Errorf("validate %s: containerd.socket %q must be an absolute path", name, cfg.Containerd.Socket)
	}
	if !filepath.IsAbs(cfg.CNI.BinDir) {
		return Config{}, fmt.Errorf("validate %s: cni.binDir %q must be an absolute path", name, cfg.CNI.BinDir)
	}
	if !filepath.IsAbs(cfg.CNI.NetnsDir) || filepath.Clean(cfg.CNI.NetnsDir) == "/" {
		return Config{}, fmt.Errorf("validate %s: cni.netnsDir %q must be an absolute non-root path", name, cfg.CNI.NetnsDir)
	}
	if cfg.CNI.DataDir != "" && !filepath.IsAbs(cfg.CNI.DataDir) {
		return Config{}, fmt.Errorf("validate %s: cni.dataDir %q must be an absolute path", name, cfg.CNI.DataDir)
	}

	rangesRec, _ := recordField(cniRec, "ranges")
	type namedRange struct {
		name string
		rc   CNIRangeConfig
	}
	namedRanges := make([]namedRange, 0, len(rangesRec.Fields))
	for _, rf := range rangesRec.Fields {
		rRec := rf.Value.(lkal.Record)
		rc := CNIRangeConfig{
			Subnet:     mustStringField(rRec, "subnet"),
			Gateway:    optionalStringField(rRec, "gateway"),
			RangeStart: optionalStringField(rRec, "rangeStart"),
			RangeEnd:   optionalStringField(rRec, "rangeEnd"),
		}
		if err := validateCNIRange(rc); err != nil {
			return Config{}, fmt.Errorf("validate %s: cni.ranges.%s: %w", name, rf.Key, err)
		}
		namedRanges = append(namedRanges, namedRange{name: rf.Key, rc: rc})
	}
	slices.SortFunc(namedRanges, func(a, b namedRange) int {
		return strings.Compare(a.name, b.name)
	})
	cfg.CNI.Ranges = make([]CNIRangeConfig, len(namedRanges))
	for i, nr := range namedRanges {
		cfg.CNI.Ranges[i] = nr.rc
	}

	if rtRec, ok := recordField(root, "runtimes"); ok {
		cfg.Runtimes = make(map[string]string, len(rtRec.Fields))
		for _, rf := range rtRec.Fields {
			cfg.Runtimes[rf.Key] = string(rf.Value.(lkal.String))
		}
	} else {
		cfg.Runtimes = map[string]string{
			DefaultRuntimeClass: DefaultRuntimeShim,
		}
	}

	if cdiRec, ok := recordField(root, "cdi"); ok {
		specDirs := optionalStringList(cdiRec, "specDirs")
		for _, dir := range specDirs {
			if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
				return Config{}, fmt.Errorf("validate %s: cdi.specDirs entry %q must be a clean absolute path", name, dir)
			}
		}
		cfg.CDISpecDirs = specDirs
	}

	if catRec, ok := recordField(root, "deviceCatalog"); ok {
		cfg.DeviceCatalog = make(map[string]DeviceCatalogEntry, len(catRec.Fields))
		for _, df := range catRec.Fields {
			entryRec := df.Value.(lkal.Record)
			cfg.DeviceCatalog[df.Key] = DeviceCatalogEntry{
				Class:   mustStringField(entryRec, "class"),
				CDIName: mustStringField(entryRec, "cdiName"),
			}
		}
	}

	restartName := mustEnumField(unitRec, "restart")
	policy, err := parseRestartPolicy(restartName)
	if err != nil {
		return Config{}, fmt.Errorf("validate %s: %w", name, err)
	}

	unitID := mustStringField(unitRec, "id")
	if strings.Contains(unitID, "..") {
		return Config{}, fmt.Errorf("validate %s: unit.id %q must not contain \"..\"", name, unitID)
	}
	unitTenant := optionalStringField(unitRec, "tenant")
	if unitTenant != "" {
		if err := keyspace.ValidateTenant(unitTenant); err != nil {
			return Config{}, fmt.Errorf("validate %s: unit.tenant %q: %w", name, unitTenant, err)
		}
		if !hasField(root, "netpol") {
			return Config{}, fmt.Errorf("validate %s: unit.tenant %q requires a netpol block", name, unitTenant)
		}
		tenantBridge := netpol.TenantBridgeName(unitTenant)
		if rawBridgeExplicit && cfg.CNI.Bridge != tenantBridge {
			return Config{}, fmt.Errorf("validate %s: cni.bridge %q must equal the tenant bridge %q for unit.tenant %q", name, cfg.CNI.Bridge, tenantBridge, unitTenant)
		}
		cfg.CNI.Bridge = tenantBridge
	} else if netpol.IsTenantBridgeName(cfg.CNI.Bridge) {
		return Config{}, fmt.Errorf("validate %s: cni.bridge %q uses the reserved %q prefix but unit.tenant is not set", name, cfg.CNI.Bridge, netpol.TenantBridgePrefix)
	}

	if npRec, ok := recordField(root, "netpol"); ok {
		policyFile := mustStringField(npRec, "policyFile")
		nftBin := mustStringField(npRec, "nftBin")
		if !filepath.IsAbs(policyFile) || filepath.Clean(policyFile) != policyFile {
			return Config{}, fmt.Errorf("validate %s: netpol.policyFile %q must be a clean absolute path", name, policyFile)
		}
		if !filepath.IsAbs(nftBin) || filepath.Clean(nftBin) != nftBin {
			return Config{}, fmt.Errorf("validate %s: netpol.nftBin %q must be a clean absolute path", name, nftBin)
		}
		cfg.Netpol = &NetpolConfig{
			PolicyFile: policyFile,
			NftBin:     nftBin,
		}
	}

	if hpRec, ok := recordField(root, "hostPorts"); ok {
		hpCfg, err := decodeHostPortsConfig(hpRec)
		if err != nil {
			return Config{}, fmt.Errorf("validate %s: %w", name, err)
		}
		cfg.HostPorts = hpCfg
	}

	cfg.HealthListen = HealthListenConfig{Addr: DefaultHealthListenAddr}
	if hlRec, ok := recordField(root, "healthListen"); ok {
		addr := mustStringField(hlRec, "addr")
		if _, err := parseNodeListenAddr("healthListen.addr", hostport.ProtocolTCP, addr); err != nil {
			return Config{}, fmt.Errorf("validate %s: %w", name, err)
		}
		cfg.HealthListen.Addr = addr
	}

	netCfg, err := decodeNetworkConfig(root)
	if err != nil {
		return Config{}, fmt.Errorf("validate %s: %w", name, err)
	}
	cfg.Network = netCfg

	if liveRec, ok := recordField(root, "liveness"); ok {
		liveCfg, err := decodeLivenessConfig(liveRec)
		if err != nil {
			return Config{}, fmt.Errorf("validate %s: %w", name, err)
		}
		cfg.Liveness = &liveCfg
	}

	if logsRec, ok := recordField(root, "logs"); ok {
		logsCfg, err := decodeLogsConfig(logsRec)
		if err != nil {
			return Config{}, fmt.Errorf("validate %s: %w", name, err)
		}
		cfg.Logs = &logsCfg
	}

	if mpRec, ok := recordField(root, "mountPolicy"); ok {
		mp, err := decodeMountPolicy(mpRec)
		if err != nil {
			return Config{}, fmt.Errorf("validate %s: mountPolicy: %w", name, err)
		}
		cfg.MountPolicy = mp
	}

	infraDirs := make([]string, 0, 4+len(cfg.CDISpecDirs))
	infraDirs = append(infraDirs, path.Dir(path.Clean(cfg.Containerd.Socket)), cfg.CNI.BinDir, cfg.CNI.NetnsDir)
	if cfg.CNI.DataDir != "" {
		infraDirs = append(infraDirs, cfg.CNI.DataDir)
	}
	infraDirs = append(infraDirs, cfg.CDISpecDirs...)
	if err := ValidateMountPolicyAgainstInfraDirs(cfg.MountPolicy, infraDirs); err != nil {
		return Config{}, fmt.Errorf("validate %s: mountPolicy: %w", name, err)
	}

	if err := validateDistinctNodeListenPorts(cfg.ListenPorts()); err != nil {
		return Config{}, fmt.Errorf("validate %s: %w", name, err)
	}

	runtimeClass := mustStringField(unitRec, "runtimeClass")
	if _, err := ResolveRuntime(cfg.Runtimes, runtimeClass); err != nil {
		return Config{}, fmt.Errorf("validate %s: unit.runtimeClass: %w", name, err)
	}

	containersRec, _ := recordField(unitRec, "containers")
	entries, err := orderedset.Entries(containersRec)
	if err != nil {
		return Config{}, fmt.Errorf("validate %s: unit.containers: %w", name, err)
	}
	containers := make([]UnitContainerSpec, len(entries))
	for i, entry := range entries {
		cSpec, err := decodeUnitContainer(name, entry)
		if err != nil {
			return Config{}, err
		}
		if _, err := EvaluateMounts(cfg.MountPolicy, unitTenant, cSpec.Mounts); err != nil {
			return Config{}, fmt.Errorf("validate %s: unit.containers.%s.mounts: %w", name, cSpec.Name, err)
		}
		containers[i] = cSpec
	}

	lc := lifecycle.Spec{
		RestartPolicy:  policy,
		StopGraceMs:    mustIntField(unitRec, "stopGraceMs"),
		BackoffBaseMs:  mustIntField(unitRec, "backoffBaseMs"),
		BackoffMaxMs:   mustIntField(unitRec, "backoffMaxMs"),
		BackoffResetMs: mustIntField(unitRec, "backoffResetMs"),
		CNICount:       2, // loopback followed by bridge + host-local
		ContainerCount: len(containers),
	}
	if err := lc.Validate(); err != nil {
		return Config{}, fmt.Errorf("validate %s: %w", name, err)
	}

	cfg.Unit = UnitSpec{
		ID:           unitID,
		Tenant:       unitTenant,
		RuntimeClass: runtimeClass,
		Containers:   containers,
		Lifecycle:    lc,
	}
	return cfg, nil
}

func decodeUnitContainer(cfgName string, entry orderedset.Entry) (UnitContainerSpec, error) {
	cRec := entry.Value
	cname := entry.Key

	var mounts []Mount
	if mountRec, ok := recordField(cRec, "mounts"); ok && len(mountRec.Fields) > 0 {
		type namedMount struct {
			name string
			m    Mount
		}
		namedMounts := make([]namedMount, 0, len(mountRec.Fields))
		for _, mf := range mountRec.Fields {
			mRec := mf.Value.(lkal.Record)
			m := Mount{
				Source:      mustStringField(mRec, "source"),
				Destination: mustStringField(mRec, "destination"),
				Type:        mustStringField(mRec, "type"),
				Options:     optionalStringList(mRec, "options"),
			}
			namedMounts = append(namedMounts, namedMount{name: mf.Key, m: m})
		}
		slices.SortFunc(namedMounts, func(a, b namedMount) int {
			return strings.Compare(a.name, b.name)
		})
		mounts = make([]Mount, len(namedMounts))
		for i, nm := range namedMounts {
			mounts[i] = nm.m
		}
	}

	workingDir := optionalStringField(cRec, "workingDir")
	if workingDir != "" && (!strings.HasPrefix(workingDir, "/") || filepath.Clean(workingDir) != workingDir) {
		return UnitContainerSpec{}, fmt.Errorf("validate %s: unit.containers.%s.workingDir %q must be a clean absolute path", cfgName, cname, workingDir)
	}

	var env []string
	if envRec, ok := recordField(cRec, "env"); ok && len(envRec.Fields) > 0 {
		env = make([]string, 0, len(envRec.Fields))
		for _, ef := range envRec.Fields {
			env = append(env, ef.Key+"="+string(ef.Value.(lkal.String)))
		}
		slices.Sort(env)
	}

	cdiDevices := optionalStringList(cRec, "cdiDevices")
	for _, dev := range cdiDevices {
		if !IsQualifiedCDIDevice(dev) {
			return UnitContainerSpec{}, fmt.Errorf("validate %s: unit.containers.%s.cdiDevices entry %q is not a qualified CDI device name", cfgName, cname, dev)
		}
	}

	return UnitContainerSpec{
		Name:       cname,
		Order:      entry.Order,
		Image:      mustStringField(cRec, "image"),
		Command:    optionalStringList(cRec, "command"),
		Args:       optionalStringList(cRec, "args"),
		Env:        env,
		Mounts:     mounts,
		WorkingDir: workingDir,
		CDIDevices: cdiDevices,
	}, nil
}

// IsQualifiedCDIDevice reports whether dev matches the qualified CDI device grammar <vendor>/<class>=<name>.
func IsQualifiedCDIDevice(dev string) bool {
	if len(dev) < 5 || len(dev) > 253 {
		return false
	}
	qualifier, name, ok := strings.Cut(dev, "=")
	if !ok {
		return false
	}
	vendor, class, ok := strings.Cut(qualifier, "/")
	if !ok || strings.Contains(class, "/") {
		return false
	}
	return isValidCDIVendorOrClass(vendor) && isValidCDIVendorOrClass(class) && isValidCDIDeviceName(name)
}

func isValidCDIVendorOrClass(s string) bool {
	if len(s) == 0 || !isASCIILetter(s[0]) {
		return false
	}
	if len(s) > 1 && !isASCIIAlphaNum(s[len(s)-1]) {
		return false
	}
	for i := 1; i < len(s)-1; i++ {
		b := s[i]
		if !isASCIIAlphaNum(b) && b != '.' && b != '-' && b != '_' {
			return false
		}
	}
	return true
}

func isValidCDIDeviceName(s string) bool {
	if len(s) == 0 || !isASCIIAlphaNum(s[0]) {
		return false
	}
	if len(s) > 1 && !isASCIIAlphaNum(s[len(s)-1]) {
		return false
	}
	for i := 1; i < len(s)-1; i++ {
		b := s[i]
		if !isASCIIAlphaNum(b) && b != '.' && b != '-' && b != '_' && b != ':' {
			return false
		}
	}
	return true
}

func validateCNIRange(rc CNIRangeConfig) error {
	pfx, err := netip.ParsePrefix(rc.Subnet)
	if err != nil {
		return fmt.Errorf("invalid subnet %q: %w", rc.Subnet, err)
	}
	checkAddr := func(label, raw string) error {
		if raw == "" {
			return nil
		}
		addr, err := netip.ParseAddr(raw)
		if err != nil || addr.Zone() != "" {
			return fmt.Errorf("invalid %s %q", label, raw)
		}
		if !pfx.Contains(addr) {
			return fmt.Errorf("%s %q is outside subnet %s", label, raw, rc.Subnet)
		}
		return nil
	}
	if err := checkAddr("gateway", rc.Gateway); err != nil {
		return err
	}
	if err := checkAddr("rangeStart", rc.RangeStart); err != nil {
		return err
	}
	if err := checkAddr("rangeEnd", rc.RangeEnd); err != nil {
		return err
	}
	if rc.RangeStart != "" && rc.RangeEnd != "" {
		s, _ := netip.ParseAddr(rc.RangeStart)
		e, _ := netip.ParseAddr(rc.RangeEnd)
		if e.Less(s) {
			return errors.New("rangeEnd must be >= rangeStart")
		}
	}
	return nil
}

func parseRestartPolicy(s string) (lifecycle.RestartPolicy, error) {
	switch s {
	case "never":
		return lifecycle.RestartNever, nil
	case "onFailure":
		return lifecycle.RestartOnFailure, nil
	case "always":
		return lifecycle.RestartAlways, nil
	default:
		return 0, fmt.Errorf("unknown restart policy %q", s)
	}
}

func hasField(rec lkal.Record, key string) bool {
	for _, f := range rec.Fields {
		if f.Key == key {
			return true
		}
	}
	return false
}

func recordField(rec lkal.Record, key string) (lkal.Record, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			r, ok := f.Value.(lkal.Record)
			return r, ok
		}
	}
	return lkal.Record{}, false
}

func listField(rec lkal.Record, key string) (lkal.List, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			l, ok := f.Value.(lkal.List)
			return l, ok
		}
	}
	return nil, false
}

func mustStringField(rec lkal.Record, key string) string {
	for _, f := range rec.Fields {
		if f.Key == key {
			return string(f.Value.(lkal.String))
		}
	}
	return ""
}

func optionalStringField(rec lkal.Record, key string) string {
	for _, f := range rec.Fields {
		if f.Key == key {
			if s, ok := f.Value.(lkal.String); ok {
				return string(s)
			}
		}
	}
	return ""
}

func mustEnumField(rec lkal.Record, key string) string {
	for _, f := range rec.Fields {
		if f.Key == key {
			return string(f.Value.(lkal.Enum))
		}
	}
	return ""
}

func decodeHostPortsConfig(hpRec lkal.Record) (HostPortsConfig, error) {
	rangesRec, ok := recordField(hpRec, "allowedRanges")
	if !ok {
		return HostPortsConfig{}, nil
	}
	out := make(hostport.AllowedRanges, len(rangesRec.Fields))
	for _, fld := range rangesRec.Fields {
		entry := fld.Value.(lkal.Record)
		var rng hostport.AllowedRange
		for _, ef := range entry.Fields {
			switch ef.Key {
			case "min":
				rng.Min = uint16(ef.Value.(lkal.Int))
			case "max":
				rng.Max = uint16(ef.Value.(lkal.Int))
			case "protocols":
				list := ef.Value.(lkal.List)
				protos := make([]hostport.Protocol, len(list))
				for i, item := range list {
					protos[i] = hostport.Protocol(item.(lkal.Enum))
				}
				rng.Protocols = protos
			}
		}
		out[fld.Key] = rng
	}
	if err := out.Validate(); err != nil {
		return HostPortsConfig{}, err
	}
	return HostPortsConfig{AllowedRanges: out}, nil
}

func decodeNetworkConfig(root lkal.Record) (NetworkConfig, error) {
	cfg := NetworkConfig{
		RTProto: DefaultNetworkRTProto,
		WireGuard: WireGuardConfig{
			ListenPort:         DefaultWireGuardListenPort,
			Device:             DefaultWireGuardDevice,
			PeerStaleTimeoutMs: DefaultWireGuardPeerStaleMs,
		},
	}
	netRec, ok := recordField(root, "network")
	if !ok {
		return cfg, nil
	}
	cfg.Uplink = optionalStringField(netRec, "uplink")
	if cfg.Uplink != "" {
		if err := validateLinuxInterfaceName("network.uplink", cfg.Uplink); err != nil {
			return NetworkConfig{}, err
		}
	}
	if mtu, ok := optionalIntField(netRec, "mtu"); ok {
		cfg.MTU = int(mtu)
	}
	cfg.RTProto = int(mustIntField(netRec, "rtproto"))
	cfg.SNATAddressV4 = optionalStringField(netRec, "snatAddressV4")
	if cfg.SNATAddressV4 != "" {
		if err := validateSNATAddress("network.snatAddressV4", cfg.SNATAddressV4, false); err != nil {
			return NetworkConfig{}, err
		}
	}
	cfg.SNATAddressV6 = optionalStringField(netRec, "snatAddressV6")
	if cfg.SNATAddressV6 != "" {
		if err := validateSNATAddress("network.snatAddressV6", cfg.SNATAddressV6, true); err != nil {
			return NetworkConfig{}, err
		}
	}
	if wgRec, ok := recordField(netRec, "wireguard"); ok {
		cfg.WireGuard = WireGuardConfig{
			ListenPort:         uint16(mustIntField(wgRec, "listenPort")),
			Device:             mustStringField(wgRec, "device"),
			PeerStaleTimeoutMs: mustIntField(wgRec, "peerStaleTimeoutMs"),
		}
	}
	if err := validateLinuxInterfaceName("network.wireguard.device", cfg.WireGuard.Device); err != nil {
		return NetworkConfig{}, err
	}
	if netpol.IsTenantBridgeName(cfg.WireGuard.Device) {
		return NetworkConfig{}, fmt.Errorf("network.wireguard.device %q must not use reserved %q prefix", cfg.WireGuard.Device, netpol.TenantBridgePrefix)
	}
	if cfg.WireGuard.Device == "lo" {
		return NetworkConfig{}, errors.New(`network.wireguard.device must not be "lo"`)
	}
	if cfg.Uplink != "" && cfg.WireGuard.Device == cfg.Uplink {
		return NetworkConfig{}, fmt.Errorf("network.wireguard.device %q must differ from network.uplink", cfg.WireGuard.Device)
	}
	return cfg, nil
}

func decodeLivenessConfig(rec lkal.Record) (LivenessConfig, error) {
	endpoints := optionalStringList(rec, "endpoints")
	for i, ep := range endpoints {
		if err := validateHTTPSURL(fmt.Sprintf("liveness.endpoints[%d]", i), ep); err != nil {
			return LivenessConfig{}, err
		}
	}
	listenAddr := mustStringField(rec, "listenAddr")
	if _, err := parseNodeListenAddr("liveness.listenAddr", hostport.ProtocolTCP, listenAddr); err != nil {
		return LivenessConfig{}, err
	}
	advertiseAddr := mustStringField(rec, "advertiseAddr")
	if err := validateAdvertiseAddr("liveness.advertiseAddr", advertiseAddr); err != nil {
		return LivenessConfig{}, err
	}
	return LivenessConfig{
		Endpoints:           endpoints,
		ListenAddr:          listenAddr,
		AdvertiseAddr:       advertiseAddr,
		HeartbeatIntervalMs: mustIntField(rec, "heartbeatIntervalMs"),
	}, nil
}

func decodeLogsConfig(rec lkal.Record) (LogsConfig, error) {
	listenAddr := mustStringField(rec, "listenAddr")
	if _, err := parseNodeListenAddr("logs.listenAddr", hostport.ProtocolTCP, listenAddr); err != nil {
		return LogsConfig{}, err
	}
	advertiseAddr := mustStringField(rec, "advertiseAddr")
	if err := validateAdvertiseAddr("logs.advertiseAddr", advertiseAddr); err != nil {
		return LogsConfig{}, err
	}
	return LogsConfig{
		ListenAddr:           listenAddr,
		AdvertiseAddr:        advertiseAddr,
		MaxFileBytes:         mustIntField(rec, "maxFileBytes"),
		MaxFiles:             int(mustIntField(rec, "maxFiles")),
		MaxUnitTotalBytes:    mustIntField(rec, "maxUnitTotalBytes"),
		RetentionAfterExitMs: mustIntField(rec, "retentionAfterExitMs"),
	}, nil
}

var ipv4BroadcastAddr = netip.AddrFrom4([4]byte{255, 255, 255, 255})

func parseNodeListenAddr(field string, proto hostport.Protocol, raw string) (hostport.ListenPort, error) {
	lp, err := hostport.ParseListenAddr(field, proto, raw)
	if err != nil {
		return hostport.ListenPort{}, fmt.Errorf("%s: %w", field, err)
	}
	host, _, _ := net.SplitHostPort(raw)
	if strings.HasPrefix(raw, "[") {
		if err := validateBracketedIPv6(field, host); err != nil {
			return hostport.ListenPort{}, err
		}
		return lp, nil
	}
	if host != "" {
		if err := validateListenHost(field, host); err != nil {
			return hostport.ListenPort{}, err
		}
	}
	return lp, nil
}

func validateBracketedIPv6(field, host string) error {
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.Is6() {
		return fmt.Errorf("%s: bracketed host %q must be an IPv6 literal", field, host)
	}
	if addr.Zone() != "" {
		return fmt.Errorf("%s: IPv6 zone is not allowed in %q", field, host)
	}
	if addr.Is4In6() {
		return fmt.Errorf("%s: IPv4-mapped IPv6 address %q is not allowed", field, host)
	}
	return nil
}

func validateListenHost(field, host string) error {
	for i := range len(host) {
		if host[i] <= 0x20 || host[i] >= 0x7f {
			return fmt.Errorf("%s: invalid host %q", field, host)
		}
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return fmt.Errorf("%s: IPv6 zone is not allowed in %q", field, host)
		}
		return nil
	}
	if !isValidHostname(host) {
		return fmt.Errorf("%s: invalid host %q", field, host)
	}
	return nil
}

func validateAdvertiseAddr(field, raw string) error {
	if _, err := hostport.ParseListenAddr(field, hostport.ProtocolTCP, raw); err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}
	host, _, _ := net.SplitHostPort(raw)
	if strings.HasPrefix(raw, "[") {
		if err := validateBracketedIPv6(field, host); err != nil {
			return err
		}
	}
	return validateNonWildcardHost(field, host)
}

func validateNonWildcardHost(field, host string) error {
	if host == "" {
		return fmt.Errorf("%s: must specify a non-wildcard host", field)
	}
	for i := range len(host) {
		if host[i] <= 0x20 || host[i] >= 0x7f {
			return fmt.Errorf("%s: invalid host %q", field, host)
		}
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return fmt.Errorf("%s: IPv6 zone is not allowed in %q", field, host)
		}
		if addr.Is4In6() {
			return fmt.Errorf("%s: IPv4-mapped IPv6 address %q is not allowed", field, host)
		}
		if addr.IsUnspecified() {
			return fmt.Errorf("%s: wildcard address %q is not allowed", field, host)
		}
		if addr.IsMulticast() {
			return fmt.Errorf("%s: multicast address %q is not allowed", field, host)
		}
		if addr.Is4() {
			if addr.As4()[0] == 0 {
				return fmt.Errorf("%s: reserved address %q is not allowed", field, host)
			}
			if addr == ipv4BroadcastAddr {
				return fmt.Errorf("%s: broadcast address %q is not allowed", field, host)
			}
		}
		return nil
	}
	if !isValidHostname(host) {
		return fmt.Errorf("%s: invalid host %q", field, host)
	}
	return nil
}

func isValidHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	for _, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 {
			return false
		}
		if !isASCIIAlphaNum(lbl[0]) || !isASCIIAlphaNum(lbl[len(lbl)-1]) {
			return false
		}
		for i := 1; i < len(lbl)-1; i++ {
			if !isASCIIAlphaNum(lbl[i]) && lbl[i] != '-' {
				return false
			}
		}
	}
	// Reject all-numeric final labels so malformed numeric IPs (e.g. "0.0.0.00") cannot bypass netip.ParseAddr.
	last := labels[len(labels)-1]
	allDigits := true
	for i := range len(last) {
		if last[i] < '0' || last[i] > '9' {
			allDigits = false
			break
		}
	}
	return !allDigits
}

func validateHTTPSURL(field, raw string) error {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return fmt.Errorf("%s: invalid URL %q", field, raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s: invalid URL %q: %w", field, raw, err)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("%s: URL %q must use https scheme", field, raw)
	}
	if u.User != nil {
		return fmt.Errorf("%s: URL must not contain userinfo", field)
	}
	if u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "?#") {
		return fmt.Errorf("%s: URL must not contain query or fragment", field)
	}
	if u.Host == "" {
		return fmt.Errorf("%s: URL %q must include a host", field, raw)
	}
	if u.Port() != "" {
		if _, err := hostport.ParseListenAddr(field, hostport.ProtocolTCP, u.Host); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return fmt.Errorf("%s: URL %q has empty port", field, raw)
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		if err := validateBracketedIPv6(field, host); err != nil {
			return err
		}
	}
	return validateNonWildcardHost(field, host)
}

func validateLinuxInterfaceName(field, name string) error {
	if len(name) == 0 || len(name) > 15 || name == "." || name == ".." {
		return fmt.Errorf("%s: invalid Linux interface name %q", field, name)
	}
	for i := range len(name) {
		b := name[i]
		if b <= 0x20 || b >= 0x7f || b == '/' {
			return fmt.Errorf("%s: invalid Linux interface name %q", field, name)
		}
	}
	return nil
}

func validateSNATAddress(field, raw string, wantV6 bool) error {
	addr, err := netip.ParseAddr(raw)
	if err != nil || addr.Zone() != "" || addr.Is4In6() || addr.String() != raw || addr.Is6() != wantV6 {
		return fmt.Errorf("%s: invalid canonical address %q", field, raw)
	}
	if addr.IsUnspecified() || addr.IsLoopback() || addr.IsMulticast() || addr.IsLinkLocalUnicast() {
		return fmt.Errorf("%s: non-routable address %q is not allowed", field, raw)
	}
	return nil
}

func validateDistinctNodeListenPorts(ports []hostport.ListenPort) error {
	for i := range ports {
		for j := i + 1; j < len(ports); j++ {
			if ports[i].Proto == ports[j].Proto && ports[i].Port == ports[j].Port {
				return fmt.Errorf("%s (%s/%d) collides with %s (%s/%d)",
					ports[j].Name, ports[j].Proto, ports[j].Port,
					ports[i].Name, ports[i].Proto, ports[i].Port)
			}
		}
	}
	return nil
}

func mustIntField(rec lkal.Record, key string) int64 {
	for _, f := range rec.Fields {
		if f.Key == key {
			return int64(f.Value.(lkal.Int))
		}
	}
	return 0
}

func mustBoolField(rec lkal.Record, key string) bool {
	for _, f := range rec.Fields {
		if f.Key == key {
			return bool(f.Value.(lkal.Bool))
		}
	}
	return false
}

func decodeMountPolicy(rec lkal.Record) (*MountPolicy, error) {
	mp := &MountPolicy{
		AllowTmpfs:            mustBoolField(rec, "allowTmpfs"),
		AllowTmpfsExec:        mustBoolField(rec, "allowTmpfsExec"),
		DefaultTmpfsSizeBytes: mustIntField(rec, "defaultTmpfsSizeBytes"),
		MaxTmpfsSizeBytes:     mustIntField(rec, "maxTmpfsSizeBytes"),
	}
	if ahpRec, ok := recordField(rec, "allowedHostPaths"); ok && len(ahpRec.Fields) > 0 {
		mp.AllowedHostPaths = make(map[string]AllowedHostPath, len(ahpRec.Fields))
		for _, fld := range ahpRec.Fields {
			entryRec := fld.Value.(lkal.Record)
			mp.AllowedHostPaths[fld.Key] = AllowedHostPath{
				PathPrefix: mustStringField(entryRec, "pathPrefix"),
				Tenant:     mustStringField(entryRec, "tenant"),
				ReadOnly:   mustBoolField(entryRec, "readOnly"),
				AllowExec:  mustBoolField(entryRec, "allowExec"),
			}
		}
	}
	if err := ValidateMountPolicy(mp); err != nil {
		return nil, err
	}
	return mp, nil
}

func optionalIntField(rec lkal.Record, key string) (int64, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			if v, ok := f.Value.(lkal.Int); ok {
				return int64(v), true
			}
		}
	}
	return 0, false
}

func optionalStringList(rec lkal.Record, key string) []string {
	list, ok := listField(rec, key)
	if !ok || len(list) == 0 {
		return nil
	}
	out := make([]string, len(list))
	for i, el := range list {
		out[i] = string(el.(lkal.String))
	}
	return out
}
