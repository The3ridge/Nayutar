package wire

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
)

const (
	// DefaultMaxBodyBytes is the default HTTP request body limit (1 MiB).
	DefaultMaxBodyBytes int64 = 1 << 20
	// DefaultMaxListLimit is the default page cap applied to list requests.
	DefaultMaxListLimit = 1000
)

type LeaderTermSource interface {
	CurrentTerm(ctx context.Context, principal identity.Principal) (leader.Role, int64, error)
}

type LeaderTermSourceFunc func(ctx context.Context, principal identity.Principal) (leader.Role, int64, error)

func (f LeaderTermSourceFunc) CurrentTerm(ctx context.Context, principal identity.Principal) (leader.Role, int64, error) {
	return f(ctx, principal)
}

// Config configures a wire Handler.
type Config struct {
	Registry         *tenant.Registry
	Caches           *watchcache.Manager
	TrustDomain      identity.TrustDomain
	Schemas          resource.Schemas
	Authorizer       refs.Authorizer
	ScopeResolver    resource.ScopeResolver
	Authenticate     func(*http.Request) (identity.Principal, error)
	DefaultPrincipal identity.Principal
	LeaderTermSource LeaderTermSource
	Root             tenant.Store
	Now              func() time.Time
	Rand             io.Reader
	MaxBodyBytes     int64
	MaxListLimit     int
}

// Handler serves the Nayutar HTTP/2 LKAL-JSON wire API.
type Handler struct {
	registry         *tenant.Registry
	caches           *watchcache.Manager
	trustDomain      identity.TrustDomain
	schemas          resource.Schemas
	authorizer       refs.Authorizer
	scopeResolver    resource.ScopeResolver
	authenticate     func(*http.Request) (identity.Principal, error)
	defaultPrincipal identity.Principal
	leaderTermSource LeaderTermSource
	root             tenant.Store
	now              func() time.Time
	rand             io.Reader
	maxBodyBytes     int64
	maxListLimit     int
}

// New constructs a Handler from cfg.
func New(cfg Config) (*Handler, error) {
	if cfg.Registry != nil && cfg.Root != nil {
		return nil, errors.New("wire: set Registry or Root, not both")
	}
	if cfg.Registry == nil && cfg.Root == nil {
		return nil, errors.New("wire: nil tenant registry")
	}
	if cfg.Caches == nil {
		return nil, errors.New("wire: nil watchcache manager")
	}
	if cfg.LeaderTermSource != nil && cfg.Root == nil {
		return nil, errors.New("wire: LeaderTermSource requires Root")
	}
	registry := cfg.Registry
	if cfg.Root != nil {
		registry = tenant.NewRegistry(cfg.Root)
	}
	if cfg.MaxBodyBytes < 0 {
		return nil, errors.New("wire: negative MaxBodyBytes")
	}
	if cfg.MaxListLimit < 0 {
		return nil, errors.New("wire: negative MaxListLimit")
	}
	clonedSchemas := maps.Clone(cfg.Schemas)
	for qkind, ks := range clonedSchemas {
		if _, _, err := keyspace.ParseQualifiedKind(qkind); err != nil {
			return nil, fmt.Errorf("wire: invalid schema kind %q: %w", qkind, err)
		}
		if ks == nil {
			return nil, fmt.Errorf("wire: nil schema for kind %q", qkind)
		}
	}
	maxBody := cfg.MaxBodyBytes
	if maxBody == 0 {
		maxBody = DefaultMaxBodyBytes
	}
	maxList := cfg.MaxListLimit
	if maxList == 0 {
		maxList = DefaultMaxListLimit
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = sim.RealClock().Now
	}
	randReader := cfg.Rand
	if randReader == nil {
		randReader = sim.RandReader(sim.CryptoRand())
	}
	return &Handler{
		registry:         registry,
		caches:           cfg.Caches,
		trustDomain:      cfg.TrustDomain,
		schemas:          clonedSchemas,
		authorizer:       cfg.Authorizer,
		scopeResolver:    cfg.ScopeResolver,
		authenticate:     cfg.Authenticate,
		defaultPrincipal: cfg.DefaultPrincipal,
		leaderTermSource: cfg.LeaderTermSource,
		root:             cfg.Root,
		now:              nowFn,
		rand:             randReader,
		maxBodyBytes:     maxBody,
		maxListLimit:     maxList,
	}, nil
}

type routeKind uint8

const (
	routeCollection routeKind = iota + 1
	routeObject
	routeStatus
	routeApply
	routeApplyExact
	routePrune
	routeExplain
	routeAdopt
	routeRelease
)

type parsedRoute struct {
	kind   routeKind
	tenant string
	group  string
	res    string
	name   string
}

func (p parsedRoute) object() keyspace.Object {
	return keyspace.Object{Group: p.group, Kind: p.res, Name: p.name}
}

func parseRoute(escapedPath string) (parsedRoute, bool) {
	if !strings.HasPrefix(escapedPath, "/t/") {
		return parsedRoute{}, false
	}
	parts := strings.Split(escapedPath[1:], "/")
	if len(parts) < 5 || parts[0] != "t" || parts[2] != "o" {
		return parsedRoute{}, false
	}
	switch len(parts) {
	case 5:
		return parsedRoute{kind: routeCollection, tenant: parts[1], group: parts[3], res: parts[4]}, true
	case 6:
		return parsedRoute{kind: routeObject, tenant: parts[1], group: parts[3], res: parts[4], name: parts[5]}, true
	case 7:
		var rk routeKind
		switch parts[6] {
		case "status":
			rk = routeStatus
		case "apply":
			rk = routeApply
		case "apply-exact":
			rk = routeApplyExact
		case "prune":
			rk = routePrune
		case "explain":
			rk = routeExplain
		case "adopt":
			rk = routeAdopt
		case "release":
			rk = routeRelease
		default:
			return parsedRoute{}, false
		}
		return parsedRoute{kind: rk, tenant: parts[1], group: parts[3], res: parts[4], name: parts[5]}, true
	default:
		return parsedRoute{}, false
	}
}

