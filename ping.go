package ping

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jmoiron/sqlx"
	"github.com/parkr/ping/v2/analytics"
	"github.com/parkr/ping/v2/cors"
	"github.com/parkr/ping/v2/database"
	"github.com/parkr/ping/v2/dnt"
	"github.com/parkr/ping/v2/jsv1"
	"github.com/parkr/ping/v2/jsv2"
	"github.com/parkr/ping/v2/secgpc"
)

const (
	xForwardedForHeaderName = "X-Forwarded-For"
	maxBodyBytes            = 16 << 10
	maxSubmitPathLength     = 2048
)

var defaultTrustedProxies = []netip.Prefix{
	netip.MustParsePrefix("127.0.0.1/32"),
	netip.MustParsePrefix("::1/128"),
}

var (
	db           *sqlx.DB
	readDB       *sqlx.DB
	readDBSource *sqlx.DB
)

func readerDB() *sqlx.DB {
	if readDB != nil && readDBSource == db {
		return readDB
	}
	return db
}

// ParseTrustedProxies parses a comma-separated list of IP addresses or CIDRs
// into netip.Prefix values. Empty entries are ignored; an empty input returns nil.
func ParseTrustedProxies(raw string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, part := range strings.Split(raw, ",") {
		entry := strings.TrimSpace(part)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			prefix, err := netip.ParsePrefix(entry)
			if err != nil {
				return nil, fmt.Errorf("invalid trusted proxy CIDR %q: %w", entry, err)
			}
			prefixes = append(prefixes, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy IP %q: %w", entry, err)
		}
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return prefixes, nil
}

func parseRemoteIP(remoteAddr string) (netip.Addr, string) {
	trimmed := strings.TrimSpace(remoteAddr)
	if trimmed == "" {
		return netip.Addr{}, ""
	}
	host := trimmed
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		host = h
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.WithZone(""), host
	}
	return netip.Addr{}, host
}

func formatCanonicalIP(addr netip.Addr, raw string) string {
	// netip.ParseAddr rejects whitespace, zones, and leading zeros on IPv4, so
	// raw is already canonical for IPv4; IPv6 still formats via addr.String()
	// to apply RFC 5952 compression and reflect WithZone("").
	if addr.Is4() {
		return raw
	}
	return addr.String()
}

