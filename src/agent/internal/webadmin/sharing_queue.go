package webadmin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"synccat/agent/internal/sharing"
	"tailscale.com/atomicfile"
)

// Only the intention to revoke survives a restart. Neither the credential,
// URL, password nor an admin unlock may be serialized with it. A fresh admin
// verification and the original policy revision are required for delivery.
type pendingRevoke struct {
	Space, Device, RequestID string
	Revision                 int64
}

func (d *SharingDesk) revocationFile() string {
	return filepath.Join(d.console.State, "sharing-client", "revocations.json")
}

func (d *SharingDesk) loadRevocations() {
	if d.console.State == "" {
		return
	}
	b, e := os.ReadFile(d.revocationFile())
	var rows []pendingRevoke
	if e != nil || len(b) > 1<<20 || json.Unmarshal(b, &rows) != nil {
		return
	}
	for _, row := range rows {
		if len(row.Space) > 256 || row.Space == "" || len(row.Device) > 100 || row.Device == "" || strings.ContainsRune(row.Space+row.Device, 0) || row.Revision < 1 || len(row.RequestID) != 43 {
			continue
		}
		q := SharingRequest{Device: row.Device, Command: sharing.Command{Op: "revoke", Space: row.Space, RequestID: row.RequestID, Revision: row.Revision}}
		d.pending[deskKey(q.Space, q.Device)] = queuedControl{Request: q}
	}
}

// Caller holds d.mu.
func (d *SharingDesk) storeRevocations() error {
	if d.console.State == "" {
		return sharing.ErrStore
	}
	path := d.revocationFile()
	rows := []pendingRevoke{}
	for _, job := range d.pending {
		q := job.Request
		if q.Op == "revoke" {
			rows = append(rows, pendingRevoke{Space: q.Space, Device: q.Device, RequestID: q.RequestID, Revision: q.Revision})
		}
	}
	data, e := json.Marshal(rows)
	if e != nil || os.MkdirAll(filepath.Dir(path), 0700) != nil || atomicfile.WriteFile(path, data, 0600) != nil {
		return sharing.ErrStore
	}
	return nil
}

func (d *SharingDesk) dropLocked(key string) error {
	job := d.pending[key]
	delete(d.pending, key)
	if job.Request.Op == "revoke" {
		if e := d.storeRevocations(); e != nil {
			d.pending[key] = job
			return e
		}
	}
	delete(d.delivery, key)
	return nil
}

func (d *SharingDesk) withDelivery(key string, v *SharingResult) {
	v.Delivery = d.delivery[key]
	if job, exists := d.pending[key]; exists {
		v.Pending = job.Request.Op
		if !v.Admin || !d.unlocked[key].After(time.Now()) {
			v.Delivery = "请重新验证管理员后继续送达。"
		} else if job.Request.Op == "share" {
			v.PendingLink = job.Request.ID
		}
	}
}