func allowHeader(rk routeKind) string {
	switch rk {
	case routeCollection:
		return "GET, POST"
	case routeObject:
		return "GET, PUT, PATCH, DELETE"
	case routeStatus:
		return "PUT, PATCH"
	case routeApply, routeApplyExact:
		return "PUT"
	case routePrune, routeAdopt, routeRelease:
		return "POST"
	case routeExplain:
		return "GET"
	default:
		return ""
	}
}

func methodAllowed(rk routeKind, method string) bool {
	switch rk {
	case routeCollection:
		return method == http.MethodGet || method == http.MethodPost
	case routeObject:
		return method == http.MethodGet || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
	case routeStatus:
		return method == http.MethodPut || method == http.MethodPatch
	case routeApply, routeApplyExact:
		return method == http.MethodPut
	case routePrune, routeAdopt, routeRelease:
		return method == http.MethodPost
	case routeExplain:
		return method == http.MethodGet
	default:
		return false
	}
}

// ServeHTTP dispatches an HTTP request against the Nayutar LKAL-JSON wire API.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w.Header())

	route, ok := parseRoute(r.URL.EscapedPath())
	if !ok {
		if r.Method == http.MethodTrace {
			h.writeError(w, &Error{
				Kind:    KindMethodNotAllowed,
				Status:  http.StatusMethodNotAllowed,
				Message: "method not allowed",
			})
			return
		}
		h.writeError(w, &Error{
			Kind:    KindNotFound,
			Status:  http.StatusNotFound,
			Message: "route not found",
		})
		return
	}

	if route.kind == routeObject || route.kind == routeStatus {
		w.Header().Set("Accept-Patch", MediaTypePatch)
	}

	if !methodAllowed(route.kind, r.Method) {
		w.Header().Set("Allow", allowHeader(route.kind))
		h.writeError(w, &Error{
			Kind:    KindMethodNotAllowed,
			Status:  http.StatusMethodNotAllowed,
			Message: "method not allowed",
		})
		return
	}

	if !acceptsMediaType(r.Header.Values("Accept"), MediaTypeResource) {
		h.writeError(w, &Error{
			Kind:    KindNotAcceptable,
			Status:  http.StatusNotAcceptable,
			Message: "requested media type is not supported",
		})
		return
	}

	principal, authErr := h.authenticateRequest(r)
	if authErr != nil {
		h.writeError(w, authErr)
		return
	}

	if err := validateRouteSegments(route); err != nil {
		h.writeError(w, err)
		return
	}

	headerTerm, hasTermHeader, termSyntaxErr := h.parseLeaderTermHeader(r)
	if termSyntaxErr != nil {
		h.writeError(w, termSyntaxErr)
		return
	}

	if err := h.authorizePrincipal(principal, route.tenant); err != nil {
		h.writeError(w, err)
		return
	}

	fence, termErr := h.checkLeaderTerm(r, principal, headerTerm, hasTermHeader)
	if termErr != nil {
		h.writeError(w, termErr)
		return
	}
	if fence.role != "" {
		r = r.WithContext(context.WithValue(r.Context(), termFenceKey{}, fence))
	}

	query, err := parseStrictQuery(r.URL.RawQuery)
	if err != nil {
		h.writeError(w, err)
		return
	}

	switch route.kind {
	case routeCollection:
		switch r.Method {
		case http.MethodPost:
			h.handleCreate(w, r, route, query, principal)
		case http.MethodGet:
			if _, hasWatch := query["watch"]; hasWatch {
				h.handleWatch(w, r, route, query)
			} else {
				h.handleList(w, r, route, query)
			}
		}
	case routeObject:
		switch r.Method {
		case http.MethodGet:
			h.handleGet(w, r, route, query)
		case http.MethodPut:
			h.handleUpdate(w, r, route, query, principal)
		case http.MethodPatch:
			h.handlePatch(w, r, route, query, principal)
		case http.MethodDelete:
			h.handleDelete(w, r, route, query)
		}
	case routeStatus:
		switch r.Method {
		case http.MethodPut:
			h.handleUpdateStatus(w, r, route, query)
		case http.MethodPatch:
			h.handlePatchStatus(w, r, route, query)
		}
	case routeApply:
		h.handleApplyOrPrune(w, r, route, query, principal, ownership.ModeApply)
	case routeApplyExact:
		h.handleApplyOrPrune(w, r, route, query, principal, ownership.ModeApplyExact)
	case routePrune:
		h.handleApplyOrPrune(w, r, route, query, principal, ownership.ModePrune)
	case routeExplain:
		h.handleExplain(w, r, route, query)
	case routeAdopt:
		h.handleResolve(w, r, route, query, principal, true)
	case routeRelease:
		h.handleResolve(w, r, route, query, principal, false)
	}
}

func (h *Handler) authenticateRequest(r *http.Request) (identity.Principal, *Error) {
	if h.authenticate == nil {
		// TODO(security): require client authentication and per-principal rate limiting once authn lands.
		return h.defaultPrincipal, nil
	}
	principal, err := h.authenticate(r)
	if err != nil {
		return identity.Principal{}, &Error{
			Kind:    KindUnauthorized,
			Status:  http.StatusUnauthorized,
			Message: "unauthorized",
		}
	}
	return principal, nil
}

func (h *Handler) authorizePrincipal(principal identity.Principal, routeTenant string) *Error {
	if identity.IsReservedPrincipalType(principal.Type) {
		return &Error{
			Kind:    KindForbidden,
			Status:  http.StatusForbidden,
			Message: "forbidden",
		}
	}
	if principal.Type == identity.PrincipalTypeUnit {
		id, err := identity.FromPrincipal(principal, h.trustDomain)
		if err != nil {
			return &Error{
				Kind:    KindForbidden,
				Status:  http.StatusForbidden,
				Message: "forbidden",
			}
		}
		if err := id.CheckTenant(routeTenant); err != nil {
			return &Error{
				Kind:    KindForbidden,
				Status:  http.StatusForbidden,
				Message: "forbidden",
			}
		}
		return nil
	}
	if _, err := identity.DefaultActorID(principal, h.trustDomain); err != nil {
		return &Error{
			Kind:    KindForbidden,
			Status:  http.StatusForbidden,
			Message: "forbidden",
		}
	}
	return nil
}

