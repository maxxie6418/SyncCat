package syncthing

import (
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type networkInterface struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
}

type dataListener struct {
	Error        *string
	LANAddresses []string
}

func localInterfaces() ([]networkInterface, bool) {
	devices, err := net.Interfaces()
	if err != nil {
		return nil, false
	}
	complete := true
	var result []networkInterface
	for _, device := range devices {
		if device.Flags&net.FlagUp == 0 || device.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := device.Addrs()
		if err != nil {
			complete = false
			continue
		}
		entry := networkInterface{Name: device.Name}
		for _, address := range addresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err == nil && ip.IsGlobalUnicast() {
				entry.Addresses = append(entry.Addresses, ip.String())
			}
		}
		if len(entry.Addresses) > 0 {
			slices.Sort(entry.Addresses)
			result = append(result, entry)
		}
	}
	return result, complete
}

func listeningDataPorts(listeners map[string]dataListener) []string {
	var ports []string
	for _, listener := range listeners {
		if listener.Error != nil {
			continue
		}
		for _, address := range listener.LANAddresses {
			uri, err := url.Parse(address)
			if err != nil {
				continue
			}
			switch uri.Scheme {
			case "tcp", "tcp4", "tcp6", "quic", "quic4", "quic6":
				port, err := strconv.ParseUint(uri.Port(), 10, 16)
				if err == nil && port != 0 {
					ports = append(ports, strings.ToUpper(uri.Scheme)+" "+uri.Port())
				}
			}
		}
	}
	slices.Sort(ports)
	return slices.Compact(ports)
}
