package sharing

import (
	"context"
	"net/http"
	"path"
	"strconv"
	"time"
)

// AreaHeader pins a device file operation to the working area from the
// last authenticated manifest, including across an administrator reset.
const AreaHeader = "X-SyncCat-Area"

// DeviceFiles belongs to the private, mutually authenticated transport only.
// The caller checks the peer certificate and fresh, unencrypted membership.
// The manifest contains no ordinary files, sharing settings or credentials.
func (s *Service) DeviceFiles(w http.ResponseWriter, r *http.Request, space string, check func(context.Context) bool) {
	if check == nil || !check(r.Context()) {
		fail(w, ErrDenied)
		return
	}
	a := actor{space: space, device: check, areaID: r.Header.Get(AreaHeader)}
	query := r.URL.Query()
	name, version := query.Get("path"), query.Get("version")
	if (r.Method != http.MethodGet || name != "") && !isID(a.areaID) {
		fail(w, ErrDenied)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if name == "" {
			root, id, e := s.root(r.Context(), space)
			if e != nil {
				fail(w, ErrDenied)
				return
			}
			root.Close()
			s.mu.Lock()
			p, e := s.rule(space)
			var entries []Entry
			if e == nil && p.Root != "" && id != p.Root {
				e = ErrChanged
			}
			if e == nil && p.Created {
				entries, e = s.entries(space, false)
			}
			s.mu.Unlock()
			if e != nil {
				fail(w, e)
				return
			}
			reply(w, 200, Manifest{Ready: p.Created, Entries: entries, Limit: p.Limit, AreaID: p.AreaID})
			return
		}
		if version == "" {
			fail(w, ErrInput)
			return
		}
		f, v, e := s.read(r.Context(), a, Args{Area: "ai", Path: name, Version: version})
		if e != nil {
			fail(w, e)
			return
		}
		defer f.Close()
		attachment(w, name)
		w.Header().Set("X-SyncCat-Version", v.Version)
		w.Header().Set("Content-Length", strconv.FormatInt(v.Size, 10))
		http.ServeContent(w, r, path.Base(name), time.UnixMilli(v.Modified), f)
	case http.MethodPost:
		if r.ContentLength != 0 {
			fail(w, ErrInput)
			return
		}
		v, e := s.move(r.Context(), a, name, query.Get("to"), version)
		s.audit(space, "device-move", e == nil)
		if e != nil {
			fail(w, e)
			return
		}
		reply(w, 200, v)
	case http.MethodPut:
		if r.ContentLength < 0 {
			fail(w, ErrInput)
			return
		}
		v, e := s.put(r.Context(), a, name, version, r.ContentLength, r.Body, "")
		s.audit(space, "device-write", e == nil)
		if e != nil {
			fail(w, e)
			return
		}
		reply(w, 200, v)
	case http.MethodDelete:
		s.mu.Lock()
		p, e := s.actorPolicy(r.Context(), a, true)
		if e == nil {
			e = s.remove(p.Space, name, version)
		}
		s.mu.Unlock()
		s.audit(space, "device-delete", e == nil)
		if e != nil {
			fail(w, e)
			return
		}
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}

type Manifest struct {
	AreaID  string  `json:"areaId,omitempty"`
	Ready   bool    `json:"ready"`
	Entries []Entry `json:"entries"`
	Limit   int64   `json:"limit"`
}

// AuditControl only receives a small allow-list from the private adapters.
func (s *Service) AuditControl(space, op string, ok bool) {
	switch op {
	case "login", "logout", "authorize", "check-domain", "manual", "start", "stop", "create", "cancel", "discard", "callback", "revoke", "share", "ai", "invite", "unbind", "restore", "purge", "empty", "reset":
		s.audit(space, op, ok)
	}
}