func isTrustedProxy(addr netip.Addr, trusted []netip.Prefix) bool {
	if !addr.IsValid() {
		return false
	}
	for _, prefix := range trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// extractClientIP resolves the client IP from r.RemoteAddr and, only when the
// peer IP is within trusted, walks X-Forwarded-For right-to-left to find the
// first untrusted valid IP.
func extractClientIP(r *http.Request, trusted []netip.Prefix) string {
	peerIP, fallback := parseRemoteIP(r.RemoteAddr)
	if !peerIP.IsValid() {
		return fallback
	}
	if !isTrustedProxy(peerIP, trusted) {
		return formatCanonicalIP(peerIP, fallback)
	}

	xffValues := r.Header[xForwardedForHeaderName]
	for i := len(xffValues) - 1; i >= 0; i-- {
		rem := xffValues[i]
		for {
			comma := strings.LastIndexByte(rem, ',')
			var segment string
			if comma >= 0 {
				segment = rem[comma+1:]
				rem = rem[:comma]
			} else {
				segment = rem
			}
			entry := strings.TrimSpace(segment)
			if entry == "" {
				return formatCanonicalIP(peerIP, fallback)
			}
			addr, err := netip.ParseAddr(entry)
			if err != nil {
				return formatCanonicalIP(peerIP, fallback)
			}
			addr = addr.WithZone("")
			if !isTrustedProxy(addr, trusted) {
				return formatCanonicalIP(addr, entry)
			}
			if comma < 0 {
				break
			}
		}
	}

	return formatCanonicalIP(peerIP, fallback)
}

func Initialize(connection string) error {
	if err := Close(); err != nil {
		return err
	}

	writerDB, err := database.Initialize(connection)
	if err != nil {
		return err
	}

	reader, err := database.InitializeReadOnly(connection)
	if err != nil {
		_ = writerDB.Close()
		return err
	}

	db = writerDB
	readDB = reader
	readDBSource = writerDB
	return nil
}

// Close closes the underlying database connections if open.
func Close() error {
	var errs []error
	if readDB != nil && readDB != db {
		if err := readDB.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if db != nil {
		if err := db.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	db = nil
	readDB = nil
	readDBSource = nil
	return errors.Join(errs...)
}

func parseReferer(referer string) (*url.URL, error) {
	if referer == "" {
		return nil, errors.New("referer is empty")
	}

	return url.Parse(referer)
}

type pingHandler struct {
	trustedProxies []netip.Prefix
	pingBaseURL    string
	v2Script       *jsv2.Script
}

// ServeHTTP routes to pingv1 or pingv2 depending on the version code in the form.
func (h pingHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.Form == nil {
		switch r.URL.RawQuery {
		case "":
			h.pingv1(w, r)
			return
		case "v=2":
			h.serveV2(w, r)
			return
		}
	}
	version := r.FormValue("v")
	switch version {
	case "2":
		h.serveV2(w, r)
	default:
		h.pingv1(w, r)
	}
}

func (h pingHandler) serveV2(w http.ResponseWriter, r *http.Request) {
	if h.v2Script != nil {
		h.v2Script.Write(w, http.StatusOK)
		return
	}
	pingv2(w, r, h.pingBaseURL)
}

// pingv1 implements the referer-based logging.
// When a request comes in, the referer and extracted client IP are used to
// write the ping entry.
func (h pingHandler) pingv1(w http.ResponseWriter, r *http.Request) {
	referer := r.Referer()
	host, path, ok := parseHTTPReferer(referer)
	if !ok {
		parsedReferer, err := parseReferer(referer)
		if err != nil {
			log.Printf("referer invalid (%q): %v", sanitizeUserInput(referer), err)
			jsv1.Error(w, http.StatusBadRequest, "invalid referrer")
			return
		}
		host = parsedReferer.Host
		path = parsedReferer.Path
	}

	recordVisit(w, r, host, path, h.trustedProxies)
}

func recordVisit(w http.ResponseWriter, r *http.Request, host, path string, trustedProxies []netip.Prefix) {
	ip := extractClientIP(r, trustedProxies)

	userAgent := r.Header.Get("User-Agent")
	if userAgent == "" {
		log.Println("empty user-agent")
		jsv1.Error(w, http.StatusBadRequest, "empty user-agent")
		return
	}

	if db == nil {
		jsv1.Error(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}

	visit := &database.Visit{
		IP:        sanitizeUserInput(ip),
		Host:      sanitizeUserInput(host),
		Path:      sanitizeUserInput(path),
		UserAgent: sanitizeUserInput(userAgent),
		CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
	}
	log.Println("Logging visit:", visit.String())

	if err := visit.Save(db); err != nil {
		log.Printf("error saving visit to db: %v", err)
		jsv1.Error(w, http.StatusInternalServerError, "unable to record visit")
		return
	}

	jsv1.Write(w, http.StatusCreated)
}

// pingv2 implements the js-based logging.
// When a request comes in, it returns JS that will call /submit.js to capture
// the full path of the page visited.
func pingv2(w http.ResponseWriter, _ *http.Request, pingBaseURL string) {
	jsv2.Write(w, http.StatusOK, pingBaseURL)
}

func isValidHost(host string) bool {
	if host == "" {
		return false
	}

	colonIdx := -1
	fast := true
	for i := 0; i < len(host); i++ {
		b := host[i]
		if b == '/' || b == '\\' || b == '?' || b == '#' || b == '@' || b < 0x20 || b == 0x7f || b == ' ' {
			return false
		}
		if b >= 0x80 {
			fast = false
			break
		}
		if colonIdx < 0 {
			if b == ':' {
				if i == 0 {
					fast = false
				}
				colonIdx = i
			} else if !isValidHostLabelByte(b) {
				fast = false
			}
		} else if b < '0' || b > '9' {
			fast = false
		}
	}
	if fast && (colonIdx < 0 || colonIdx < len(host)-1) {
		return true
	}

	if !utf8.ValidString(host) {
		return false
	}
	for _, r := range host {
		if r == '/' || r == '\\' || r == '?' || r == '#' || r == '@' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	u, err := url.Parse("https://" + host)
	if err != nil {
		return false
	}
	return u.User == nil && u.Host == host && u.Path == "" && u.RawQuery == "" && u.Fragment == ""
}

func isValidPath(path string) bool {
	if len(path) == 0 || path[0] != '/' || len(path) > maxSubmitPathLength || (len(path) > 1 && path[1] == '/') {
		return false
	}
	for i := 1; i < len(path); i++ {
		b := path[i]
		if uint8(b-0x20) >= 0x5f {
			if b < 0x80 {
				return false
			}
			for _, r := range path[i:] {
				if unicode.IsControl(r) {
					return false
				}
			}
			return true
		}
	}
	return true
}

type submitv2Handler struct {
	trustedProxies []netip.Prefix
}

// submitv2Handler validates the submitted host and path against the outer Referer
// and records the visit directly.
func (s submitv2Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.FormValue("host")
	path := r.FormValue("path")
	if host == "" || path == "" {
		jsv1.Error(w, http.StatusBadRequest, "missing param")
		return
	}
	if !isValidHost(host) {
		log.Printf("invalid host: %q", sanitizeUserInput(host))
		jsv1.Error(w, http.StatusBadRequest, "invalid host")
		return
	}
	if !isValidPath(path) {
		log.Printf("invalid path: %q", sanitizeUserInput(path))
		jsv1.Error(w, http.StatusBadRequest, "invalid path")
		return
	}

	referer := r.Referer()
	refHost, _, ok := parseHTTPReferer(referer)
	if !ok {
		outerReferer, err := parseReferer(referer)
		if err != nil {
			log.Printf("referer invalid (%q): %v", sanitizeUserInput(referer), err)
			jsv1.Error(w, http.StatusBadRequest, "invalid referrer")
			return
		}
		if (outerReferer.Scheme != "http" && outerReferer.Scheme != "https") || outerReferer.User != nil || outerReferer.Host == "" {
			log.Println("invalid referrer:", sanitizeUserInput(referer))
			jsv1.Error(w, http.StatusBadRequest, "invalid referrer")
			return
		}
		refHost = outerReferer.Host
	}
	if !strings.EqualFold(host, refHost) {
		log.Println("unauthorized host:", sanitizeUserInput(host))
		jsv1.Error(w, http.StatusUnauthorized, "unauthorized host")
		return
	}

	recordVisit(w, r, host, path, s.trustedProxies)
}

const (
	defaultAllLimit = 100
	maxAllLimit     = 1000
)

type countsHandler struct {
	allowedHosts map[string]bool
}

func (c countsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.FormValue("host")
	path := r.FormValue("path")

	if host == "" || path == "" {
		jsonError(w, http.StatusBadRequest, "missing param")
		return
	}

	if !c.allowedHosts[host] && !c.allowedHosts[strings.ToLower(strings.TrimSpace(host))] {
		jsonError(w, http.StatusUnauthorized, "unauthorized host")
		return
	}

	queryDB := readerDB()
	if queryDB == nil {
		jsonError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}

	views, visitors, err := analytics.CountsForHostPath(queryDB, host, path)
	if err != nil {
		log.Printf("error querying counts: %v", err)
		jsonError(w, http.StatusInternalServerError, "unable to query analytics")
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	var buf [64]byte
	out := append(buf[:0], `{"views":`...)
	out = strconv.AppendInt(out, int64(views), 10)
	out = append(out, `,"visitors":`...)
	out = strconv.AppendInt(out, int64(visitors), 10)
	out = append(out, '}')
	if _, err := w.Write(out); err != nil {
		log.Printf("error writing json response: %v", err)
	}
}

// parsePagination reads optional limit (default 100, max 1000) and offset (>= 0) parameters.
func parsePagination(r *http.Request) (limit, offset int, err error) {
	limit = defaultAllLimit
	if rawLimit := r.FormValue("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 {
			return 0, 0, errors.New("invalid limit")
		}
		if parsed > maxAllLimit {
			parsed = maxAllLimit
		}
		limit = parsed
	}

	if rawOffset := r.FormValue("offset"); rawOffset != "" {
		parsed, err := strconv.Atoi(rawOffset)
		if err != nil || parsed < 0 {
			return 0, 0, errors.New("invalid offset")
		}
		offset = parsed
	}

	return limit, offset, nil
}

type entriesResponse struct {
	Entries []string `json:"entries"`
}

func all(w http.ResponseWriter, r *http.Request) {
	thing := r.FormValue("type")
	if thing != "path" && thing != "host" {
		jsonError(w, http.StatusBadRequest, "missing param")
		return
	}

	limit, offset, err := parsePagination(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}

	queryDB := readerDB()
	if queryDB == nil {
		jsonError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}

	var entries []string
	if thing == "path" {
		entries, err = analytics.PathsPage(queryDB, limit, offset)
	} else {
		entries, err = analytics.HostsPage(queryDB, limit, offset)
	}
	if err != nil {
		log.Printf("error querying distinct entries: %v", err)
		jsonError(w, http.StatusInternalServerError, "unable to query analytics")
		return
	}

	writeJsonResponse(w, entriesResponse{Entries: entries})
}

// newAdminAuthMiddleware disables the wrapped handler with 404 when adminToken is empty,
// and otherwise requires a constant-time-verified Bearer token.
func newAdminAuthMiddleware(adminToken string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if adminToken == "" {
			jsonError(w, http.StatusNotFound, "not found")
			return
		}

		provided, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(provided), []byte(adminToken)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			jsonError(w, http.StatusUnauthorized, "unauthorized")
			return
		}

		next.ServeHTTP(w, r)
	})
}

type statsHandler struct {
	pingBaseURL string
	script      *jsv1.StatsScript
}

func (s statsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.script != nil {
		s.script.Write(w)
		return
	}
	jsv1.WriteStats(w, s.pingBaseURL)
}

func health(w http.ResponseWriter, r *http.Request) {
	queryDB := readerDB()
	if queryDB == nil {
		http.Error(w, "error initializing db", http.StatusInternalServerError)
		return
	}

	if err := queryDB.Ping(); err != nil {
		log.Printf("error pinging db: %v", err)
		http.Error(w, "database unavailable", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if _, err := fmt.Fprint(w, "healthy"); err != nil {
		log.Printf("error writing health response: %v", err)
	}
}

// securityHeadersMiddleware sets baseline defensive headers on every response.
func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// limitBodyMiddleware rejects multipart/form-data payloads (avoiding disk spills
// from ParseMultipartForm) and caps request bodies at maxBytes.
func limitBodyMiddleware(maxBytes int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ct := r.Header.Get("Content-Type"); ct != "" {
			rawType, _, _ := strings.Cut(ct, ";")
			trimmed := strings.TrimSpace(rawType)
			if strings.EqualFold(trimmed, "multipart/form-data") {
				http.Error(w, http.StatusText(http.StatusUnsupportedMediaType), http.StatusUnsupportedMediaType)
				return
			}
			if trimmed != "application/x-www-form-urlencoded" && trimmed != "application/json" && trimmed != "text/plain" {
				if mediaType, _, err := mime.ParseMediaType(ct); err == nil && mediaType == "multipart/form-data" {
					http.Error(w, http.StatusText(http.StatusUnsupportedMediaType), http.StatusUnsupportedMediaType)
					return
				}
			}
		}

		if r.ContentLength > maxBytes {
			http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
			return
		}

		if r.Body != nil && r.Body != http.NoBody {
			r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
		}

		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
			if err := r.ParseForm(); err != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(err, &maxBytesErr) {
					http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
					return
				}
			}
		}

		next.ServeHTTP(w, r)
	})
}

