package shareinvite

import (
	"sync"
	"time"
)

// A resume ID belongs to the original confirmation, never to the link. An
// interrupted claim may finish on that same device. A completed one cannot
// re-create a space, even when the receiver has since restarted or detached it.
type receipts struct {
	mu    sync.Mutex
	items map[[32]byte]receipt
}
type receipt struct {
	info  Info
	nonce string
	done  bool
}

func (r *receipts) get(packet link) receipt {
	token, _ := decodeToken(packet.Token)
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.items[token]
}

func (r *receipts) remember(packet link, info Info, now time.Time) {
	if packet.Version != 2 {
		return
	}
	token, _ := decodeToken(packet.Token)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items == nil {
		r.items = make(map[[32]byte]receipt)
	}
	for k, rec := range r.items {
		if !rec.info.Expires.After(now) {
			delete(r.items, k)
		}
	}
	if rec := r.items[token]; rec.nonce == "" {
		r.items[token] = receipt{info: info, nonce: randomID()}
	}
}

func (r *receipts) complete(packet link) {
	if packet.Version != 2 {
		return
	}
	token, _ := decodeToken(packet.Token)
	r.mu.Lock()
	defer r.mu.Unlock()
	if rec, ok := r.items[token]; ok {
		rec.done = true
		r.items[token] = rec
	}
}