func (h *Handler) parseLeaderTermHeader(r *http.Request) (int64, bool, *Error) {
	if h.leaderTermSource == nil {
		return 0, false, nil
	}
	rawVals := r.Header.Values(HeaderLeaderTerm)
	if len(rawVals) == 0 {
		return 0, false, nil
	}
	if r.Method == http.MethodGet {
		return 0, false, &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Path:    HeaderLeaderTerm,
			Message: "Nayutar-Leader-Term header is not allowed on read requests",
		}
	}
	termRev, err := leader.ParseLeaderTermHeader(rawVals)
	if err != nil {
		return 0, false, &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Path:    HeaderLeaderTerm,
			Message: "invalid Nayutar-Leader-Term header",
		}
	}
	return termRev, true, nil
}

func leaderTermPath(role leader.Role) string {
	if role == "" {
		return ""
	}
	if k, err := leader.TermKey(role); err == nil {
		return k
	}
	return ""
}

type termFenceKey struct{}

type termFence struct {
	role leader.Role
	term int64
}

func (h *Handler) checkLeaderTerm(r *http.Request, principal identity.Principal, headerTerm int64, hasHeader bool) (termFence, *Error) {
	if h.leaderTermSource == nil || r.Method == http.MethodGet {
		return termFence{}, nil
	}
	var role leader.Role
	if err := h.checkLeaderTermHeader(r, principal, headerTerm, hasHeader, &role); err != nil {
		return termFence{}, err
	}
	if role == "" {
		return termFence{}, nil
	}
	return termFence{role: role, term: headerTerm}, nil
}

func (h *Handler) checkLeaderTermHeader(r *http.Request, principal identity.Principal, headerTerm int64, hasHeader bool, roleOut *leader.Role) *Error {
	role, currentTerm, err := h.leaderTermSource.CurrentTerm(r.Context(), principal)
	*roleOut = role
	if err != nil {
		if errors.Is(err, leader.ErrStaleTerm) {
			if !hasHeader && role != "" {
				return &Error{
					Kind:    KindBadRequest,
					Status:  http.StatusBadRequest,
					Path:    HeaderLeaderTerm,
					Message: "missing required Nayutar-Leader-Term header",
				}
			}
			return &Error{
				Kind:    KindStaleTerm,
				Status:  http.StatusPreconditionFailed,
				Path:    leaderTermPath(role),
				Message: "leader term is stale",
			}
		}
		return mapBackendError(wrapWireReadErr(err))
	}
	if role == "" {
		if hasHeader {
			return &Error{
				Kind:    KindForbidden,
				Status:  http.StatusForbidden,
				Path:    HeaderLeaderTerm,
				Message: "Nayutar-Leader-Term header is not allowed for this principal",
			}
		}
		return nil
	}
	if !hasHeader {
		return &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Path:    HeaderLeaderTerm,
			Message: "missing required Nayutar-Leader-Term header",
		}
	}
	if currentTerm < 1 || headerTerm != currentTerm {
		return &Error{
			Kind:    KindStaleTerm,
			Status:  http.StatusPreconditionFailed,
			Path:    leaderTermPath(role),
			Message: "leader term is stale",
		}
	}
	return nil
}

func validateRouteSegments(route parsedRoute) *Error {
	if err := keyspace.ValidateTenant(route.tenant); err != nil {
		return &Error{Kind: KindBadRequest, Status: http.StatusBadRequest, Path: "tenant", Message: "invalid tenant segment"}
	}
	if err := keyspace.ValidateGroup(route.group); err != nil {
		return &Error{Kind: KindBadRequest, Status: http.StatusBadRequest, Path: "meta/group", Message: "invalid group segment"}
	}
	if err := keyspace.ValidateKind(route.res); err != nil {
		return &Error{Kind: KindBadRequest, Status: http.StatusBadRequest, Path: "meta/kind", Message: "invalid kind segment"}
	}
	if route.kind != routeCollection {
		if err := keyspace.ValidateName(route.name); err != nil {
			return &Error{Kind: KindBadRequest, Status: http.StatusBadRequest, Path: "meta/name", Message: "invalid name segment"}
		}
	}
	return nil
}

func parseStrictQuery(raw string) (map[string]string, *Error) {
	if raw == "" {
		return nil, nil
	}
	if strings.Contains(raw, ";") {
		return nil, &Error{Kind: KindBadRequest, Status: http.StatusBadRequest, Message: "invalid query syntax"}
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return nil, &Error{Kind: KindBadRequest, Status: http.StatusBadRequest, Message: "invalid query syntax"}
	}
	out := make(map[string]string, len(vals))
	for k, list := range vals {
		if !utf8.ValidString(k) {
			return nil, &Error{
				Kind:    KindBadRequest,
				Status:  http.StatusBadRequest,
				Message: "invalid UTF-8 in query parameter name",
			}
		}
		if len(list) != 1 {
			return nil, &Error{
				Kind:    KindBadRequest,
				Status:  http.StatusBadRequest,
				Path:    k,
				Message: fmt.Sprintf("query parameter %q must not be repeated", k),
			}
		}
		if !utf8.ValidString(list[0]) {
			return nil, &Error{
				Kind:    KindBadRequest,
				Status:  http.StatusBadRequest,
				Path:    k,
				Message: "invalid UTF-8 in query parameter value",
			}
		}
		out[k] = list[0]
	}
	return out, nil
}

