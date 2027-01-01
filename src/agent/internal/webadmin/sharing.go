package webadmin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"synccat/agent/internal/sharing"
	"synccat/agent/internal/tunnel"
)

type SharingHost struct {
	console     *Console
	store       *sharing.Service
	tunnel      *tunnel.Manager
	credentials *auth
	remoteMu    sync.Mutex
	remote      map[string]string
	origin      string
}
type SharingRequest struct {
	sharing.Command
	Role          *RoleRequest    `json:"role,omitempty"`
	Device        string          `json:"device,omitempty"`
	Username      string          `json:"username,omitempty"`
	AdminPassword string          `json:"adminPassword,omitempty"`
	Tunnel        *tunnel.Request `json:"tunnel,omitempty"`
}
type SharingResult struct {
	sharing.View
	WebFilesHidden bool                  `json:"webFilesHidden,omitempty"`
	Tunnel         tunnel.Status         `json:"tunnel"`
	Device         string                `json:"device,omitempty"`
	Route          string                `json:"route,omitempty"`
	Local          *sharing.MirrorStatus `json:"local,omitempty"`
	PendingLink    string                `json:"pendingLink,omitempty"`
	Delivery       string                `json:"delivery,omitempty"`
	Pending        string                `json:"pending,omitempty"`
	Offline        bool                  `json:"offline,omitempty"`
}

// The sharing lock may acquire the engine gate, never the reverse. Public
// streams release both before transferring bytes.
func (c *Console) sharingGate(ctx context.Context, fn func(context.Context) error) error {
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	select {
	case c.Gate <- struct{}{}:
		defer func() { <-c.Gate }()
		return fn(ctx)
	case <-ctx.Done():
		return sharing.ErrDenied
	}
}

func (c *Console) OpenSharing(ctx context.Context, origin string) error {
	return c.openHost(ctx, origin, &c.Sharing)
}
func (c *Console) openHost(ctx context.Context, origin string, dst **SharingHost) error {
	dir := filepath.Join(c.State, "sharing")
	src := sharing.Source{
		Root: func(ctx context.Context, id string) (root *os.Root, err error) {
			err = c.sharingGate(ctx, func(check context.Context) error {
				var e error
				if c.Roles != nil && c.Roles.desktop {
					name, err := c.localSpacePath(check, id)
					if err != nil {
						return sharing.ErrPath
					}
					root, e = os.OpenRoot(name)
				} else {
					root, e = c.spaceRoot(check, id)
				}
				return e
			})
			return
		},
		DirectoryVersion: func(ctx context.Context, id, name string) (result string) {
			_ = c.sharingGate(ctx, func(check context.Context) error {
				result = c.Manager.ShareDirectoryVersion(check, id, name)
				return nil
			})
			return
		},
	}
	vault, e := sharing.Open(dir, src)
	if e != nil {
		return e
	}
	connector, e := tunnel.Open(ctx, tunnel.Config{Dir: filepath.Join(dir, "tunnel"), ClientID: os.Getenv("SYNCCAT_CLOUDFLARE_CLIENT_ID"), AdminOrigin: origin, Public: vault.Public(), Scope: sharing.Scope})
	if e != nil {
		vault.Close()
		return e
	}
	*dst = &SharingHost{console: c, store: vault, tunnel: connector, origin: origin, remote: make(map[string]string)}
	return nil
}
func (h *SharingHost) Close() { _ = h.store.Close() }
func (h *SharingHost) Run(ctx context.Context) {
	var tasks sync.WaitGroup
	tasks.Go(func() { h.store.Run(ctx) })
	tasks.Go(func() { h.tunnel.Run(ctx) })
	if h.credentials != nil {
		tasks.Go(func() { h.servePeers(ctx) })
	}
	tasks.Wait()
}
func ownerKey(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }

