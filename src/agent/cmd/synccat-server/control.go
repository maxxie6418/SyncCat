//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"synccat/agent/internal/syncthing"
)

const controlHelp = `ctl [--socket PATH] COMMAND
  health | status
  pairing open | pairing close
  device add DEVICE_ID | device confirm DEVICE_ID | device remove DEVICE_ID
  device address DEVICE_ID tcp://HOST:PORT
  space add DIRECTORY
  space accept FOLDER_ID DEVICE_ID DIRECTORY
  space share FOLDER_ID DEVICE_ID | space unshare FOLDER_ID DEVICE_ID
  space scan FOLDER_ID | space remove FOLDER_ID
`

type reply struct {
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

func control(args []string) error {
	flags := flag.NewFlagSet("ctl", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(flags.Output(), controlHelp) }
	socket := flags.String("socket", defaultSocket, "local control socket")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() == 0 {
		return errors.New("请使用 synccat-server ctl --help 查看命令。")
	}
	body, err := json.Marshal(flags.Args())
	if err != nil {
		return err
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	client := &http.Client{
		Timeout: 24 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", *socket)
		}},
	}
	res, err := client.Post("http://localhost/control", "application/json", bytes.NewReader(body))
	if err != nil {
		return errors.New("无法连接容器管理端，请查看容器状态和日志。")
	}
	defer res.Body.Close()
	var response struct {
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	if err := json.NewDecoder(res.Body).Decode(&response); err != nil {
		return err
	}
	if response.Error != "" {
		return errors.New(response.Error)
	}
	var output bytes.Buffer
	if err := json.Indent(&output, response.Result, "", "  "); err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, output.String())
	return err
}

func newControlHandler(manager *syncthing.Manager, spaces string, port uint16) http.Handler {
	// The desktop invokes Manager serially. Apply the same rule to concurrent CLI requests.
	gate := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /control", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		encoder := json.NewEncoder(w)
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		var args []string
		if err := decoder.Decode(&args); err != nil || decoder.Decode(new(any)) != io.EOF {
			_ = encoder.Encode(reply{Error: "无效的容器管理命令。"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 22*time.Second)
		defer cancel()
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-ctx.Done():
			_ = encoder.Encode(reply{Error: "管理服务繁忙，请重试。"})
			return
		}
		result, err := execute(ctx, manager, spaces, port, args)
		if err != nil {
			_ = encoder.Encode(reply{Error: err.Error()})
			return
		}
		_ = encoder.Encode(reply{Result: result})
	})
	return mux
}

func execute(ctx context.Context, manager *syncthing.Manager, spaces string, port uint16, args []string) (any, error) {
	switch {
	case len(args) == 1 && args[0] == "health":
		if err := manager.Health(ctx); err != nil {
			return nil, err
		}
		dialer := net.Dialer{Timeout: time.Second}
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))))
		if err != nil {
			return nil, errors.New("原生同步端口尚未就绪。")
		}
		_ = conn.Close()
		return "ready", nil
	case len(args) == 1 && args[0] == "status":
		return manager.Snapshot(ctx), nil
	case len(args) == 2 && args[0] == "pairing" && (args[1] == "open" || args[1] == "close"):
		return manager.Action(ctx, syncthing.Request{Action: args[1] + "_pairing"})
	case len(args) == 3 && args[0] == "device" && (args[1] == "add" || args[1] == "confirm" || args[1] == "remove"):
		return manager.Action(ctx, syncthing.Request{Action: args[1] + "_device", DeviceID: args[2]})
	case len(args) == 4 && args[0] == "device" && args[1] == "address":
		return setAddress(ctx, manager, args[2], args[3])
	case len(args) == 3 && args[0] == "space":
		switch args[1] {
		case "add":
			path, err := prepareDirectory(spaces, args[2])
			if err != nil {
				return nil, err
			}
			return manager.Action(ctx, syncthing.Request{Action: "add_space", Path: path})
		case "scan":
			return manager.Action(ctx, syncthing.Request{Action: "scan", ID: args[2]})
		case "remove":
			return manager.Action(ctx, syncthing.Request{Action: "remove_space", ID: args[2]})
		}
	case len(args) == 4 && args[0] == "space" && (args[1] == "share" || args[1] == "unshare"):
		action := "share_space"
		if args[1] == "unshare" {
			action = "stop_sharing"
		}
		return manager.Action(ctx, syncthing.Request{Action: action, ID: args[2], DeviceID: args[3]})
	case len(args) == 5 && args[0] == "space" && args[1] == "accept":
		path, err := prepareDirectory(spaces, args[4])
		if err != nil {
			return nil, err
		}
		return manager.Action(ctx, syncthing.Request{Action: "accept_space", ID: args[2], DeviceID: args[3], Path: path})
	}
	return nil, errors.New("管理命令或参数无效。请使用 synccat-server ctl --help 查看用法。")
}

func setAddress(ctx context.Context, manager *syncthing.Manager, device, address string) (syncthing.Snapshot, error) {
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "tcp" && parsed.Scheme != "quic") || parsed.User != nil ||
		parsed.Hostname() == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return syncthing.Snapshot{}, errors.New("请输入有效的 tcp://主机:端口 或 quic://主机:端口。")
	}
	if port, err := strconv.ParseUint(parsed.Port(), 10, 16); err != nil || port == 0 {
		return syncthing.Snapshot{}, errors.New("同步地址需要明确端口。")
	}
	id, err := manager.DeviceID(device)
	if err != nil {
		return syncthing.Snapshot{}, err
	}
	if _, _, err := manager.PeerRouting(ctx, id); err != nil {
		return syncthing.Snapshot{}, err
	}
	if err := manager.WritePeerRouting(ctx, id, []string{parsed.String(), "dynamic"}, nil); err != nil {
		return syncthing.Snapshot{}, err
	}
	return manager.Snapshot(ctx), nil
}

func prepareDirectory(spaces, name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.TrimSpace(name) != name ||
		strings.ContainsAny(name, "/\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", errors.New("请填一个目录名，可使用引号包含空格。")
	}
	root, err := os.OpenRoot(spaces)
	if err != nil {
		return "", errors.New("空间卷不可用。")
	}
	defer root.Close()
	if err := root.Mkdir(name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", errors.New("无法创建空间目录。")
	}
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() {
		return "", errors.New("空间目录必须是文件卷中的普通目录。")
	}
	return filepath.Join(spaces, name), nil
}