func rejectUnknownParams(query map[string]string, allowed ...string) *Error {
	for k := range query {
		known := false
		for _, a := range allowed {
			if k == a {
				known = true
				break
			}
		}
		if !known {
			return &Error{
				Kind:    KindBadRequest,
				Status:  http.StatusBadRequest,
				Path:    k,
				Message: fmt.Sprintf("unknown query parameter %q", k),
			}
		}
	}
	return nil
}

func parseNonNegInt64Param(query map[string]string, name string) (int64, bool, *Error) {
	raw, ok := query[name]
	if !ok {
		return 0, false, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, false, &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Path:    name,
			Message: fmt.Sprintf("query parameter %q must be a non-negative integer", name),
		}
	}
	return n, true, nil
}

func parseBoolParam(query map[string]string, name string) (bool, bool, *Error) {
	raw, ok := query[name]
	if !ok {
		return false, false, nil
	}
	switch raw {
	case "true":
		return true, true, nil
	case "false":
		return false, true, nil
	default:
		return false, false, &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Path:    name,
			Message: fmt.Sprintf("query parameter %q must be true or false", name),
		}
	}
}

func (h *Handler) requireEmptyBody(r *http.Request) *Error {
	if r.ContentLength > 0 {
		return &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Message: "request body is not allowed for this method",
		}
	}
	if r.Body == nil {
		return nil
	}
	var buf [1]byte
	n, err := r.Body.Read(buf[:])
	if n > 0 {
		return &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Message: "request body is not allowed for this method",
		}
	}
	if err != nil && err != io.EOF {
		return &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Message: "failed to read request body",
		}
	}
	return nil
}

func (h *Handler) readBody(w http.ResponseWriter, r *http.Request, wantMediaType string) ([]byte, *Error) {
	if !checkContentType(r.Header.Values("Content-Type"), wantMediaType) {
		return nil, &Error{
			Kind:    KindUnsupportedMediaType,
			Status:  http.StatusUnsupportedMediaType,
			Message: fmt.Sprintf("content-type must be %s", wantMediaType),
		}
	}
	if r.Body == nil {
		return nil, &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Message: "empty request body",
		}
	}
	limited := http.MaxBytesReader(w, r.Body, h.maxBodyBytes)
	body, err := io.ReadAll(limited)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, &Error{
				Kind:    KindTooLarge,
				Status:  http.StatusRequestEntityTooLarge,
				Message: "request body exceeds maximum allowed size",
			}
		}
		return nil, &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Message: "failed to read request body",
		}
	}
	return body, nil
}

func (h *Handler) hasKind(group, kind string) bool {
	qkind, err := keyspace.QualifiedKind(group, kind)
	if err != nil {
		return false
	}
	return h.schemas[qkind] != nil
}

func wrapWireReadErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, leader.ErrStaleTerm) ||
		errors.Is(err, watchcache.ErrTooOld) ||
		errors.Is(err, watchcache.ErrNotReady) ||
		errors.Is(err, watchcache.ErrClosed) ||
		errors.Is(err, store.ErrCompacted) ||
		errors.Is(err, store.ErrFutureRev) ||
		errors.Is(err, store.ErrNotFound) ||
		errors.Is(err, store.ErrInvalidArgument) ||
		errors.Is(err, tenant.ErrNotRegistered) ||
		errors.Is(err, tenant.ErrTerminating) ||
		errors.Is(err, tenant.ErrFenced) ||
		errors.Is(err, tenant.ErrInvalidName) ||
		errors.Is(err, tenant.ErrCorruptRecord) ||
		errors.Is(err, resource.ErrCorrupt) ||
		errors.Is(err, resource.ErrNotFound) {
		return err
	}
	return fmt.Errorf("%w: %w", resource.ErrReadFailed, err)
}

func wrapWriteTenantReadErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, tenant.ErrNotRegistered) ||
		errors.Is(err, tenant.ErrTerminating) ||
		errors.Is(err, tenant.ErrInvalidName) ||
		errors.Is(err, tenant.ErrCorruptRecord) {
		return err
	}
	return fmt.Errorf("%w: %w", resource.ErrReadFailed, err)
}

func (h *Handler) openReadCache(ctx context.Context, route parsedRoute) (*watchcache.Cache, *Error) {
	if !h.hasKind(route.group, route.res) {
		return nil, &Error{
			Kind:    KindNotFound,
			Status:  http.StatusNotFound,
			Path:    "meta/kind",
			Message: "unknown resource kind",
		}
	}
	rec, err := h.registry.Get(ctx, route.tenant)
	if err != nil {
		return nil, mapBackendError(wrapWireReadErr(err))
	}
	if rec.State != tenant.StateActive {
		return nil, &Error{
			Kind:    KindConflict,
			Status:  http.StatusConflict,
			Message: "tenant is terminating",
		}
	}
	cache, err := h.caches.Objects(route.tenant, route.group, route.res)
	if err != nil {
		return nil, mapBackendError(err)
	}
	return cache, nil
}

func (h *Handler) openWriteObjects(ctx context.Context, tenantName string) (*resource.Objects, func(error) error, *Error) {
	registry := h.registry
	settle := func(err error) error { return err }
	if fence, ok := ctx.Value(termFenceKey{}).(termFence); ok {
		fenced, err := leader.Fence(ctx, h.root, fence.role, fence.term)
		if err != nil {
			return nil, nil, mapBackendError(err)
		}
		registry = tenant.NewRegistry(fenced)
		settle = func(err error) error { return fenced.Settle(ctx, err) }
	}
	view, err := registry.View(ctx, tenantName)
	if err != nil {
		return nil, nil, mapBackendError(settle(wrapWriteTenantReadErr(err)))
	}
	return resource.NewObjects(view, resource.Config{
		Now:           h.now,
		Rand:          h.rand,
		Tenant:        tenantName,
		TrustDomain:   h.trustDomain,
		Schemas:       h.schemas,
		Authorizer:    h.authorizer,
		ScopeResolver: h.scopeResolver,
	}), settle, nil
}

