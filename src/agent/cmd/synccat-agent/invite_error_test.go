package main

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"synccat/agent/internal/shareinvite"
)

func TestInviteErrorString(t *testing.T) {
	s := shareinvite.New(nil, make(chan struct{}, 1), "", "", shareinvite.Tailnet{})
	t.Cleanup(s.Close)
	_, err := s.Command(t.Context(), shareinvite.Request{Action: "inspect", Link: "synccat://join/private-fixture!", Password: "0007"})
	if err == nil {
		t.Fatal("invalid invitation was accepted")
	}
	var got map[string]any
	want := map[string]any{
		"error":         "请输入有效的 SyncCat 空间邀请链接。",
		"inviteFailure": map[string]any{"stage": "link", "reason": "invalid_link", "channel": "unknown"},
	}
	if json.Unmarshal([]byte(inviteError(err)), &got) != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("desktop error must contain only the safe message and classified invitation fields")
	}
	if inviteError(errors.New("普通错误")) != "普通错误" {
		t.Fatal("unclassified errors must remain plain strings")
	}
}