// allowMethodsMiddleware restricts requests to the listed HTTP methods and
// responds with 405 Method Not Allowed and an Allow header otherwise.
func allowMethodsMiddleware(next http.Handler, methods ...string) http.Handler {
	allowed := make(map[string]bool, len(methods))
	for _, method := range methods {
		allowed[method] = true
	}
	allowHeader := strings.Join(methods, ", ")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[r.Method] {
			w.Header().Set("Allow", allowHeader)
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// NewHandler creates an HTTP handler trusting loopback proxies (127.0.0.1/32 and
// ::1/128) for X-Forwarded-For extraction, with /all disabled.
func NewHandler(allowedHosts []string, pingBaseURL string) *http.ServeMux {
	return NewHandlerWithAdminTokenAndTrustedProxies(allowedHosts, pingBaseURL, "", defaultTrustedProxies)
}

// NewHandlerWithTrustedProxies creates an HTTP handler that honors
// X-Forwarded-For headers only from peers within trustedProxies, with /all disabled.
func NewHandlerWithTrustedProxies(allowedHosts []string, pingBaseURL string, trustedProxies []netip.Prefix) *http.ServeMux {
	return NewHandlerWithAdminTokenAndTrustedProxies(allowedHosts, pingBaseURL, "", trustedProxies)
}

// NewHandlerWithAdminToken returns an HTTP handler whose /all endpoint is enabled
// only when adminToken is non-empty, trusting default loopback proxies.
func NewHandlerWithAdminToken(allowedHosts []string, pingBaseURL, adminToken string) *http.ServeMux {
	return NewHandlerWithAdminTokenAndTrustedProxies(allowedHosts, pingBaseURL, adminToken, defaultTrustedProxies)
}

// NewHandlerWithAdminTokenAndTrustedProxies creates an HTTP handler with an optional
// admin Bearer token for /all and explicit trusted proxy prefixes for X-Forwarded-For.
func NewHandlerWithAdminTokenAndTrustedProxies(allowedHosts []string, pingBaseURL, adminToken string, trustedProxies []netip.Prefix) *http.ServeMux {
	trusted := slices.Clone(trustedProxies)
	allowedHostsMap := make(map[string]bool, len(allowedHosts))
	for _, host := range allowedHosts {
		normalized := strings.ToLower(strings.TrimSpace(host))
		if normalized != "" {
			allowedHostsMap[normalized] = true
		}
	}
	mux := http.NewServeMux()
	mux.Handle("/_health", securityHeadersMiddleware(
		allowMethodsMiddleware(http.HandlerFunc(health), http.MethodGet, http.MethodHead)))
	pingMiddleware := secgpc.NewMiddleware(
		dnt.NewMiddleware(
			NewHostAuthMiddleware(allowedHosts,
				pingHandler{
					trustedProxies: trusted,
					pingBaseURL:    pingBaseURL,
					v2Script:       jsv2.NewScript(pingBaseURL),
				})))
	limitedPingHandler := allowMethodsMiddleware(
		limitBodyMiddleware(maxBodyBytes, pingMiddleware),
		http.MethodGet,
	)
	mux.Handle("/ping", securityHeadersMiddleware(limitedPingHandler))
	mux.Handle("/ping.js", securityHeadersMiddleware(limitedPingHandler))
	submitHandler := cors.NewMiddleware(allowedHosts,
		allowMethodsMiddleware(
			limitBodyMiddleware(maxBodyBytes,
				secgpc.NewMiddleware(
					dnt.NewMiddleware(
						NewHostAuthMiddleware(allowedHosts,
							submitv2Handler{trustedProxies: trusted})))),
			http.MethodPost))
	mux.Handle("/submit", securityHeadersMiddleware(submitHandler))
	mux.Handle("/submit.js", securityHeadersMiddleware(submitHandler))
	mux.Handle("/counts", securityHeadersMiddleware(cors.NewMiddleware(allowedHosts,
		allowMethodsMiddleware(
			limitBodyMiddleware(maxBodyBytes, countsHandler{allowedHosts: allowedHostsMap}),
			http.MethodGet, http.MethodPost))))
	mux.Handle("/all", securityHeadersMiddleware(newAdminAuthMiddleware(adminToken,
		allowMethodsMiddleware(
			limitBodyMiddleware(maxBodyBytes, http.HandlerFunc(all)),
			http.MethodGet, http.MethodPost))))
	mux.Handle("/stats.js", securityHeadersMiddleware(cors.NewMiddleware(allowedHosts,
		allowMethodsMiddleware(statsHandler{
			pingBaseURL: pingBaseURL,
			script:      jsv1.NewStatsScript(pingBaseURL),
		}, http.MethodGet, http.MethodHead))))
	return mux
}