func decodeJSONError(err error) *Error {
	var el *lkal.ErrorList
	if errors.As(err, &el) && len(el.Errors) > 0 {
		first := el.Errors[0]
		msg := first.Code + " " + first.Msg
		if first.Hint != "" {
			msg += ": " + first.Hint
		}
		return &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Path:    first.Path,
			Message: msg,
		}
	}
	return &Error{
		Kind:    KindBadRequest,
		Status:  http.StatusBadRequest,
		Message: "invalid LKAL-JSON body",
	}
}

func patchSchemaError(err error) *Error {
	var el *lkal.ErrorList
	if errors.As(err, &el) && len(el.Errors) > 0 {
		first := el.Errors[0]
		msg := first.Code + " " + first.Msg
		if first.Hint != "" {
			msg += ": " + first.Hint
		}
		return &Error{
			Kind:    KindUnprocessable,
			Status:  http.StatusUnprocessableEntity,
			Path:    first.Path,
			Message: msg,
		}
	}
	return &Error{
		Kind:    KindUnprocessable,
		Status:  http.StatusUnprocessableEntity,
		Message: "malformed patch",
	}
}

func (h *Handler) handleCreate(w http.ResponseWriter, r *http.Request, route parsedRoute, query map[string]string, principal identity.Principal) {
	if err := rejectUnknownParams(query); err != nil {
		h.writeError(w, err)
		return
	}
	body, werr := h.readBody(w, r, MediaTypeResource)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	cand, err := resource.Decode(body)
	if err != nil {
		h.writeError(w, decodeJSONError(err))
		return
	}
	obj, err := envelope.Object(cand)
	if err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	if obj.Group != route.group || obj.Kind != route.res {
		h.writeError(w, &Error{
			Kind:    KindForbidden,
			Status:  http.StatusForbidden,
			Path:    "meta",
			Message: "candidate group and kind must match request path",
		})
		return
	}
	if !h.hasKind(route.group, route.res) {
		h.writeError(w, &Error{
			Kind:    KindUnprocessable,
			Status:  http.StatusUnprocessableEntity,
			Path:    "meta/kind",
			Message: "unknown resource kind",
		})
		return
	}
	objects, settle, werr := h.openWriteObjects(r.Context(), route.tenant)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	created, err := objects.Create(r.Context(), principal, cand)
	if err = settle(err); err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	encoded, err := resource.Encode(created)
	if err != nil {
		h.writeError(w, internalWireError())
		return
	}
	h.writeJSON(w, http.StatusCreated, encoded)
}

func (h *Handler) handleGet(w http.ResponseWriter, r *http.Request, route parsedRoute, query map[string]string) {
	if err := h.requireEmptyBody(r); err != nil {
		h.writeError(w, err)
		return
	}
	if err := rejectUnknownParams(query, "atRev"); err != nil {
		h.writeError(w, err)
		return
	}
	atRev, _, werr := parseNonNegInt64Param(query, "atRev")
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	cache, werr := h.openReadCache(r.Context(), route)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	obj := route.object()
	key, err := (keyspace.Key{
		Family: keyspace.FamilyObject,
		Tenant: route.tenant,
		Object: obj,
	}).Rel()
	if err != nil {
		h.writeError(w, &Error{Kind: KindBadRequest, Status: http.StatusBadRequest, Message: "invalid object key"})
		return
	}
	kv, _, err := cache.Get(r.Context(), key, store.Rev(atRev))
	if err != nil {
		h.writeError(w, mapBackendError(wrapWireReadErr(err)))
		return
	}
	doc, err := resource.DecodeObject(obj, kv.Value, kv.ModRev)
	if err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	encoded, err := resource.Encode(doc)
	if err != nil {
		h.writeError(w, internalWireError())
		return
	}
	h.writeJSON(w, http.StatusOK, encoded)
}

func (h *Handler) handleList(w http.ResponseWriter, r *http.Request, route parsedRoute, query map[string]string) {
	if err := h.requireEmptyBody(r); err != nil {
		h.writeError(w, err)
		return
	}
	if err := rejectUnknownParams(query, "atRev", "limit", "continue"); err != nil {
		h.writeError(w, err)
		return
	}
	atRev, _, werr := parseNonNegInt64Param(query, "atRev")
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	limitVal, hasLimit, werr := parseNonNegInt64Param(query, "limit")
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	if hasLimit && limitVal == 0 {
		h.writeError(w, &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Path:    "limit",
			Message: `query parameter "limit" must be >= 1`,
		})
		return
	}
	prefix, err := keyspace.ObjectPrefix(route.group, route.res)
	if err != nil {
		h.writeError(w, &Error{Kind: KindBadRequest, Status: http.StatusBadRequest, Message: "invalid object prefix"})
		return
	}
	cont, hasCont := query["continue"]
	if hasCont {
		parsed, err := keyspace.ParseRel(route.tenant, cont)
		if err != nil || parsed.Family != keyspace.FamilyObject || parsed.Object.Group != route.group || parsed.Object.Kind != route.res {
			h.writeError(w, &Error{
				Kind:    KindBadRequest,
				Status:  http.StatusBadRequest,
				Path:    "continue",
				Message: "invalid continuation token",
			})
			return
		}
	}

	cache, werr := h.openReadCache(r.Context(), route)
	if werr != nil {
		h.writeError(w, werr)
		return
	}

	pageLimit := h.maxListLimit
	if hasLimit && limitVal < int64(pageLimit) {
		pageLimit = int(limitVal)
	}
	kvs, rev, nextCont, err := cache.Range(r.Context(), prefix, store.Rev(atRev), pageLimit, cont)
	if err != nil {
		h.writeError(w, mapBackendError(wrapWireReadErr(err)))
		return
	}

	items := make([]lkal.Record, 0, len(kvs))
	for _, kv := range kvs {
		parsed, err := keyspace.ParseRel(route.tenant, kv.Key)
		if err != nil || parsed.Family != keyspace.FamilyObject || parsed.Object.Group != route.group || parsed.Object.Kind != route.res {
			h.writeError(w, internalWireError())
			return
		}
		doc, err := resource.DecodeObject(parsed.Object, kv.Value, kv.ModRev)
		if err != nil {
			h.writeError(w, mapBackendError(err))
			return
		}
		items = append(items, doc)
	}

	encoded, err := EncodeList(resource.ListResult{
		Items:    items,
		Revision: rev,
		Continue: nextCont,
	})
	if err != nil {
		h.writeError(w, internalWireError())
		return
	}
	h.writeJSON(w, http.StatusOK, encoded)
}

