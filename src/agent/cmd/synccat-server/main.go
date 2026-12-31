//go:build linux

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"synccat/agent/internal/connectivity"
	"synccat/agent/internal/observe"
	"synccat/agent/internal/shareinvite"
	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
	"synccat/agent/internal/updatefeed"
	"synccat/agent/internal/webadmin"
)

var appVersion = "dev"
var updatePublicKey string
var engineVersion = "unlocked"

const defaultSocket = "/tmp/synccat/control.sock"
const defaultState = "/var/lib/synccat"

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Print("synccat-server serve | ctl\n" + controlHelp)
		return nil
	}
	switch args[0] {
	case "serve":
		return serve(args[1:])
	case "ctl":
		return control(args[1:])
	case "web-activation-status":
		return printActivationStatus()
	default:
		return errors.New("请使用 synccat-server --help 查看用法。")
	}
}

func serve(args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	binary := flags.String("engine", "/usr/local/bin/syncthing", "official Syncthing executable")
	state := flags.String("state", defaultState, "persistent application state")
	spaces := flags.String("spaces", "/spaces", "persistent sync folders")
	port := flags.Uint("port", 22001, "native TCP and UDP sync port")
	socket := flags.String("socket", defaultSocket, "local control socket")
	webListen := flags.String("web-listen", "", "Web management HTTP listen address")
	webAssets := flags.String("web-assets", "/usr/share/synccat/web", "built Web management interface")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *port < 1024 || *port > 65535 || !filepath.IsAbs(*socket) {
		return errors.New("请提供有效的绝对套接字路径和 1024–65535 范围内的同步端口。")
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	manager, err := syncthing.NewService(*binary, *state, *spaces, appVersion, engineVersion, uint16(*port))
	if err != nil {
		return err
	}
	defer manager.Close()
	if os.Getenv("SYNCCAT_NAS_STORAGE") == "1" {
		if err := manager.ConfigureNASStorage("/nas-spaces"); err != nil {
			log.Print(err)
		}
	}
	network := connectivity.New(*state)
	defer network.Close()
	manager.SetTailnetPathProbe(network.HasBridgeSession)
	manager.SetPeerRegistrationGuard(network.Forget)

	if err := os.MkdirAll(filepath.Dir(*socket), 0700); err != nil {
		return errors.New("无法创建本地管理目录。")
	}
	listener, err := net.Listen("unix", *socket)
	if err != nil {
		return errors.New("无法打开本地管理套接字。")
	}
	defer listener.Close()
	if err := os.Chmod(*socket, 0600); err != nil {
		return errors.New("无法限制本地管理套接字权限。")
	}

	// Manager state is shared by the Unix control socket and the Web overview.
	gate := make(chan struct{}, 1)
	gate <- struct{}{}
	var webServer *http.Server
	var console *webadmin.Console
	var background sync.WaitGroup
	var components backgroundState
	if *webListen != "" {
		observation := observe.New(*state, os.Getenv("SYNCCAT_OBSERVATION_OFF") == "1")
		defer observation.Close()
		network.ObserveBridgeChanges(observation.Bridge)
		network.ObserveRouteChanges(observation.Route)
		console = &webadmin.Console{Manager: manager, Tailnet: network, Observation: observation, State: *state, Gate: gate}
		console.UpdateFeed = updatefeed.Client{Version: appVersion, PublicKey: updatePublicKey}
		console.UpdateSocket = os.Getenv("SYNCCAT_UPDATE_SOCKET")
		console.Invites = shareinvite.New(manager, gate, os.Getenv("SYNCCAT_WEB_ORIGIN"), *spaces, shareinvite.Tailnet{
			Listen: network.ListenInvite, Dialer: network.InviteDialer, SyncPort: tailnet.InviteSyncPort(),
			Capture: network.CaptureInvite, Verify: network.VerifyInvite,
			Bind: func(ctx context.Context, manager *syncthing.Manager, device string, address netip.Addr, added bool) error {
				return network.BindInvite(ctx, manager, device, address, added)
			},
		})
		console.Invites.StartPeers(ctx, network)
		defer console.Invites.Close()
		activity, activityErr := webadmin.OpenActivity(*state)
		if activityErr != nil {
			log.Print("文件活动数据库初始化失败。")
		} else {
			defer activity.Close()
			console.Activity = activity
		}
		backups, backupErr := webadmin.NewBackups(ctx, console, "/backups", "/run/synccat-backup-secrets")
		if backupErr != nil {
			log.Print("备份任务配置无法读取。")
		} else {
			console.Backups = backups
			defer func() { cancel(); backups.Close() }()
		}
		if e := console.OpenSharing(ctx, os.Getenv("SYNCCAT_WEB_ORIGIN")); e != nil {
			log.Print("共享入口暂不可用，请核对服务节点存储和连接配置。")
		} else {
			defer console.Sharing.Close()
		}
		webServer, err = components.startWeb(ctx, *webListen, *webAssets, console)
		if errors.Is(err, webadmin.ErrActivationCode) {
			return fmt.Errorf("Web 管理端启动失败：%w", err)
		}
		if err != nil {
			log.Printf("Web 管理端启动失败：%s", err)
		} else {
			defer webServer.Close()
		}
	} else {
		log.Print("未启用 Web 管理端，备份调度、文件活动和网络采集均未启动。")
	}
	if err := manager.Start(ctx); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	network.Restore()
	<-gate
	defer func() { cancel(); background.Wait() }()
	background.Go(func() { connectivity.MaintainRoutes(ctx, manager, network, gate) })
	background.Go(func() { connectivity.MaintainIdentities(ctx, manager, network, gate) })
	components.start(ctx, console, &background)
	if console != nil && console.Sharing != nil && webServer != nil {
		background.Go(func() { console.Sharing.Run(ctx) })
	}

	server := &http.Server{
		Handler:           newControlHandler(manager, *spaces, uint16(*port), gate, network, func() any { return components.status(console) }),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      25 * time.Second,
		IdleTimeout:       5 * time.Second,
	}
	serving := make(chan error, 1)
	go func() { serving <- server.Serve(listener) }()
	log.Printf("SyncCat %s · Syncthing %s · TCP/UDP %d", appVersion, engineVersion, *port)

	result := waitForEngine(ctx, manager, gate, serving)
	cancel()
	shutdown, finish := context.WithTimeout(context.Background(), 15*time.Second)
	defer finish()
	if webServer != nil {
		if err := webServer.Shutdown(shutdown); err != nil {
			_ = webServer.Close()
		}
	}
	if err := server.Shutdown(shutdown); err != nil {
		_ = server.Close()
		return err
	}
	return result
}

func waitForEngine(ctx context.Context, manager *syncthing.Manager, gate chan struct{}, serving <-chan error) error {
	for {
		var done <-chan struct{}
		select {
		case gate <- struct{}{}:
			done = manager.Done()
			<-gate
		case <-ctx.Done():
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-serving:
			return err
		case <-done:
			select {
			case gate <- struct{}{}:
				current := manager.Done()
				<-gate
				if current == done {
					return errors.New("受管同步引擎已退出。")
				}
			case <-ctx.Done():
				return nil
			}
		}
	}
}
