package shareinvite

import (
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/base64"
	"encoding/json"
)

// The invitation public key is pinned in the link. A fresh reply key lives
// only for the lifetime of one request. Neither the link nor the PIN is
// visible in Syncthing's config, events, or pending folder records.
var inviteKEM = hpke.DHKEM(ecdh.X25519())

type envelopeContext struct {
	Action   string
	From, To string // authenticated isolated Syncthing identities
	ID       string // random folder offer ID
}

func (c envelopeContext) context() []byte {
	return []byte("SyncCat/invite/2\x00" + c.Action + "\x00" + c.From + "\x00" + c.To + "\x00" + c.ID)
}

func (c envelopeContext) seal(public []byte, message any) (string, error) {
	key, err := inviteKEM.NewPublicKey(public)
	if err != nil {
		return "", errProof
	}
	raw, err := json.Marshal(message)
	if err != nil {
		return "", errProof
	}
	data, err := hpke.Seal(key, hpke.HKDFSHA256(), hpke.AES256GCM(), c.context(), raw)
	if err != nil || len(data) > 6000 {
		return "", errProof
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func (c envelopeContext) open(key hpke.PrivateKey, label string, message any) error {
	if len(label) > 8000 {
		return errProof
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(label)
	if err != nil {
		return errProof
	}
	raw, err := hpke.Open(key, hpke.HKDFSHA256(), hpke.AES256GCM(), c.context(), data)
	if err != nil || json.Unmarshal(raw, message) != nil {
		return errProof
	}
	return nil
}

type offerRequest struct {
	Action   string
	ReplyKey []byte
	Proof    claim
}

type offerReply struct {
	Info  Info
	Error string
}