func (h *Handler) handleWatch(w http.ResponseWriter, r *http.Request, route parsedRoute, query map[string]string) {
	if err := h.requireEmptyBody(r); err != nil {
		h.writeError(w, err)
		return
	}
	if err := rejectUnknownParams(query, "watch", "fromRev", "sendInitialEvents", "name"); err != nil {
		h.writeError(w, err)
		return
	}
	if query["watch"] != "true" {
		h.writeError(w, &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Path:    "watch",
			Message: `query parameter "watch" must be true`,
		})
		return
	}
	fromRev, _, werr := parseNonNegInt64Param(query, "fromRev")
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	sendInitial, _, werr := parseBoolParam(query, "sendInitialEvents")
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	prefix, err := keyspace.ObjectPrefix(route.group, route.res)
	if err != nil {
		h.writeError(w, &Error{Kind: KindBadRequest, Status: http.StatusBadRequest, Message: "invalid object prefix"})
		return
	}
	watchPrefix := prefix
	exactKey := ""
	if nameFilter, hasName := query["name"]; hasName {
		if err := keyspace.ValidateName(nameFilter); err != nil {
			h.writeError(w, &Error{
				Kind:    KindBadRequest,
				Status:  http.StatusBadRequest,
				Path:    "name",
				Message: "invalid name filter",
			})
			return
		}
		watchPrefix = prefix + nameFilter
		exactKey = prefix + nameFilter
	}

	cache, werr := h.openReadCache(r.Context(), route)
	if werr != nil {
		h.writeError(w, werr)
		return
	}

	watchCtx, cancelWatch := context.WithCancel(r.Context())
	defer cancelWatch()

	stream, err := cache.Watch(watchCtx, watchPrefix, watchcache.WatchOptions{
		FromRev:           store.Rev(fromRev),
		SendInitialEvents: sendInitial,
	})
	if err != nil {
		h.writeError(w, mapBackendError(wrapWireReadErr(err)))
		return
	}

	w.Header().Set("Content-Type", MediaTypeResource)
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	if err := rc.Flush(); err != nil {
		return
	}

	writeEvent := func(ev WatchEvent) bool {
		line, err := EncodeWatchEvent(ev)
		if err != nil {
			return false
		}
		if _, err := w.Write(line); err != nil {
			return false
		}
		if _, err := w.Write([]byte{'\n'}); err != nil {
			return false
		}
		return rc.Flush() == nil
	}

	for ev := range stream.Events() {
		switch ev.Type {
		case watchcache.EventPut:
			if exactKey != "" && ev.Key != exactKey {
				continue
			}
			parsed, err := keyspace.ParseRel(route.tenant, ev.Key)
			if err != nil || parsed.Family != keyspace.FamilyObject || parsed.Object.Group != route.group || parsed.Object.Kind != route.res {
				writeEvent(WatchEvent{Type: EventError, Error: internalWireError()})
				return
			}
			doc, err := resource.DecodeObject(parsed.Object, ev.Value, ev.Rev)
			if err != nil {
				writeEvent(WatchEvent{Type: EventError, Error: internalWireError()})
				return
			}
			if !writeEvent(WatchEvent{
				Type:     EventPut,
				Revision: ev.Rev,
				Object:   &doc,
			}) {
				return
			}

		case watchcache.EventDelete:
			if exactKey != "" && ev.Key != exactKey {
				continue
			}
			parsed, err := keyspace.ParseRel(route.tenant, ev.Key)
			if err != nil || parsed.Family != keyspace.FamilyObject || parsed.Object.Group != route.group || parsed.Object.Kind != route.res {
				writeEvent(WatchEvent{Type: EventError, Error: internalWireError()})
				return
			}
			if !writeEvent(WatchEvent{
				Type:     EventDelete,
				Revision: ev.Rev,
				Target: &WatchTarget{
					Group: parsed.Object.Group,
					Kind:  parsed.Object.Kind,
					Name:  parsed.Object.Name,
				},
			}) {
				return
			}

		case watchcache.EventBookmark:
			if !writeEvent(WatchEvent{
				Type:             EventBookmark,
				Revision:         ev.Rev,
				InitialEventsEnd: ev.InitialEventsEnd,
			}) {
				return
			}
		}
	}

	if wErr := stream.Err(); wErr != nil && r.Context().Err() == nil {
		writeEvent(WatchEvent{
			Type:  EventError,
			Error: mapBackendError(wErr),
		})
	}
}

func (h *Handler) handleUpdate(w http.ResponseWriter, r *http.Request, route parsedRoute, query map[string]string, principal identity.Principal) {
	h.handleUpdateEntrance(w, r, route, query, func(objects *resource.Objects, cand lkal.Record) (lkal.Record, error) {
		return objects.Update(r.Context(), principal, cand)
	})
}

func (h *Handler) handleUpdateStatus(w http.ResponseWriter, r *http.Request, route parsedRoute, query map[string]string) {
	h.handleUpdateEntrance(w, r, route, query, func(objects *resource.Objects, cand lkal.Record) (lkal.Record, error) {
		return objects.UpdateStatus(r.Context(), cand)
	})
}

