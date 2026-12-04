//go:build k8sdiff

package k8sdiff

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Kaikei-e/Nayutar/core/sim"
)

const (
	// ContentTypeJSON is the default JSON media type for Kubernetes REST requests.
	ContentTypeJSON = "application/json"
	// ContentTypeApplyYAML is required by Kubernetes Server-Side Apply (even for JSON bodies).
	ContentTypeApplyYAML = "application/apply-patch+yaml"
	// ContentTypeJSONPatch is RFC 6902 JSON Patch.
	ContentTypeJSONPatch = "application/json-patch+json"
	// ContentTypeMergePatch is RFC 7396 JSON Merge Patch.
	ContentTypeMergePatch = "application/merge-patch+json"
	// ContentTypeStrategicMergePatch is Kubernetes Strategic Merge Patch.
	ContentTypeStrategicMergePatch = "application/strategic-merge-patch+json"

	defaultK8sMaxBodyBytes int64 = 8 << 20
	defaultK8sMaxWatchLine       = 4 << 20
	defaultK8sPollInterval       = 250 * time.Millisecond
)

// K8sConfig holds connection parameters for a live Kubernetes API server.
type K8sConfig struct {
	Server             string
	CAData             []byte
	CertData           []byte
	KeyData            []byte
	BearerToken        string
	InsecureSkipVerify bool
	KubeconfigPath     string
	Clock              sim.Clock
	Net                sim.Net
}

type kubeconfigJSON struct {
	Clusters []struct {
		Name    string `json:"name"`
		Cluster struct {
			Server                   string `json:"server"`
			CertificateAuthority     string `json:"certificate-authority"`
			CertificateAuthorityData string `json:"certificate-authority-data"`
			InsecureSkipTLSVerify    bool   `json:"insecure-skip-tls-verify"`
		} `json:"cluster"`
	} `json:"clusters"`
	Users []struct {
		Name string `json:"name"`
		User struct {
			ClientCertificate     string `json:"client-certificate"`
			ClientCertificateData string `json:"client-certificate-data"`
			ClientKey             string `json:"client-key"`
			ClientKeyData         string `json:"client-key-data"`
			Token                 string `json:"token"`
		} `json:"user"`
	} `json:"users"`
}