func readSharing(w http.ResponseWriter, r *http.Request) (SharingRequest, bool) {
	var q SharingRequest
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	dec.DisallowUnknownFields()
	if kind != "application/json" || dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF || q.Space == "" || len(q.Space) > 256 || strings.ContainsAny(q.Space, "/\\\x00") {
		consoleError(w, 400, sharing.ErrInput)
		return q, false
	}
	return q, true
}
func (h *SharingHost) handle(ctx context.Context, q SharingRequest, owner, redirect string) (SharingResult, error) {
	var out SharingResult
	verified := owner != ""
	if q.Tunnel != nil && q.Op != "tunnel" {
		return out, sharing.ErrInput
	}
	if q.Op == "tunnel" {
		if !verified || q.Tunnel == nil {
			return out, sharing.ErrVerify
		}
		if _, e := h.store.Do(ctx, sharing.Command{Space: q.Space, Op: "status"}, true); e != nil {
			return out, e
		}
		switch q.Tunnel.Op {
		case "assign", "unassign", "publish", "status":
		default:
			return out, sharing.ErrDenied
		}
		q.Tunnel.Space = q.Space
		t, e := h.tunnel.Command(owner, redirect, *q.Tunnel)
		if q.Tunnel.Op != "status" {
			h.store.AuditControl(q.Space, q.Tunnel.Op, e == nil)
		}
		if e != nil {
			return out, e
		}
		out.Tunnel = t
		q.Command = sharing.Command{Space: q.Space, Op: "status"}
	} else if verified {
		out.Tunnel, _ = h.tunnel.Command(owner, redirect, tunnel.Request{Op: "status"})
	} else {
		out.Tunnel = h.tunnel.PublicStatus()
	}
	view, e := h.store.Do(ctx, q.Command, verified)
	if e != nil {
		if !q.Inspect() {
			h.store.AuditControl(q.Space, q.Op, false)
		}
		return SharingResult{}, e
	}
	out.Tunnel = out.Tunnel.ForSpace(q.Space)
	out.View = view
	return out, nil
}
func sharingResponse(w http.ResponseWriter, result SharingResult, e error) {
	if e == nil {
		writeJSON(w, http.StatusOK, result)
		return
	}
	code := http.StatusBadRequest
	switch {
	case errors.Is(e, sharing.ErrVerify):
		code = http.StatusPreconditionRequired
	case errors.Is(e, sharing.ErrDenied):
		code = http.StatusForbidden
	case errors.Is(e, sharing.ErrConflict), errors.Is(e, sharing.ErrChanged):
		code = http.StatusConflict
	case errors.Is(e, sharing.ErrStore):
		code = http.StatusServiceUnavailable
	}
	consoleError(w, code, e)
}
func (a *webAdmin) registerSharing(mux *http.ServeMux, c *Console) {
	mux.HandleFunc("POST /api/console/node-tunnel", func(w http.ResponseWriter, r *http.Request) {
		var q tunnel.Request
		if !readTunnel(w, r, &q) {
			return
		}
		h, done := c.host()
		defer done()
		if h == nil {
			consoleError(w, 403, sharing.ErrDenied)
			return
		}
		owner := ""
		if a.auth.verified(cookie(r)) {
			owner = "web:" + ownerKey(cookie(r))
		}
		origin := h.origin
		if isLocalHost(r) {
			scheme := "http"
			if secureRequest(r) {
				scheme = "https"
			}
			origin = scheme + "://" + r.Host
		}
		if q.Op == "bridge-callback" && (r.Header.Get("Origin") != strings.TrimSuffix(origin, "/") || !strings.HasPrefix(origin, "https://")) {
			consoleError(w, http.StatusForbidden, sharing.ErrDenied)
			return
		}
		v, e := h.nodeTunnel(q, owner, tunnel.WebCallback(origin))
		sharingResponse(w, v, e)
	})
	mux.HandleFunc("POST /api/console/sharing", func(w http.ResponseWriter, r *http.Request) {
		q, ok := readSharing(w, r)
		if !ok {
			return
		}
		session := cookie(r)
		if q.Device != "" && c.Roles != nil {
			c.Roles.remote(w, r, q, session, a.auth.verified(session))
			return
		}
		h, release := c.host()
		defer release()
		if h == nil {
			consoleError(w, 403, errors.New("请先在设置中切换为服务节点。"))
			return
		}
		owner := ""
		if a.auth.verified(session) {
			owner = "web:" + ownerKey(session)
		}
		if owner == "" && q.Op != "status" {
			consoleError(w, http.StatusPreconditionRequired, sharing.ErrVerify)
			return
		}
		// Existing grants can still be reviewed and withdrawn if Web file
		// access is hidden or the access database is unavailable. Do not
		// reveal current files, or accept new paths through a crafted POST.
		mode, accessErr := c.accessMode(r.Context(), q.Space)
		hidden := accessErr != nil || mode != "read" && mode != "write"
		if hidden {
			switch q.Op {
			case "files", "directories", "share", "restore", "purge", "empty":
				consoleError(w, http.StatusForbidden, errors.New("此空间未开放网页文件访问。"))
				return
			case "ai":
				q.NoNewGrants = true
			}
		}
		origin := h.origin
		if isLocalHost(r) {
			scheme := "http"
			if secureRequest(r) {
				scheme = "https"
			}
			origin = scheme + "://" + r.Host
		}
		result, e := h.handle(r.Context(), q, owner, tunnel.WebCallback(origin))
		if hidden {
			result.WebFilesHidden = true
			result.Entries, result.Trash, result.TrashVersion = nil, nil, ""
		}
		sharingResponse(w, result, e)
	})
	mux.HandleFunc("GET /api/console/sharing/file", func(w http.ResponseWriter, r *http.Request) {
		h, release := c.host()
		defer release()
		if h == nil {
			consoleError(w, 503, sharing.ErrStore)
			return
		}
		q := r.URL.Query()
		space := q.Get("space")
		if !c.requireFileAccess(r.Context(), w, space, false) {
			return
		}
		if !a.auth.verified(cookie(r)) {
			consoleError(w, http.StatusPreconditionRequired, sharing.ErrVerify)
			return
		}
		file, entry, e := h.store.OwnerFile(r.Context(), space, q.Get("path"), q.Get("version"), func(context.Context) bool { return a.auth.verified(cookie(r)) })
		if e != nil {
			consoleError(w, 404, sharing.ErrPath)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(entry.Path)}))
		http.ServeContent(w, r, filepath.Base(entry.Path), time.UnixMilli(entry.Modified), file)
	})
}

func readTunnel(w http.ResponseWriter, r *http.Request, q *tunnel.Request) bool {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	d.DisallowUnknownFields()
	if kind != "application/json" || d.Decode(q) != nil || d.Decode(new(any)) != io.EOF {
		consoleError(w, 400, sharing.ErrInput)
		return false
	}
	return true
}
func (h *SharingHost) nodeTunnel(q tunnel.Request, owner, redirect string) (SharingResult, error) {
	var v SharingResult
	if owner == "" {
		if q.Op != "status" {
			return v, sharing.ErrVerify
		}
		v.Tunnel = h.tunnel.PublicStatus()
		return v, nil
	}
	switch q.Op {
	case "status", "authorize", "save-oauth", "bridge-callback", "create-node", "manual-node", "cancel", "start", "stop", "discard", "check":
	default:
		return v, sharing.ErrDenied
	}
	var e error
	v.Admin = true
	v.Tunnel, e = h.tunnel.Command(owner, redirect, q)
	return v, e
}