func (h *Handler) handleUpdateEntrance(
	w http.ResponseWriter,
	r *http.Request,
	route parsedRoute,
	query map[string]string,
	apply func(*resource.Objects, lkal.Record) (lkal.Record, error),
) {
	if err := rejectUnknownParams(query); err != nil {
		h.writeError(w, err)
		return
	}
	body, werr := h.readBody(w, r, MediaTypeResource)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	cand, err := resource.Decode(body)
	if err != nil {
		h.writeError(w, decodeJSONError(err))
		return
	}
	obj, err := envelope.Object(cand)
	if err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	if obj != route.object() {
		h.writeError(w, &Error{
			Kind:    KindForbidden,
			Status:  http.StatusForbidden,
			Path:    "meta",
			Message: "candidate identity must match request path",
		})
		return
	}
	if !h.hasKind(route.group, route.res) {
		h.writeError(w, &Error{
			Kind:    KindNotFound,
			Status:  http.StatusNotFound,
			Path:    "meta/kind",
			Message: "unknown resource kind",
		})
		return
	}
	objects, settle, werr := h.openWriteObjects(r.Context(), route.tenant)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	updated, err := apply(objects, cand)
	if err = settle(err); err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	encoded, err := resource.Encode(updated)
	if err != nil {
		h.writeError(w, internalWireError())
		return
	}
	h.writeJSON(w, http.StatusOK, encoded)
}

func (h *Handler) handlePatch(w http.ResponseWriter, r *http.Request, route parsedRoute, query map[string]string, principal identity.Principal) {
	h.handlePatchEntrance(w, r, route, query, func(objects *resource.Objects, ops []patch.Op) (lkal.Record, error) {
		return objects.Patch(r.Context(), principal, route.object(), ops)
	})
}

func (h *Handler) handlePatchStatus(w http.ResponseWriter, r *http.Request, route parsedRoute, query map[string]string) {
	h.handlePatchEntrance(w, r, route, query, func(objects *resource.Objects, ops []patch.Op) (lkal.Record, error) {
		return objects.PatchStatus(r.Context(), route.object(), ops)
	})
}

func (h *Handler) handlePatchEntrance(
	w http.ResponseWriter,
	r *http.Request,
	route parsedRoute,
	query map[string]string,
	apply func(*resource.Objects, []patch.Op) (lkal.Record, error),
) {
	if err := rejectUnknownParams(query); err != nil {
		h.writeError(w, err)
		return
	}
	body, werr := h.readBody(w, r, MediaTypePatch)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	f, err := lkal.FromJSON(body)
	if err != nil {
		h.writeError(w, decodeJSONError(err))
		return
	}
	if err := patch.Schema().Validate(f); err != nil {
		h.writeError(w, patchSchemaError(err))
		return
	}
	ops, err := patch.FromRecord(f.Data())
	if err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	if !h.hasKind(route.group, route.res) {
		h.writeError(w, &Error{
			Kind:    KindNotFound,
			Status:  http.StatusNotFound,
			Path:    "meta/kind",
			Message: "unknown resource kind",
		})
		return
	}
	objects, settle, werr := h.openWriteObjects(r.Context(), route.tenant)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	updated, err := apply(objects, ops)
	if err = settle(err); err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	encoded, err := resource.Encode(updated)
	if err != nil {
		h.writeError(w, internalWireError())
		return
	}
	h.writeJSON(w, http.StatusOK, encoded)
}

func (h *Handler) handleDelete(w http.ResponseWriter, r *http.Request, route parsedRoute, query map[string]string) {
	if err := h.requireEmptyBody(r); err != nil {
		h.writeError(w, err)
		return
	}
	if err := rejectUnknownParams(query, "rev"); err != nil {
		h.writeError(w, err)
		return
	}
	revVal, hasRev, werr := parseNonNegInt64Param(query, "rev")
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	if hasRev && revVal == 0 {
		h.writeError(w, &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Path:    "rev",
			Message: `query parameter "rev" must be >= 1`,
		})
		return
	}
	if !h.hasKind(route.group, route.res) {
		h.writeError(w, &Error{
			Kind:    KindNotFound,
			Status:  http.StatusNotFound,
			Path:    "meta/kind",
			Message: "unknown resource kind",
		})
		return
	}
	objects, settle, werr := h.openWriteObjects(r.Context(), route.tenant)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	if err := settle(objects.Delete(r.Context(), route.object(), revVal)); err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handleApplyOrPrune(
	w http.ResponseWriter,
	r *http.Request,
	route parsedRoute,
	query map[string]string,
	principal identity.Principal,
	mode ownership.Mode,
) {
	switch mode {
	case ownership.ModeApply:
		if err := rejectUnknownParams(query, "expect", "ownerRev", "createOnly"); err != nil {
			h.writeError(w, err)
			return
		}
	case ownership.ModeApplyExact:
		if err := rejectUnknownParams(query, "expect", "ownerRev"); err != nil {
			err.Code = ownership.CodeInvalidInput
			h.writeError(w, err)
			return
		}
	default:
		if err := rejectUnknownParams(query, "expect", "ownerRev"); err != nil {
			h.writeError(w, err)
			return
		}
	}
	expectVal, hasExpect := query["expect"]
	if hasExpect && strings.TrimSpace(expectVal) == "" {
		h.writeError(w, &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Code:    ownership.CodeInvalidInput,
			Path:    "expect",
			Message: `query parameter "expect" must not be empty`,
		})
		return
	}
	ownerRevVal, hasOwnerRev, werr := parseNonNegInt64Param(query, "ownerRev")
	if werr != nil {
		if mode == ownership.ModeApplyExact {
			werr.Code = ownership.CodeInvalidInput
		}
		h.writeError(w, werr)
		return
	}
	if hasOwnerRev && ownerRevVal == 0 {
		h.writeError(w, &Error{
			Kind:    KindBadRequest,
			Status:  http.StatusBadRequest,
			Code:    ownership.CodeInvalidInput,
			Path:    "ownerRev",
			Message: `query parameter "ownerRev" must be >= 1`,
		})
		return
	}
	var createOnly bool
	if mode == ownership.ModeApply {
		createOnly, _, werr = parseBoolParam(query, "createOnly")
		if werr != nil {
			h.writeError(w, werr)
			return
		}
		if createOnly && (hasExpect || hasOwnerRev) {
			h.writeError(w, &Error{
				Kind:    KindBadRequest,
				Status:  http.StatusBadRequest,
				Code:    ownership.CodeInvalidInput,
				Path:    "createOnly",
				Message: `query parameter "createOnly" cannot be combined with "expect" or "ownerRev"`,
			})
			return
		}
	}
	body, werr := h.readBody(w, r, MediaTypeResource)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	cand, err := resource.Decode(body)
	if err != nil {
		h.writeError(w, decodeJSONError(err))
		return
	}
	obj, err := envelope.Object(cand)
	if err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	if obj != route.object() {
		h.writeError(w, &Error{
			Kind:    KindForbidden,
			Status:  http.StatusForbidden,
			Path:    "meta",
			Message: "candidate identity must match request path",
		})
		return
	}
	if !h.hasKind(route.group, route.res) {
		h.writeError(w, &Error{
			Kind:    KindNotFound,
			Status:  http.StatusNotFound,
			Path:    "meta/kind",
			Message: "unknown resource kind",
		})
		return
	}
	objects, settle, werr := h.openWriteObjects(r.Context(), route.tenant)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	opts := resource.ApplyOptions{
		Expect:           expectVal,
		ExpectedOwnerRev: store.Rev(ownerRevVal),
		CreateOnly:       createOnly,
	}
	var res resource.ApplyResult
	switch mode {
	case ownership.ModeApply:
		res, err = objects.Apply(r.Context(), principal, cand, opts)
	case ownership.ModeApplyExact:
		res, err = objects.ApplyExact(r.Context(), principal, cand, opts)
	case ownership.ModePrune:
		res, err = objects.Prune(r.Context(), principal, cand, opts)
	default:
		h.writeError(w, internalWireError())
		return
	}
	if err = settle(err); err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	encoded, err := resource.Encode(res.Object)
	if err != nil {
		h.writeError(w, internalWireError())
		return
	}
	w.Header().Set(HeaderOwnerRevision, strconv.FormatInt(int64(res.OwnerRevision), 10))
	status := http.StatusOK
	if (mode == ownership.ModeApply || mode == ownership.ModeApplyExact) && res.Created {
		status = http.StatusCreated
	}
	h.writeJSON(w, status, encoded)
}