// LoadK8sConfig loads Kubernetes API connection parameters from NAYUTAR_K8S_SERVER
// or via `kubectl config view --raw --minify -o json`.
func LoadK8sConfig(ctx context.Context) (K8sConfig, error) {
	if server := strings.TrimSpace(os.Getenv("NAYUTAR_K8S_SERVER")); server != "" {
		cfg := K8sConfig{
			Server:         server,
			BearerToken:    strings.TrimSpace(os.Getenv("NAYUTAR_K8S_TOKEN")),
			KubeconfigPath: strings.TrimSpace(os.Getenv("NAYUTAR_K8S_KUBECONFIG")),
		}
		if p := strings.TrimSpace(os.Getenv("NAYUTAR_K8S_CA_FILE")); p != "" {
			b, err := os.ReadFile(p)
			if err != nil {
				return K8sConfig{}, fmt.Errorf("k8sdiff: read NAYUTAR_K8S_CA_FILE: %w", err)
			}
			cfg.CAData = b
		}
		if p := strings.TrimSpace(os.Getenv("NAYUTAR_K8S_CERT_FILE")); p != "" {
			b, err := os.ReadFile(p)
			if err != nil {
				return K8sConfig{}, fmt.Errorf("k8sdiff: read NAYUTAR_K8S_CERT_FILE: %w", err)
			}
			cfg.CertData = b
		}
		if p := strings.TrimSpace(os.Getenv("NAYUTAR_K8S_KEY_FILE")); p != "" {
			b, err := os.ReadFile(p)
			if err != nil {
				return K8sConfig{}, fmt.Errorf("k8sdiff: read NAYUTAR_K8S_KEY_FILE: %w", err)
			}
			cfg.KeyData = b
		}
		return cfg, nil
	}

	kubeconfig := strings.TrimSpace(os.Getenv("NAYUTAR_K8S_KUBECONFIG"))
	if kubeconfig == "" {
		kubeconfig = strings.TrimSpace(os.Getenv("KUBECONFIG"))
	}
	args := []string{"config", "view", "--raw", "--minify", "-o", "json"}
	if kubeconfig != "" {
		args = append([]string{"--kubeconfig", kubeconfig}, args...)
	}
	cmd := exec.CommandContext(ctx, "kubectl", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return K8sConfig{}, fmt.Errorf("k8sdiff: kubectl config view failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	var kc kubeconfigJSON
	if err := json.Unmarshal(out, &kc); err != nil {
		return K8sConfig{}, fmt.Errorf("k8sdiff: parse kubeconfig json: %w", err)
	}
	if len(kc.Clusters) == 0 || kc.Clusters[0].Cluster.Server == "" {
		return K8sConfig{}, errors.New("k8sdiff: kubeconfig contains no active cluster server")
	}
	cl := kc.Clusters[0].Cluster
	cfg := K8sConfig{
		Server:             cl.Server,
		InsecureSkipVerify: cl.InsecureSkipTLSVerify,
		KubeconfigPath:     kubeconfig,
	}
	if cl.CertificateAuthorityData != "" {
		b, err := base64.StdEncoding.DecodeString(cl.CertificateAuthorityData)
		if err != nil {
			return K8sConfig{}, fmt.Errorf("k8sdiff: decode certificate-authority-data: %w", err)
		}
		cfg.CAData = b
	} else if cl.CertificateAuthority != "" {
		b, err := os.ReadFile(cl.CertificateAuthority)
		if err != nil {
			return K8sConfig{}, fmt.Errorf("k8sdiff: read certificate-authority: %w", err)
		}
		cfg.CAData = b
	}
	if len(kc.Users) > 0 {
		u := kc.Users[0].User
		cfg.BearerToken = u.Token
		if u.ClientCertificateData != "" {
			b, err := base64.StdEncoding.DecodeString(u.ClientCertificateData)
			if err != nil {
				return K8sConfig{}, fmt.Errorf("k8sdiff: decode client-certificate-data: %w", err)
			}
			cfg.CertData = b
		} else if u.ClientCertificate != "" {
			b, err := os.ReadFile(u.ClientCertificate)
			if err != nil {
				return K8sConfig{}, fmt.Errorf("k8sdiff: read client-certificate: %w", err)
			}
			cfg.CertData = b
		}
		if u.ClientKeyData != "" {
			b, err := base64.StdEncoding.DecodeString(u.ClientKeyData)
			if err != nil {
				return K8sConfig{}, fmt.Errorf("k8sdiff: decode client-key-data: %w", err)
			}
			cfg.KeyData = b
		} else if u.ClientKey != "" {
			b, err := os.ReadFile(u.ClientKey)
			if err != nil {
				return K8sConfig{}, fmt.Errorf("k8sdiff: read client-key: %w", err)
			}
			cfg.KeyData = b
		}
	}
	return cfg, nil
}

// K8sStatus mirrors the core Kubernetes metav1.Status payload.
type K8sStatus struct {
	Kind    string         `json:"kind"`
	Status  string         `json:"status"`
	Message string         `json:"message"`
	Reason  string         `json:"reason"`
	Code    int            `json:"code"`
	Details map[string]any `json:"details,omitempty"`
}

// K8sError represents a non-2xx HTTP response or inline ERROR event from Kubernetes.
type K8sError struct {
	HTTPStatus int
	Status     K8sStatus
	RawBody    string
}

func (e *K8sError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Status.Message != "" {
		return fmt.Sprintf("k8sdiff: k8s error %d (%s): %s", e.HTTPStatus, e.Status.Reason, e.Status.Message)
	}
	return fmt.Sprintf("k8sdiff: k8s HTTP %d: %s", e.HTTPStatus, e.RawBody)
}

// IsK8sGone reports whether err represents a Kubernetes 410 Gone / Expired resourceVersion error.
func IsK8sGone(err error) bool {
	var ke *K8sError
	if !errors.As(err, &ke) {
		return false
	}
	return ke.HTTPStatus == http.StatusGone || ke.Status.Code == http.StatusGone || ke.Status.Reason == "Expired"
}

// IsK8sConflict reports whether err represents a Kubernetes 409 Conflict error.
func IsK8sConflict(err error) bool {
	var ke *K8sError
	if !errors.As(err, &ke) {
		return false
	}
	return ke.HTTPStatus == http.StatusConflict || ke.Status.Code == http.StatusConflict || ke.Status.Reason == "Conflict"
}

// IsK8sNotFound reports whether err represents a Kubernetes 404 NotFound error.
func IsK8sNotFound(err error) bool {
	var ke *K8sError
	if !errors.As(err, &ke) {
		return false
	}
	return ke.HTTPStatus == http.StatusNotFound || ke.Status.Code == http.StatusNotFound || ke.Status.Reason == "NotFound"
}

// K8sClient is a stdlib-only Kubernetes REST and raw NDJSON Watch client.
type K8sClient struct {
	baseURL        string
	token          string
	kubeconfigPath string
	hc             *http.Client
	clock          sim.Clock
}

// NewK8sClient constructs a K8sClient from cfg, routing transport dials through sim.Net.
func NewK8sClient(cfg K8sConfig) (*K8sClient, error) {
	if strings.TrimSpace(cfg.Server) == "" {
		return nil, errors.New("k8sdiff: empty Kubernetes server URL")
	}
	netImpl := cfg.Net
	if netImpl == nil {
		netImpl = sim.RealNet()
	}
	clk := cfg.Clock
	if clk == nil {
		clk = sim.RealClock()
	}
	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: cfg.InsecureSkipVerify,
	}
	if len(cfg.CAData) > 0 {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(cfg.CAData) {
			return nil, errors.New("k8sdiff: failed to append Kubernetes CA certificate")
		}
		tlsCfg.RootCAs = pool
	}
	if len(cfg.CertData) > 0 && len(cfg.KeyData) > 0 {
		cert, err := tls.X509KeyPair(cfg.CertData, cfg.KeyData)
		if err != nil {
			return nil, fmt.Errorf("k8sdiff: load Kubernetes client cert/key: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	tr := &http.Transport{
		DialContext:     netImpl.DialContext,
		TLSClientConfig: tlsCfg,
	}
	return &K8sClient{
		baseURL:        strings.TrimRight(cfg.Server, "/"),
		token:          cfg.BearerToken,
		kubeconfigPath: cfg.KubeconfigPath,
		hc:             &http.Client{Transport: tr},
		clock:          clk,
	}, nil
}

// CloseIdleConnections releases idle HTTP connections on the underlying transport.
func (c *K8sClient) CloseIdleConnections() {
	if c != nil && c.hc != nil {
		c.hc.CloseIdleConnections()
	}
}

// Clock returns the sim.Clock used for polling and timeouts.
func (c *K8sClient) Clock() sim.Clock {
	return c.clock
}

func (c *K8sClient) newRequest(ctx context.Context, method, apiPath string, query url.Values, contentType string, body []byte) (*http.Request, error) {
	target := c.baseURL + apiPath
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", ContentTypeJSON)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	return req, nil
}

func decodeK8sError(statusCode int, body []byte) *K8sError {
	ke := &K8sError{
		HTTPStatus: statusCode,
		RawBody:    strings.TrimSpace(string(body)),
	}
	var st K8sStatus
	if err := json.Unmarshal(body, &st); err == nil && (st.Reason != "" || st.Message != "" || st.Code != 0) {
		ke.Status = st
	}
	return ke
}

func (c *K8sClient) doJSON(ctx context.Context, method, apiPath string, query url.Values, contentType string, payload any) (map[string]any, int, error) {
	var body []byte
	if payload != nil {
		switch v := payload.(type) {
		case []byte:
			body = v
		default:
			b, err := json.Marshal(payload)
			if err != nil {
				return nil, 0, fmt.Errorf("k8sdiff: marshal request body: %w", err)
			}
			body = b
		}
	}
	req, err := c.newRequest(ctx, method, apiPath, query, contentType, body)
	if err != nil {
		return nil, 0, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, defaultK8sMaxBodyBytes+1))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if int64(len(data)) > defaultK8sMaxBodyBytes {
		return nil, resp.StatusCode, fmt.Errorf("k8sdiff: response body exceeds %d bytes", defaultK8sMaxBodyBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, decodeK8sError(resp.StatusCode, data)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, resp.StatusCode, nil
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("k8sdiff: decode response json: %w", err)
	}
	return out, resp.StatusCode, nil
}

// Create sends POST apiPath with a JSON body.
func (c *K8sClient) Create(ctx context.Context, apiPath string, obj any) (map[string]any, int, error) {
	return c.doJSON(ctx, http.MethodPost, apiPath, nil, ContentTypeJSON, obj)
}

// Get sends GET apiPath.
func (c *K8sClient) Get(ctx context.Context, apiPath string) (map[string]any, int, error) {
	return c.doJSON(ctx, http.MethodGet, apiPath, nil, "", nil)
}

// List sends GET apiPath with optional query parameters.
func (c *K8sClient) List(ctx context.Context, apiPath string, query url.Values) (map[string]any, int, error) {
	return c.doJSON(ctx, http.MethodGet, apiPath, query, "", nil)
}

// Put sends PUT apiPath with a JSON body.
func (c *K8sClient) Put(ctx context.Context, apiPath string, obj any) (map[string]any, int, error) {
	return c.doJSON(ctx, http.MethodPut, apiPath, nil, ContentTypeJSON, obj)
}

// Patch sends PATCH apiPath with contentType and optional query parameters.
func (c *K8sClient) Patch(ctx context.Context, apiPath string, query url.Values, contentType string, patchPayload any) (map[string]any, int, error) {
	return c.doJSON(ctx, http.MethodPatch, apiPath, query, contentType, patchPayload)
}

// ServerSideApply performs a Kubernetes Server-Side Apply PATCH using application/apply-patch+yaml.
func (c *K8sClient) ServerSideApply(ctx context.Context, apiPath, fieldManager string, force bool, obj any) (map[string]any, int, error) {
	q := url.Values{"fieldManager": {fieldManager}}
	if force {
		q.Set("force", "true")
	}
	return c.Patch(ctx, apiPath, q, ContentTypeApplyYAML, obj)
}

// Delete sends DELETE apiPath with optional query parameters.
func (c *K8sClient) Delete(ctx context.Context, apiPath string, query url.Values) (int, error) {
	_, code, err := c.doJSON(ctx, http.MethodDelete, apiPath, query, "", nil)
	return code, err
}

// CreateNamespace creates a Namespace with optional labels.
func (c *K8sClient) CreateNamespace(ctx context.Context, name string, labels map[string]string) error {
	meta := map[string]any{"name": name}
	if len(labels) > 0 {
		meta["labels"] = labels
	}
	_, _, err := c.Create(ctx, "/api/v1/namespaces", map[string]any{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata":   meta,
	})
	return err
}

// DeleteNamespace initiates deletion of a Namespace (ignoring 404 NotFound).
func (c *K8sClient) DeleteNamespace(ctx context.Context, name string) error {
	_, err := c.Delete(ctx, "/api/v1/namespaces/"+url.PathEscape(name), nil)
	if IsK8sNotFound(err) {
		return nil
	}
	return err
}

// K8sWatchEvent is one raw NDJSON frame from a Kubernetes watch response.
type K8sWatchEvent struct {
	Type   string         `json:"type"`
	Object map[string]any `json:"object"`
}

// K8sWatchStream reads raw NDJSON frames directly from a Kubernetes watch HTTP stream.
type K8sWatchStream struct {
	body   io.ReadCloser
	reader *bufio.Reader

	mu     sync.Mutex
	closed bool
	err    error
}

// WatchRaw opens a raw NDJSON watch stream against apiPath with watch=true.
func (c *K8sClient) WatchRaw(ctx context.Context, apiPath string, query url.Values) (*K8sWatchStream, int, error) {
	q := url.Values{}
	for k, vs := range query {
		q[k] = append([]string(nil), vs...)
	}
	q.Set("watch", "true")
	req, err := c.newRequest(ctx, http.MethodGet, apiPath, q, "", nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, defaultK8sMaxBodyBytes))
		return nil, resp.StatusCode, decodeK8sError(resp.StatusCode, body)
	}
	return &K8sWatchStream{
		body:   resp.Body,
		reader: bufio.NewReader(resp.Body),
	}, resp.StatusCode, nil
}

// Next reads the next raw NDJSON K8sWatchEvent. Inline ERROR frames terminate the
// stream and record a *K8sError in Err().
func (s *K8sWatchStream) Next() (K8sWatchEvent, bool) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return K8sWatchEvent{}, false
	}
	s.mu.Unlock()

	line, err := readLineBounded(s.reader, defaultK8sMaxWatchLine)
	if err != nil {
		if errors.Is(err, io.EOF) && len(line) == 0 {
			_ = s.Close()
			return K8sWatchEvent{}, false
		}
		s.fail(err)
		return K8sWatchEvent{}, false
	}
	var ev K8sWatchEvent
	if err := json.Unmarshal(line, &ev); err != nil {
		s.fail(fmt.Errorf("k8sdiff: decode watch event: %w", err))
		return K8sWatchEvent{}, false
	}
	if ev.Type == "ERROR" {
		rawObj, _ := json.Marshal(ev.Object)
		code := int(K8sInt64(ev.Object, "code"))
		if code == 0 {
			code = http.StatusInternalServerError
		}
		s.fail(decodeK8sError(code, rawObj))
		return K8sWatchEvent{}, false
	}
	return ev, true
}

