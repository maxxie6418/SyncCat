package syncthing

import (
	"context"
	"errors"
	"net/url"
	"strconv"
)

type RateLimits struct {
	Upload   int `json:"maxSendKbps"`
	Download int `json:"maxRecvKbps"`
}

func (rates RateLimits) valid() bool {
	return rates.Upload >= 0 && rates.Upload <= 100000000 && rates.Download >= 0 && rates.Download <= 100000000
}

type PeerPolicy struct {
	Address string `json:"address"`
	RateLimits
}

func (m *Manager) TransferLimits(ctx context.Context, device string, update *RateLimits) (RateLimits, error) {
	var rates RateLimits
	if state, _ := m.status(ctx); state != "ready" {
		return rates, errUnavailable
	}
	endpoint := "config/options"
	if device != "" {
		id, err := m.DeviceID(device)
		if err != nil {
			return rates, err
		}
		endpoint = "config/devices/" + url.PathEscape(id)
	}
	if update != nil {
		if !update.valid() {
			return rates, errors.New("请输入有效的收发限速。")
		}
		if err := m.prepareNetwork(ctx); err != nil {
			return rates, err
		}
		if err := m.rest(ctx, "PATCH", endpoint, update, nil); err != nil {
			return rates, err
		}
	}
	err := m.rest(ctx, "GET", endpoint, nil, &rates)
	return rates, err
}

func (m *Manager) ServicePeerPolicy(ctx context.Context, device string, update *PeerPolicy) (PeerPolicy, error) {
	var policy PeerPolicy
	if state, _ := m.status(ctx); state != "ready" {
		return policy, errUnavailable
	}
	id, err := m.DeviceID(device)
	if err != nil {
		return policy, err
	}
	endpoint := "config/devices/" + url.PathEscape(id)
	if update != nil {
		if !update.RateLimits.valid() {
			return policy, errors.New("请输入有效的收发限速。")
		}
		addresses, err := ServiceAddresses(update.Address)
		if err != nil {
			return policy, err
		}
		if err := m.prepareNetwork(ctx); err != nil {
			return policy, err
		}
		body := struct {
			Addresses []string `json:"addresses"`
			RateLimits
		}{addresses, update.RateLimits}
		if err := m.rest(ctx, "PATCH", endpoint, body, nil); err != nil {
			return policy, err
		}
	}
	var current struct {
		Addresses []string `json:"addresses"`
		RateLimits
	}
	if err := m.rest(ctx, "GET", endpoint, nil, &current); err != nil {
		return policy, err
	}
	for _, address := range current.Addresses {
		if address != "dynamic" {
			policy.Address = address
			break
		}
	}
	policy.RateLimits = current.RateLimits
	return policy, nil
}

func ServiceAddresses(address string) ([]string, error) {
	if address == "" {
		return []string{"dynamic"}, nil
	}
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "tcp" && parsed.Scheme != "quic") || parsed.User != nil ||
		parsed.Hostname() == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return nil, errors.New("请输入有效的 tcp://主机:端口 或 quic://主机:端口。")
	}
	if port, err := strconv.ParseUint(parsed.Port(), 10, 16); err != nil || port == 0 {
		return nil, errors.New("同步地址需要明确端口。")
	}
	return []string{parsed.String(), "dynamic"}, nil
}
