package syncthing

import (
	"context"
	"errors"
	"net/url"
)

const (
	modeTwoWay  = "sendreceive"
	modeSend    = "sendonly"
	modeReceive = "receiveonly"
)

var errSpaceMode = errors.New("此同步模式不受支持。")

func supportedMode(mode string) bool {
	return mode == modeTwoWay || mode == modeSend || mode == modeReceive
}

func (m *Manager) setSpaceMode(ctx context.Context, space Space, mode string) error {
	if !supportedMode(mode) || !supportedMode(space.Mode) {
		return errSpaceMode
	}
	if space.MarkerName == pendingMarker {
		return errMarkerPending
	}
	if mode == space.Mode {
		return nil
	}
	if mode == modeReceive || space.Mode == modeReceive {
		return errors.New("只接收模式在加入空间时确定。请保留原文件，解除后用新建或空目录重新加入。")
	}
	return m.rest(ctx, "PATCH", "config/folders/"+url.PathEscape(space.ID), map[string]string{"type": mode}, nil)
}
