package shareinvite

import (
	"errors"
	"testing"
)

func TestInvitationEnvelope(t *testing.T) {
	a, err := inviteKEM.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	b, err := inviteKEM.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	ctx := envelopeContext{"request", "B", "A", "request01"}
	r := offerRequest{"inspect", b.PublicKey().Bytes(), claim{Password: "0007", Token: "test-link", Certificate: make([]byte, 1024)}}
	label, err := ctx.seal(a.PublicKey().Bytes(), r)
	if err != nil {
		t.Fatal(err)
	}
	var msg offerRequest
	if ctx.open(a, label, &msg) != nil || msg.Proof.Token != r.Proof.Token || msg.Proof.Password != "0007" {
		t.Fatal("request lost")
	}
	for _, other := range []envelopeContext{{"request", "C", "A", ctx.ID}, {"request", "B", "C", ctx.ID}, {"request", "B", "A", "request02"}, {"reply", "B", "A", ctx.ID}} {
		if other.open(a, label, &msg) == nil {
			t.Fatal("wrong request context accepted")
		}
	}
	if ctx.open(b, label, &msg) == nil || ctx.open(a, label[:len(label)-16], &msg) == nil {
		t.Fatal("wrong recipient or incomplete offer accepted")
	}
	salt := []byte("test-record")
	digest, err := passwordHash("0007", salt)
	if err != nil {
		t.Fatal(err)
	}
	invite := &record{salt: salt, password: digest}
	for _, code := range []string{"0006", "0007"} {
		r.Proof.Password = code
		data, e := ctx.seal(a.PublicKey().Bytes(), r)
		if e != nil || ctx.open(a, data, &msg) != nil {
			t.Fatal("request failed")
		}
		e = invite.checkPassword(msg.Proof.Password, randomID())
		if code == "0006" && !errors.Is(e, errPassword) || code == "0007" && e != nil {
			t.Fatal("unexpected PIN result")
		}
		reply := envelopeContext{"reply", "A", "B", ctx.ID}
		encoded, e := reply.seal(msg.ReplyKey, offerReply{Info: Info{Label: "test"}})
		var result offerReply
		if e != nil || reply.open(b, encoded, &result) != nil || result.Info.Label != "test" {
			t.Fatal("reply failed")
		}
	}
}
