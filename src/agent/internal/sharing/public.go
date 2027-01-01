package sharing

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

type domainScope struct{}

func Scope(ctx context.Context, space string) context.Context {
	return context.WithValue(ctx, domainScope{}, space)
}
func inScope(ctx context.Context, space string) bool {
	bound, exists := ctx.Value(domainScope{}).(string)
	return !exists || bound != "" && bound == space
}

// Public returns the entire external surface. In particular this mux has no
// fallback to the console, the device transport or a directory file server.
func (s *Service) Public() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /s/{id}", s.visit)
	mux.HandleFunc("POST /s/{id}", s.visit)
	mux.HandleFunc("GET /bind", s.pairPage)
	mux.HandleFunc("POST /bind", s.pairPage)
	mux.HandleFunc("POST /ai/v1/bind", s.bindJSON)
	mux.HandleFunc("/ai/v1/file", s.aiFile)
	mux.HandleFunc("/mcp", s.mcp)
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		// MCP and bearer file operations are for installed clients, not arbitrary
		// sites that can cause the browser to send credentials.
		if (r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/ai/")) && r.Header.Get("Origin") != "" {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		protected.ServeHTTP(w, r)
	})
}
func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decode(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "application/json" {
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}
func fail(w http.ResponseWriter, e error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(e, ErrDenied), errors.Is(e, ErrVerify):
		status = http.StatusForbidden
	case errors.Is(e, ErrPath):
		status = http.StatusNotFound
	case errors.Is(e, ErrConflict), errors.Is(e, ErrChanged):
		status = http.StatusConflict
	case errors.Is(e, ErrQuota):
		status = http.StatusInsufficientStorage
	case errors.Is(e, ErrBusy):
		status = http.StatusTooManyRequests
	case errors.Is(e, ErrStore):
		status = http.StatusServiceUnavailable
	}
	reply(w, status, map[string]string{"error": e.Error()})
}

func (s *Service) bindJSON(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Invitation string `json:"invitation"`
	}
	if !decode(w, r, 2048, &q) {
		fail(w, ErrInput)
		return
	}
	token, e := s.bind(r.Context(), q.Invitation)
	if e != nil {
		fail(w, ErrDenied)
		return
	}
	reply(w, http.StatusOK, map[string]string{"token": token})
}
func (s *Service) bearer(w http.ResponseWriter, r *http.Request) (actor, bool) {
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	a, e := parseCredential(raw)
	if ok && e == nil {
		s.mu.Lock()
		_, e = s.actorPolicy(r.Context(), a, false)
		s.mu.Unlock()
		if e == nil {
			return a, true
		}
		// Don't write attacker-supplied values into an audit stream.
		if p, err := s.rule(a.space); err == nil && p.Root != "" {
			s.audit(p.Space, "ai-denied", false)
		}
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="SyncCat"`)
	reply(w, http.StatusUnauthorized, map[string]string{"error": ErrDenied.Error()})
	return actor{}, false
}
func (s *Service) aiFile(w http.ResponseWriter, r *http.Request) {
	a, ok := s.bearer(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	args := Args{Area: q.Get("area"), Path: q.Get("path"), Version: q.Get("version")}
	switch r.Method {
	case http.MethodGet:
		f, v, e := s.read(r.Context(), a, args)
		s.audit(a.space, "ai-read", e == nil)
		if e != nil {
			fail(w, e)
			return
		}
		defer f.Close()
		attachment(w, v.Path)
		if v.Version != "" {
			w.Header().Set("ETag", `"`+v.Version+`"`)
		}
		http.ServeContent(w, r, path.Base(v.Path), time.UnixMilli(v.Modified), f)
	case http.MethodPut:
		if args.Area != "ai" || r.ContentLength < 0 {
			fail(w, ErrInput)
			return
		}
		v, e := s.put(r.Context(), a, args.Path, args.Version, r.ContentLength, r.Body, "")
		s.audit(a.space, "ai-write", e == nil)
		if e != nil {
			fail(w, e)
			return
		}
		reply(w, http.StatusOK, v)
	case http.MethodDelete:
		v, e := s.tool(r.Context(), a, "delete", args)
		s.audit(a.space, "ai-delete", e == nil)
		if e != nil {
			fail(w, e)
			return
		}
		reply(w, http.StatusOK, v)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
func attachment(w http.ResponseWriter, name string) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(name)}))
}

// OwnerFile is used only by the private verified management/device adapters.
func (s *Service) OwnerFile(ctx context.Context, space, name, version string, check func(context.Context) bool) (io.ReadSeekCloser, Entry, error) {
	if check == nil {
		return nil, Entry{}, ErrDenied
	}
	return s.read(ctx, actor{space: space, device: check}, Args{Area: "ai", Path: name, Version: version})
}