// Err returns any terminal error encountered while reading the watch stream.
func (s *K8sWatchStream) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Close closes the underlying HTTP stream body.
func (s *K8sWatchStream) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	return s.body.Close()
}

func (s *K8sWatchStream) fail(err error) {
	s.mu.Lock()
	if s.err == nil {
		s.err = err
	}
	already := s.closed
	s.closed = true
	s.mu.Unlock()
	if !already {
		_ = s.body.Close()
	}
}

func readLineBounded(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var line []byte
	for {
		frag, err := r.ReadSlice('\n')
		line = append(line, frag...)
		if len(line) > maxBytes {
			return nil, fmt.Errorf("k8sdiff: watch event line exceeds %d bytes", maxBytes)
		}
		if err == nil {
			return bytes.TrimRight(line, "\r\n"), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(line) == 0 {
				return nil, io.EOF
			}
			return bytes.TrimRight(line, "\r\n"), nil
		}
		return nil, err
	}
}

// IsInitialEventsEnd reports whether ev is a WatchList initial-events-end bookmark.
func IsInitialEventsEnd(ev K8sWatchEvent) bool {
	if ev.Type != "BOOKMARK" {
		return false
	}
	ann := K8sMetaMap(ev.Object, "annotations")
	return ann["k8s.io/initial-events-end"] == "true"
}

