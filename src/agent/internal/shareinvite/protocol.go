package shareinvite

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"synccat/agent/internal/syncthing"
)

const apiPath = "/api/invite/v1/"

type endpoint struct {
	Origin     string `json:"origin"`
	Pinned     bool   `json:"pinned,omitempty"`
	viaTailnet bool   // only the actual inspect connection, never part of the link
}

type link struct {
	Version   int        `json:"version"`
	Issuer    string     `json:"issuer"`
	Token     string     `json:"token"`
	Endpoints []endpoint `json:"endpoints"`
}

type claim struct {
	Token       string `json:"token"`
	Device      string `json:"device,omitempty"`
	Certificate []byte `json:"certificate,omitempty"`
	Signature   []byte `json:"signature,omitempty"`
	Password    string `json:"password,omitempty"`
}

func (c claim) proof(issuer string) []byte {
	return []byte("SyncCat F70 v1\x00" + issuer + "\x00" + c.Token + "\x00" + c.Device)
}

func (c *claim) sign(issuer string, certificate tls.Certificate) error {
	signer, ok := certificate.PrivateKey.(crypto.Signer)
	if !ok {
		return errProof
	}
	var data []byte
	var opts crypto.SignerOpts
	switch signer.Public().(type) {
	case ed25519.PublicKey:
		data, opts = c.proof(issuer), crypto.Hash(0)
	case *ecdsa.PublicKey, *rsa.PublicKey:
		digest := sha256.Sum256(c.proof(issuer))
		data, opts = digest[:], crypto.SHA256
	default:
		return errProof
	}
	signature, err := signer.Sign(rand.Reader, data, opts)
	if err != nil {
		return errProof
	}
	c.Signature = signature
	return nil
}

func (c claim) verify(issuer string) (string, error) {
	if len(c.Device) != 63 || strings.ToUpper(c.Device) != c.Device || c.Device == issuer || !syncthing.CertificateMatchesDevice(c.Certificate, c.Device) {
		return "", errProof
	}
	certificate, err := x509.ParseCertificate(c.Certificate)
	if err != nil {
		return "", errProof
	}
	var algorithm x509.SignatureAlgorithm
	switch certificate.PublicKey.(type) {
	case ed25519.PublicKey:
		algorithm = x509.PureEd25519
	case *ecdsa.PublicKey:
		algorithm = x509.ECDSAWithSHA256
	case *rsa.PublicKey:
		algorithm = x509.SHA256WithRSA
	default:
		return "", errProof
	}
	if certificate.CheckSignature(algorithm, c.proof(issuer), c.Signature) != nil {
		return "", errProof
	}
	return strings.ToUpper(c.Device), nil
}

func decodeToken(token string) ([32]byte, bool) {
	value, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(value) != 32 {
		return [32]byte{}, false
	}
	return sha256.Sum256(value), true
}

func parseLink(input string) (link, error) {
	fail := errors.New("请输入有效的 SyncCat 空间邀请链接。")
	raw := strings.TrimSpace(input)
	if len(raw) > maxCode+1024 {
		return link{}, fail
	}
	var code string
	if strings.HasPrefix(raw, prefix) {
		code = strings.TrimPrefix(raw, prefix)
	} else if parsed, err := url.Parse(raw); err == nil && parsed.Scheme == "https" && parsed.Host != "" {
		values, err := url.ParseQuery(parsed.Fragment)
		if err != nil || len(values) != 1 {
			return link{}, fail
		}
		code = values.Get("join")
		if code == "" {
			code = values.Get("invite")
		}
	}
	if len(code) == 0 || len(code) > maxCode {
		return link{}, fail
	}
	decoded, err := base64.RawURLEncoding.DecodeString(code)
	var parsed link
	if err != nil || json.Unmarshal(decoded, &parsed) != nil || parsed.Version != 1 ||
		len(parsed.Endpoints) == 0 || len(parsed.Endpoints) > 8 || len(parsed.Issuer) != 63 {
		return link{}, fail
	}
	for _, address := range parsed.Endpoints {
		if !address.valid() {
			return link{}, fail
		}
	}
	if _, ok := decodeToken(parsed.Token); !ok {
		return link{}, fail
	}
	return parsed, nil
}

var (
	tailnetV4 = netip.MustParsePrefix("100.64.0.0/10")
	tailnetV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

func isTailnet(ip netip.Addr) bool { return tailnetV4.Contains(ip.Unmap()) || tailnetV6.Contains(ip) }

func permittedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && ip.Zone() == ""
}

func (e endpoint) ip() netip.Addr {
	host, err := url.Parse(e.Origin)
	if err != nil {
		return netip.Addr{}
	}
	ip, _ := netip.ParseAddr(host.Hostname())
	return ip
}

