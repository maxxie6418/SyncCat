package shareinvite

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

type tailnetListener struct{}

func (s *Service) invitationServer(ctx context.Context, pair tls.Certificate, tail bool) *http.Server {
	server := &http.Server{
		Handler: s, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}},
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context {
			return context.WithValue(context.Background(), tailnetListener{}, tail)
		},
	}
	if tail && s.tailnet.Capture != nil {
		capture := s.tailnet.Capture(ctx, true)
		server.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
			addr, _ := netip.ParseAddrPort(conn.RemoteAddr().String())
			return capture(ctx, addr.Addr())
		}
	}
	return server
}

func (s *Service) endpoints(ctx context.Context, pair tls.Certificate) ([]endpoint, error) {
	if s.spaces != "" {
		address := endpoint{Origin: strings.TrimSuffix(s.origin, "/")}
		if !address.valid() {
			return nil, errors.New("请先为 Docker 节点配置对端可访问的 HTTPS 管理地址，再复制邀请。")
		}
		return []endpoint{address}, nil
	}
	s.wireMu.Lock()
	defer s.wireMu.Unlock()
	if s.wire == nil {
		listener, err := net.Listen("tcp", ":0")
		if err != nil {
			return nil, errors.New("无法启动桌面局域网邀请入口。")
		}
		s.nativePort = strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
		s.wire = s.invitationServer(ctx, pair, false)
		go func(server *http.Server) { _ = server.ServeTLS(listener, "", "") }(s.wire)
	}
	var result []endpoint
	if s.tailnet.Listen != nil && s.tailWire == nil {
		if listener, addr, err := s.tailnet.Listen(ctx, s.nativePort); err == nil && listener != nil {
			s.tailAddr = addr
			s.tailWire = s.invitationServer(ctx, pair, true)
			go func(server *http.Server) {
				_ = server.ServeTLS(listener, "", "")
				s.wireMu.Lock()
				defer s.wireMu.Unlock()
				if s.tailWire == server {
					s.tailWire = nil
					s.tailAddr = netip.Addr{}
				}
			}(s.tailWire)
		}
	}
	if s.tailAddr.IsValid() {
		result = append(result, endpoint{Origin: "https://" + net.JoinHostPort(s.tailAddr.String(), s.nativePort), Pinned: true})
	}
	interfaces, _ := net.Interfaces()
	seen := make(map[netip.Addr]bool)
	for _, adapter := range interfaces {
		if adapter.Flags&net.FlagUp == 0 || adapter.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := adapter.Addrs()
		for _, raw := range addresses {
			network, err := netip.ParsePrefix(raw.String())
			if err != nil {
				continue
			}
			ip := network.Addr().Unmap()
			if !ip.IsPrivate() || !permittedIP(ip) || isTailnet(ip) || seen[ip] {
				continue
			}
			seen[ip] = true
			result = append(result, endpoint{Origin: "https://" + net.JoinHostPort(ip.String(), s.nativePort), Pinned: true})
			if len(result) == 8 {
				return result, nil
			}
		}
	}
	if len(result) == 0 {
		return nil, errors.New("当前没有可用于邀请的局域网或 Tailnet 地址。")
	}
	return result, nil
}