// ExecInPod runs cmd inside namespace/pod using kubectl exec.
func (c *K8sClient) ExecInPod(ctx context.Context, namespace, pod, container string, command ...string) (string, error) {
	args := make([]string, 0, len(command)+8)
	if c.kubeconfigPath != "" {
		args = append(args, "--kubeconfig", c.kubeconfigPath)
	}
	args = append(args, "exec", "-n", namespace, pod)
	if container != "" {
		args = append(args, "-c", container)
	}
	args = append(args, "--")
	args = append(args, command...)
	cmd := exec.CommandContext(ctx, "kubectl", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("k8sdiff: kubectl exec %s/%s failed: %w: %s", namespace, pod, err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// K8sPodStatusSummary formats a compact diagnostic summary of a Pod's phase,
// podIP, and container waiting/terminated states for timeout failure messages.
func K8sPodStatusSummary(obj map[string]any) string {
	if obj == nil {
		return "status=<unavailable>"
	}
	phase := K8sNestedString(obj, "status", "phase")
	ip := K8sNestedString(obj, "status", "podIP")
	ready := K8sConditionStatus(obj, "Ready")
	var parts []string
	parts = append(parts, fmt.Sprintf("phase=%q", phase), fmt.Sprintf("podIP=%q", ip), fmt.Sprintf("Ready=%q", ready))
	if cs, ok := K8sNested(obj, "status", "containerStatuses"); ok {
		if list, ok := cs.([]any); ok {
			for _, item := range list {
				c, _ := item.(map[string]any)
				name := K8sNestedString(c, "name")
				if wReason := K8sNestedString(c, "state", "waiting", "reason"); wReason != "" {
					wMsg := K8sNestedString(c, "state", "waiting", "message")
					parts = append(parts, fmt.Sprintf("container[%s]=waiting(%s: %s)", name, wReason, wMsg))
				} else if tReason := K8sNestedString(c, "state", "terminated", "reason"); tReason != "" {
					code := K8sInt64(c, "state", "terminated", "exitCode")
					parts = append(parts, fmt.Sprintf("container[%s]=terminated(%s, exit=%d)", name, tReason, code))
				}
			}
		}
	}
	return strings.Join(parts, " ")
}

// WaitPodReadyWithIP waits until pod has Ready=True and a non-empty status.podIP.
func (c *K8sClient) WaitPodReadyWithIP(ctx context.Context, namespace, pod string, timeout time.Duration) (string, error) {
	var podIP string
	var lastObj map[string]any
	apiPath := "/api/v1/namespaces/" + url.PathEscape(namespace) + "/pods/" + url.PathEscape(pod)
	err := Eventually(ctx, c.clock, timeout, defaultK8sPollInterval, func(pctx context.Context) (bool, error) {
		obj, _, err := c.Get(pctx, apiPath)
		if err != nil {
			return false, err
		}
		lastObj = obj
		ip := K8sNestedString(obj, "status", "podIP")
		if ip == "" {
			return false, nil
		}
		if K8sConditionStatus(obj, "Ready") != "True" {
			return false, nil
		}
		podIP = ip
		return true, nil
	})
	if err != nil {
		return "", fmt.Errorf("k8sdiff: wait pod %s/%s ready with IP (%s): %w", namespace, pod, K8sPodStatusSummary(lastObj), err)
	}
	return podIP, nil
}

// ProbeTCPFromPod tests whether a short TCP connection from namespace/pod to targetIP:port succeeds.
// Probe execution and infrastructure failures return (false, err) rather than (false, nil).
func (c *K8sClient) ProbeTCPFromPod(ctx context.Context, namespace, pod, targetIP string, port int) (bool, error) {
	pctx, cancel := sim.WithTimeout(ctx, c.clock, 8*time.Second)
	defer cancel()
	out, err := c.ExecInPod(pctx, namespace, pod, "", "sh", "-c", TCPProbeShellScript(targetIP, port))
	return ClassifyTCPProbeOutput(out, err)
}

// ProbeTCPEchoFromPod opens a TCP connection from namespace/pod to targetIP:port and
// verifies that the peer sends a return payload containing wantSubstr. Probe execution
// and infrastructure failures return (false, err) rather than (false, nil).
func (c *K8sClient) ProbeTCPEchoFromPod(ctx context.Context, namespace, pod, targetIP string, port int, wantSubstr string) (bool, error) {
	pctx, cancel := sim.WithTimeout(ctx, c.clock, 8*time.Second)
	defer cancel()
	out, err := c.ExecInPod(pctx, namespace, pod, "", "sh", "-c", TCPEchoProbeShellScript(targetIP, port))
	return ClassifyTCPEchoProbeOutput(out, wantSubstr, err)
}

// WaitObservedGeneration waits until the object at apiPath reports
// status.observedGeneration == metadata.generation (with generation >= minGen).
func (c *K8sClient) WaitObservedGeneration(ctx context.Context, apiPath string, minGen int64, timeout time.Duration) (map[string]any, error) {
	var lastObj map[string]any
	err := Eventually(ctx, c.clock, timeout, defaultK8sPollInterval, func(pctx context.Context) (bool, error) {
		obj, _, err := c.Get(pctx, apiPath)
		if err != nil {
			return false, err
		}
		lastObj = obj
		return K8sObservedGenerationSynced(obj, minGen), nil
	})
	if err != nil {
		return nil, fmt.Errorf("k8sdiff: wait observedGeneration==generation (>=%d) on %s (gen=%d obsGen=%d): %w",
			minGen, apiPath, K8sMetaInt64(lastObj, "generation"), K8sInt64(lastObj, "status", "observedGeneration"), err)
	}
	return lastObj, nil
}

// WaitDaemonSetReady waits until DaemonSet namespace/name reports at least one
// scheduled pod and all desired pods ready.
func (c *K8sClient) WaitDaemonSetReady(ctx context.Context, namespace, name string, timeout time.Duration) error {
	var lastDesired, lastReady int64
	apiPath := "/apis/apps/v1/namespaces/" + url.PathEscape(namespace) + "/daemonsets/" + url.PathEscape(name)
	err := Eventually(ctx, c.clock, timeout, defaultK8sPollInterval, func(pctx context.Context) (bool, error) {
		obj, _, err := c.Get(pctx, apiPath)
		if err != nil {
			return false, err
		}
		lastDesired = K8sInt64(obj, "status", "desiredNumberScheduled")
		lastReady = K8sInt64(obj, "status", "numberReady")
		return lastDesired > 0 && lastReady >= lastDesired, nil
	})
	if err != nil {
		return fmt.Errorf("k8sdiff: wait daemonset %s/%s ready (ready=%d desired=%d): %w", namespace, name, lastReady, lastDesired, err)
	}
	return nil
}

// WaitNetworkPolicyReady runs a positive-control barrier verifying that an
// expected-allowed TCP path succeeds before evaluating denied flows.
func (c *K8sClient) WaitNetworkPolicyReady(ctx context.Context, namespace, probePod, targetIP string, port int, timeout time.Duration) error {
	return Eventually(ctx, c.clock, timeout, 300*time.Millisecond, func(pctx context.Context) (bool, error) {
		return c.ProbeTCPFromPod(pctx, namespace, probePod, targetIP, port)
	})
}

// WaitNetworkPolicyDenied runs a negative-control barrier verifying that a
// target Pod's own NetworkPolicy is actively enforced (returns (false, nil)
// without probe infrastructure errors) before evaluating denied matrix cells.
func (c *K8sClient) WaitNetworkPolicyDenied(ctx context.Context, namespace, probePod, targetIP string, port int, timeout time.Duration) error {
	return Eventually(ctx, c.clock, timeout, 300*time.Millisecond, func(pctx context.Context) (bool, error) {
		allowed, err := c.ProbeTCPFromPod(pctx, namespace, probePod, targetIP, port)
		if err != nil {
			return false, err
		}
		return !allowed, nil
	})
}

// AssertNetworkPolicyDeniedConsistently verifies that a denied TCP path stays
// denied across at least a 2-second stability window and at least 3 sequential
// probes, failing immediately on any allow slip-through or probe infra error.
func (c *K8sClient) AssertNetworkPolicyDeniedConsistently(ctx context.Context, namespace, probePod, targetIP string, port int) error {
	return ConsistentlyAtLeast(ctx, c.clock, 2*time.Second, 200*time.Millisecond, 3, func(pctx context.Context) (bool, error) {
		allowed, err := c.ProbeTCPFromPod(pctx, namespace, probePod, targetIP, port)
		if err != nil {
			return false, err
		}
		return !allowed, nil
	})
}

// KWOKNodeNotReadyLabel selects a KWOK fake node for the upstream node-not-ready
// chaos Stage (ADR 0060).
const KWOKNodeNotReadyLabel = "node-not-ready.stage.kwok.x-k8s.io"

// CreateKWOKNode registers a fake KWOK node with the standard kwok.x-k8s.io/node=fake
// annotation and taint, leaving Ready/allocatable/phase initialization to KWOK's
// node-initialize Stage (ADR 0060).
func (c *K8sClient) CreateKWOKNode(ctx context.Context, name string) error {
	_, _, err := c.Create(ctx, "/api/v1/nodes", map[string]any{
		"apiVersion": "v1",
		"kind":       "Node",
		"metadata": map[string]any{
			"name": name,
			"annotations": map[string]string{
				"kwok.x-k8s.io/node":           "fake",
				"node.alpha.kubernetes.io/ttl": "0",
			},
			"labels": map[string]string{
				"beta.kubernetes.io/arch": "amd64",
				"beta.kubernetes.io/os":   "linux",
				"kubernetes.io/arch":      "amd64",
				"kubernetes.io/hostname":  name,
				"kubernetes.io/os":        "linux",
				"type":                    "kwok",
			},
		},
		"spec": map[string]any{
			"taints": []map[string]any{
				{
					"effect": "NoSchedule",
					"key":    "kwok.x-k8s.io/node",
					"value":  "fake",
				},
			},
		},
	})
	return err
}

// K8sConditionStatusAndReason returns the status and reason of condition condType.
func K8sConditionStatusAndReason(obj map[string]any, condType string) (string, string) {
	v, ok := K8sNested(obj, "status", "conditions")
	if !ok {
		return "", ""
	}
	list, ok := v.([]any)
	if !ok {
		return "", ""
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if s, _ := m["type"].(string); s == condType {
			st, _ := m["status"].(string)
			rs, _ := m["reason"].(string)
			return st, rs
		}
	}
	return "", ""
}

// K8sNodeHasTaint reports whether node obj carries a taint with key and effect.
func K8sNodeHasTaint(obj map[string]any, key, effect string) bool {
	v, ok := K8sNested(obj, "spec", "taints")
	if !ok {
		return false
	}
	list, ok := v.([]any)
	if !ok {
		return false
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		k, _ := m["key"].(string)
		eff, _ := m["effect"].(string)
		if k == key && (effect == "" || eff == effect) {
			return true
		}
	}
	return false
}

// K8sNodeStatusSummary formats a node's phase, conditions, and taints for failure diagnostics.
func K8sNodeStatusSummary(obj map[string]any) string {
	if obj == nil {
		return "node=<unavailable>"
	}
	phase := K8sNestedString(obj, "status", "phase")
	var conds []string
	if v, ok := K8sNested(obj, "status", "conditions"); ok {
		if list, ok := v.([]any); ok {
			for _, item := range list {
				m, _ := item.(map[string]any)
				typ, _ := m["type"].(string)
				st, _ := m["status"].(string)
				rs, _ := m["reason"].(string)
				conds = append(conds, fmt.Sprintf("%s=%s(%s)", typ, st, rs))
			}
		}
	}
	var taints []string
	if v, ok := K8sNested(obj, "spec", "taints"); ok {
		if list, ok := v.([]any); ok {
			for _, item := range list {
				m, _ := item.(map[string]any)
				k, _ := m["key"].(string)
				eff, _ := m["effect"].(string)
				taints = append(taints, fmt.Sprintf("%s:%s", k, eff))
			}
		}
	}
	return fmt.Sprintf("phase=%q conditions=[%s] taints=[%s]", phase, strings.Join(conds, ","), strings.Join(taints, ","))
}

// K8sPodDisruptionTargetSummary formats a Pod's nodeName, phase, deletionTimestamp,
// and DisruptionTarget condition for S31/S32 failure diagnostics.
func K8sPodDisruptionTargetSummary(obj map[string]any) string {
	if obj == nil {
		return "pod=<unavailable>"
	}
	dtStatus, dtReason := K8sConditionStatusAndReason(obj, "DisruptionTarget")
	return fmt.Sprintf("pod=%s uid=%s node=%q phase=%q del=%q DisruptionTarget=%s(%s)",
		K8sMetaString(obj, "name"),
		K8sMetaString(obj, "uid"),
		K8sNestedString(obj, "spec", "nodeName"),
		K8sNestedString(obj, "status", "phase"),
		K8sMetaString(obj, "deletionTimestamp"),
		dtStatus, dtReason,
	)
}

// WaitKWOKNodeReady waits until KWOK's node-initialize Stage marks the fake node
// Running + Ready=True and kube-controller-manager removes the admission not-ready taint.
func (c *K8sClient) WaitKWOKNodeReady(ctx context.Context, name string, timeout time.Duration) error {
	var lastObj map[string]any
	apiPath := "/api/v1/nodes/" + url.PathEscape(name)
	err := Eventually(ctx, c.clock, timeout, defaultK8sPollInterval, func(pctx context.Context) (bool, error) {
		obj, _, err := c.Get(pctx, apiPath)
		if err != nil {
			return false, err
		}
		lastObj = obj
		if K8sNestedString(obj, "status", "phase") != "Running" {
			return false, nil
		}
		ready, _ := K8sConditionStatusAndReason(obj, "Ready")
		if ready != "True" {
			return false, nil
		}
		if K8sNodeHasTaint(obj, "node.kubernetes.io/not-ready", "") {
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("k8sdiff: wait KWOK node %s ready (%s): %w", name, K8sNodeStatusSummary(lastObj), err)
	}
	return nil
}

// MarkKWOKNodeNotReady applies the upstream KWOK node-not-ready chaos label so KWOK
// holds Ready=False (reason nodeFailed) and kube-controller-manager attaches taints.
func (c *K8sClient) MarkKWOKNodeNotReady(ctx context.Context, name string) error {
	_, _, err := c.Patch(ctx, "/api/v1/nodes/"+url.PathEscape(name), nil, ContentTypeMergePatch, map[string]any{
		"metadata": map[string]any{
			"labels": map[string]any{
				KWOKNodeNotReadyLabel: "true",
			},
		},
	})
	return err
}

// ClearKWOKNodeNotReady removes the KWOK node-not-ready chaos label prior to node deletion.
func (c *K8sClient) ClearKWOKNodeNotReady(ctx context.Context, name string) error {
	_, _, err := c.Patch(ctx, "/api/v1/nodes/"+url.PathEscape(name), nil, ContentTypeMergePatch, map[string]any{
		"metadata": map[string]any{
			"labels": map[string]any{
				KWOKNodeNotReadyLabel: nil,
			},
		},
	})
	if IsK8sNotFound(err) {
		return nil
	}
	return err
}

// WaitKWOKNodeFailedWithNoSchedule waits until KWOK holds Ready=False (reason nodeFailed)
// and kube-controller-manager attaches node.kubernetes.io/not-ready:NoSchedule (ADR 0060).
func (c *K8sClient) WaitKWOKNodeFailedWithNoSchedule(ctx context.Context, name string, timeout time.Duration) error {
	var lastObj map[string]any
	apiPath := "/api/v1/nodes/" + url.PathEscape(name)
	err := Eventually(ctx, c.clock, timeout, defaultK8sPollInterval, func(pctx context.Context) (bool, error) {
		obj, _, err := c.Get(pctx, apiPath)
		if err != nil {
			return false, err
		}
		lastObj = obj
		ready, reason := K8sConditionStatusAndReason(obj, "Ready")
		if ready != "False" || reason != "nodeFailed" {
			return false, nil
		}
		return K8sNodeHasTaint(obj, "node.kubernetes.io/not-ready", "NoSchedule"), nil
	})
	if err != nil {
		return fmt.Errorf("k8sdiff: wait KWOK node %s failed+NoSchedule (%s): %w", name, K8sNodeStatusSummary(lastObj), err)
	}
	return nil
}

// DeleteNode deletes a cluster-scoped Node object, ignoring 404 NotFound.
func (c *K8sClient) DeleteNode(ctx context.Context, name string) error {
	_, err := c.Delete(ctx, "/api/v1/nodes/"+url.PathEscape(name), nil)
	if IsK8sNotFound(err) {
		return nil
	}
	return err
}

// K8sNested traverses a nested map[string]any structure along path.
func K8sNested(obj map[string]any, path ...string) (any, bool) {
	var cur any = obj
	for _, seg := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		v, exists := m[seg]
		if !exists {
			return nil, false
		}
		cur = v
	}
	return cur, true
}

// K8sNestedString returns a nested string field or "".
func K8sNestedString(obj map[string]any, path ...string) string {
	v, ok := K8sNested(obj, path...)
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}

// K8sInt64 extracts an integer JSON field (decoded as float64 or json.Number) or 0.
func K8sInt64(obj map[string]any, path ...string) int64 {
	v, ok := K8sNested(obj, path...)
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case string:
		parsed, _ := strconv.ParseInt(n, 10, 64)
		return parsed
	default:
		return 0
	}
}

// K8sMetaString returns metadata.<field> as a string.
func K8sMetaString(obj map[string]any, field string) string {
	return K8sNestedString(obj, "metadata", field)
}

// K8sMetaInt64 returns metadata.<field> as an int64.
func K8sMetaInt64(obj map[string]any, field string) int64 {
	return K8sInt64(obj, "metadata", field)
}

// K8sObservedGenerationSynced reports whether metadata.generation is positive
// (and at least minGen) and status.observedGeneration equals metadata.generation.
func K8sObservedGenerationSynced(obj map[string]any, minGen int64) bool {
	gen := K8sMetaInt64(obj, "generation")
	if gen <= 0 || gen < minGen {
		return false
	}
	return K8sInt64(obj, "status", "observedGeneration") == gen
}

// K8sMetaMap returns metadata.<field> as a string map.
func K8sMetaMap(obj map[string]any, field string) map[string]string {
	v, ok := K8sNested(obj, "metadata", field)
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

// K8sConditionStatus returns the status string ("True", "False", "Unknown") of condition condType.
func K8sConditionStatus(obj map[string]any, condType string) string {
	v, ok := K8sNested(obj, "status", "conditions")
	if !ok {
		return ""
	}
	list, ok := v.([]any)
	if !ok {
		return ""
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := m["type"].(string); t == condType {
			s, _ := m["status"].(string)
			return s
		}
	}
	return ""
}

// K8sConditionTimestamp returns the lastTransitionTime string of condition condType.
func K8sConditionTimestamp(obj map[string]any, condType string) string {
	v, ok := K8sNested(obj, "status", "conditions")
	if !ok {
		return ""
	}
	list, ok := v.([]any)
	if !ok {
		return ""
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := m["type"].(string); t == condType {
			s, _ := m["lastTransitionTime"].(string)
			return s
		}
	}
	return ""
}

// K8sNewestManagedFieldsTime returns the newest RFC3339 timestamp across
// metadata.managedFields[].time, parsed with time.RFC3339.
func K8sNewestManagedFieldsTime(obj map[string]any) (time.Time, error) {
	v, ok := K8sNested(obj, "metadata", "managedFields")
	if !ok {
		return time.Time{}, errors.New("k8sdiff: missing metadata.managedFields")
	}
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return time.Time{}, errors.New("k8sdiff: empty or non-array metadata.managedFields")
	}
	var newest time.Time
	found := false
	for i, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return time.Time{}, fmt.Errorf("k8sdiff: metadata.managedFields[%d] is not an object", i)
		}
		raw, exists := m["time"]
		if !exists || raw == nil {
			continue
		}
		s, ok := raw.(string)
		if !ok || s == "" {
			return time.Time{}, fmt.Errorf("k8sdiff: metadata.managedFields[%d].time is not a non-empty string", i)
		}
		ts, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return time.Time{}, fmt.Errorf("k8sdiff: parse metadata.managedFields[%d].time %q: %w", i, s, err)
		}
		if !found || ts.After(newest) {
			newest = ts
			found = true
		}
	}
	if !found {
		return time.Time{}, errors.New("k8sdiff: no metadata.managedFields[].time present")
	}
	return newest, nil
}

func K8sPodFirstContainerStatus(obj map[string]any) (map[string]any, bool) {
	cs, ok := K8sNested(obj, "status", "containerStatuses")
	if !ok {
		return nil, false
	}
	list, ok := cs.([]any)
	if !ok || len(list) == 0 {
		return nil, false
	}
	c0, ok := list[0].(map[string]any)
	return c0, ok
}