func (h *Handler) handleExplain(w http.ResponseWriter, r *http.Request, route parsedRoute, query map[string]string) {
	if err := h.requireEmptyBody(r); err != nil {
		h.writeError(w, err)
		return
	}
	if err := rejectUnknownParams(query, "atRev"); err != nil {
		h.writeError(w, err)
		return
	}
	atRev, _, werr := parseNonNegInt64Param(query, "atRev")
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	if !h.hasKind(route.group, route.res) {
		h.writeError(w, &Error{
			Kind:    KindNotFound,
			Status:  http.StatusNotFound,
			Path:    "meta/kind",
			Message: "unknown resource kind",
		})
		return
	}
	objects, _, werr := h.openWriteObjects(r.Context(), route.tenant)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	exp, err := objects.Explain(r.Context(), route.object(), store.Rev(atRev))
	if err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	encoded, err := EncodeExplain(exp)
	if err != nil {
		h.writeError(w, internalWireError())
		return
	}
	w.Header().Set(HeaderOwnerRevision, strconv.FormatInt(exp.OwnerRevision, 10))
	h.writeJSON(w, http.StatusOK, encoded)
}

func (h *Handler) handleResolve(
	w http.ResponseWriter,
	r *http.Request,
	route parsedRoute,
	query map[string]string,
	principal identity.Principal,
	isAdopt bool,
) {
	if err := rejectUnknownParams(query); err != nil {
		h.writeError(w, err)
		return
	}
	body, werr := h.readBody(w, r, MediaTypeResource)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	opts, err := DecodeResolveRequest(body)
	if err != nil {
		we := decodeJSONError(err)
		we.Code = ownership.CodeInvalidInput
		h.writeError(w, we)
		return
	}
	if !h.hasKind(route.group, route.res) {
		h.writeError(w, &Error{
			Kind:    KindNotFound,
			Status:  http.StatusNotFound,
			Path:    "meta/kind",
			Message: "unknown resource kind",
		})
		return
	}
	objects, settle, werr := h.openWriteObjects(r.Context(), route.tenant)
	if werr != nil {
		h.writeError(w, werr)
		return
	}
	var res resource.ResolveResult
	if isAdopt {
		res, err = objects.Adopt(r.Context(), principal, route.object(), opts)
	} else {
		res, err = objects.Release(r.Context(), principal, route.object(), opts)
	}
	if err = settle(err); err != nil {
		h.writeError(w, mapBackendError(err))
		return
	}
	encoded, err := EncodeExplain(res.Explanation)
	if err != nil {
		h.writeError(w, internalWireError())
		return
	}
	w.Header().Set(HeaderOwnerRevision, strconv.FormatInt(res.Explanation.OwnerRevision, 10))
	h.writeJSON(w, http.StatusOK, encoded)
}

func setSecurityHeaders(hdr http.Header) {
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Frame-Options", "DENY")
	hdr.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
}

func (h *Handler) writeJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", MediaTypeResource)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (h *Handler) writeError(w http.ResponseWriter, e *Error) {
	safe := sanitizeWireError(e)
	encoded, err := EncodeError(safe)
	if err != nil {
		safe = internalWireError()
		encoded, _ = EncodeError(safe)
	}
	w.Header().Set("Content-Type", MediaTypeResource)
	w.WriteHeader(safe.Status)
	_, _ = w.Write(encoded)
}
