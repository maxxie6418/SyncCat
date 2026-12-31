package webadmin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"synccat/agent/internal/sharing"
)

// A transport is scoped to one device and one space. The HTTP client never
// follows a redirect with an admin password, document body or device id.
type sharingClient struct {
	space, device, nonce, route string
	areaID                      string
	member                      func(context.Context) bool
	client                      *http.Client
}

func (d *SharingDesk) connect(ctx context.Context, space, device string) (*sharingClient, error) {
	t, route, e := d.console.peerTransport(ctx, space, device)
	if e != nil {
		return nil, e
	}
	member := func(ctx context.Context) bool {
		return d.console.sharingGate(ctx, func(check context.Context) error {
			if !d.console.Manager.SharingMember(check, space, device) {
				return sharing.ErrDenied
			}
			return nil
		}) == nil
	}
	return &sharingClient{space: space, device: device, nonce: d.sessionID(deskKey(space, device)), route: route, member: member, client: &http.Client{
		Transport: t, Timeout: 10 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}
func (c *sharingClient) close() { c.client.CloseIdleConnections() }
func (c *sharingClient) call(ctx context.Context, method, endpoint string, body io.Reader, size int64) (*http.Response, error) {
	// An idle connection may have outlived the space binding. Recheck
	// membership locally as well as on the server before transferring bytes.
	if c.member == nil || !c.member(ctx) {
		return nil, sharing.ErrDenied
	}
	req, e := http.NewRequestWithContext(ctx, method, sharingPeerOrigin+endpoint, body)
	if e != nil {
		return nil, sharing.ErrInput
	}
	if size == 0 && method == http.MethodPut {
		req.Body = http.NoBody
	}
	req.ContentLength = size
	req.Header.Set(spaceHeader, base64.RawURLEncoding.EncodeToString([]byte(c.space)))
	if endpoint == "/sharing/v1/control" {
		req.Header.Set(sessionHeader, c.nonce)
	} else if c.areaID != "" {
		req.Header.Set(sharing.AreaHeader, c.areaID)
	}
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, e := c.client.Do(req)
	if e != nil {
		return nil, errSharingOffline
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusInsufficientStorage:
		return nil, sharing.ErrQuota
	case http.StatusConflict:
		return nil, sharing.ErrConflict
	case http.StatusPreconditionRequired:
		return nil, sharing.ErrVerify
	case http.StatusNotFound:
		return nil, sharing.ErrDenied
	case http.StatusForbidden:
		if endpoint != "/sharing/v1/control" {
			return nil, sharing.ErrDenied
		}
	}
	var problem struct {
		Error string `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 2048)).Decode(&problem) == nil && problem.Error != "" && len(problem.Error) < 512 {
		return nil, errors.New(problem.Error)
	}
	return nil, sharing.ErrDenied
}
func peerDecode(resp *http.Response, dest any) error {
	defer resp.Body.Close()
	reader := io.LimitReader(resp.Body, 16<<20)
	dec := json.NewDecoder(reader)
	if dec.Decode(dest) != nil || dec.Decode(new(any)) != io.EOF {
		return sharing.ErrDenied
	}
	return nil
}
func (c *sharingClient) control(ctx context.Context, q SharingRequest) (SharingResult, error) {
	var result SharingResult
	if c.device != q.Device || q.Space != c.space {
		return result, sharing.ErrDenied
	}
	b, e := json.Marshal(q)
	if e != nil {
		return result, sharing.ErrInput
	}
	resp, e := c.call(ctx, "POST", "/sharing/v1/control", bytes.NewReader(b), int64(len(b)))
	if e != nil {
		return result, e
	}
	if e = peerDecode(resp, &result); e != nil || result.Space != c.space {
		return SharingResult{}, sharing.ErrDenied
	}
	result.Device, result.Route, result.Local, result.Offline, result.Pending = c.device, c.route, nil, false, ""
	result.Delivery, result.PendingLink = "", ""
	if result.Read == nil {
		result.Read = []string{}
	}
	if result.Tunnel.Host != "" && strings.ContainsAny(result.Tunnel.Host, "\\/@?#:") {
		return SharingResult{}, sharing.ErrDenied
	}
	return result, nil
}
func (c *sharingClient) Manifest(ctx context.Context) (sharing.Manifest, error) {
	var m sharing.Manifest
	resp, e := c.call(ctx, "GET", "/sharing/v1/files", nil, 0)
	if e != nil {
		return m, e
	}
	e = peerDecode(resp, &m)
	if e == nil {
		c.areaID = m.AreaID
	}
	return m, e
}
func fileEndpoint(v sharing.Entry) string {
	return "/sharing/v1/files?" + url.Values{"path": {v.Path}, "version": {v.Version}}.Encode()
}
func (c *sharingClient) Fetch(ctx context.Context, v sharing.Entry) (io.ReadCloser, error) {
	resp, e := c.call(ctx, "GET", fileEndpoint(v), nil, 0)
	if e != nil {
		return nil, e
	}
	if resp.ContentLength != v.Size || resp.Header.Get("X-SyncCat-Version") != v.Version {
		resp.Body.Close()
		return nil, sharing.ErrDenied
	}
	return resp.Body, nil
}
func (c *sharingClient) Push(ctx context.Context, v sharing.Entry, body io.Reader) (sharing.Entry, error) {
	resp, e := c.call(ctx, "PUT", fileEndpoint(v), body, v.Size)
	var out sharing.Entry
	if e != nil {
		return out, e
	}
	e = peerDecode(resp, &out)
	return out, e
}
func (c *sharingClient) Move(ctx context.Context, v sharing.Entry, to string) (sharing.Entry, error) {
	var out sharing.Entry
	resp, e := c.call(ctx, "POST", fileEndpoint(v)+"&to="+url.QueryEscape(to), nil, 0)
	if e != nil {
		return out, e
	}
	e = peerDecode(resp, &out)
	return out, e
}
func (c *sharingClient) Delete(ctx context.Context, v sharing.Entry) error {
	resp, e := c.call(ctx, "DELETE", fileEndpoint(v), nil, 0)
	if e != nil {
		return e
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return sharing.ErrDenied
	}
	return nil
}