func (e endpoint) valid() bool {
	u, err := url.Parse(e.Origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || len(e.Origin) > 300 {
		return false
	}
	ip := e.ip()
	if ip.IsValid() && !permittedIP(ip) {
		return false
	}
	if strings.EqualFold(u.Hostname(), "localhost") || strings.HasSuffix(strings.ToLower(u.Hostname()), ".localhost") {
		return false
	}
	return !e.Pinned || ip.IsValid() && (ip.IsPrivate() || isTailnet(ip)) && u.Port() != ""
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	action, ok := strings.CutPrefix(r.URL.Path, apiPath)
	if !ok || (action != "inspect" && action != "claim") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var req claim
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if media != "application/json" || decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	token, ok := decodeToken(req.Token)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	ip, _ := netip.ParseAddrPort(r.RemoteAddr)
	tailPeer := netip.Addr{}
	if r.Context().Value(tailnetListener{}) == true {
		if !isTailnet(ip.Addr()) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		tailPeer = ip.Addr().Unmap()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
	defer cancel()
	info, err := s.redeem(ctx, token, action, req, tailPeer)
	switch {
	case err == nil:
		_ = json.NewEncoder(w).Encode(info)
	case errors.Is(err, errExpired):
		w.WriteHeader(http.StatusNotFound)
	case errors.Is(err, errPassword):
		w.WriteHeader(http.StatusUnauthorized)
	case errors.Is(err, errProof):
		w.WriteHeader(http.StatusForbidden)
	case errors.Is(err, errUsed):
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, errLimited):
		w.WriteHeader(http.StatusTooManyRequests)
	default:
		w.WriteHeader(http.StatusServiceUnavailable)
	}
}

type remoteInvite struct {
	link           link
	dial           func(context.Context, string, string) (net.Conn, error)
	capture        func(context.Context, netip.Addr) context.Context
	usedTailnet    *atomic.Bool
	requireTailnet bool
}

func (s *Service) remote(ctx context.Context, input string) (remoteInvite, error) {
	link, err := parseLink(input)
	if err != nil {
		return remoteInvite{}, err
	}
	remote := remoteInvite{link: link}
	if s.tailnet.Dialer != nil {
		err = s.Local(ctx, func() error {
			remote.dial = s.tailnet.Dialer(ctx)
			if remote.dial != nil && s.tailnet.Capture != nil {
				for _, e := range link.Endpoints {
					if e.Pinned && isTailnet(e.ip()) {
						remote.capture = s.tailnet.Capture(ctx, false)
						break
					}
				}
			}
			return nil
		})
	}
	return remote, err
}

func (r remoteInvite) call(ctx context.Context, action string, proof claim) (Info, endpoint, error) {
	proof.Token = r.link.Token
	for _, address := range r.link.Endpoints {
		r.usedTailnet = new(atomic.Bool)
		info, err := r.exchange(ctx, address, action, proof)
		if !errors.Is(err, errNetwork) {
			address.viaTailnet = r.usedTailnet.Load()
			return info, address, err
		}
	}
	return Info{}, endpoint{}, errNetwork
}

func (r remoteInvite) claim(ctx context.Context, address endpoint, proof claim) (Info, error) {
	if address.Pinned && isTailnet(address.ip()) {
		r.requireTailnet = address.viaTailnet
		if !address.viaTailnet {
			r.dial = nil
		}
	}
	return r.exchange(ctx, address, "claim", proof)
}

func (r remoteInvite) dialAddress(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errNetwork
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, errNetwork
	}
	for _, ip := range addrs {
		if !permittedIP(ip) {
			continue
		}
		target := net.JoinHostPort(ip.String(), port)
		if isTailnet(ip) && r.dial != nil {
			if connection, err := r.dial(ctx, network, target); err == nil {
				if r.capture != nil {
					peer, err := netip.ParseAddrPort(connection.RemoteAddr().String())
					if err != nil || peer.Addr().Unmap() != ip.Unmap() {
						_ = connection.Close()
						return nil, errNetwork
					}
				}
				if r.usedTailnet != nil {
					r.usedTailnet.Store(true)
				}
				return connection, nil
			}
		}
		if r.requireTailnet {
			continue
		}
		dialer := net.Dialer{Timeout: 1100 * time.Millisecond}
		if connection, err := dialer.DialContext(ctx, network, target); err == nil {
			return connection, nil
		}
	}
	return nil, errNetwork
}

func (r remoteInvite) exchange(ctx context.Context, address endpoint, action string, proof claim) (Info, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if address.Pinned {
		// Direct private addresses have generated certificates whose fingerprint is the issuer ID.
		tlsConfig.InsecureSkipVerify = true
		tlsConfig.VerifyConnection = func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) != 1 || !syncthing.CertificateMatchesDevice(state.PeerCertificates[0].Raw, r.link.Issuer) {
				return errProof
			}
			return nil
		}
	}
	transport := &http.Transport{DialContext: r.dialAddress, TLSClientConfig: tlsConfig, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	timeout := 4 * time.Second
	if action == "claim" {
		timeout = 7 * time.Second
	}
	client := &http.Client{Transport: transport, Timeout: timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	body, err := json.Marshal(proof)
	if err != nil {
		return Info{}, errProof
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address.Origin+apiPath+action, bytes.NewReader(body))
	if err != nil {
		return Info{}, errNetwork
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return Info{}, errNetwork
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		var info Info
		if json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&info) != nil ||
			info.FolderID == "" || len(info.FolderID) > 128 || len(info.Label) > 512 ||
			info.Expires.IsZero() || (info.Mode != "sendreceive" && info.Mode != "receiveonly") {
			return Info{}, errProof
		}
		return info, nil
	case http.StatusNotFound:
		return Info{}, errExpired
	case http.StatusUnauthorized:
		return Info{}, errPassword
	case http.StatusForbidden:
		return Info{}, errProof
	case http.StatusConflict:
		return Info{}, errUsed
	case http.StatusTooManyRequests:
		return Info{}, errLimited
	default:
		return Info{}, errNetwork
	}
}
