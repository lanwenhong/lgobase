package server

import (
	"errors"
	"net"
	"net/http"
	"strings"
)

var ErrInvalidProxyNetwork = errors.New("web/server: invalid trusted proxy network")

// ParseTrustedProxies parses CIDR networks and individual IP addresses. An
// empty list means no proxy is trusted.
func ParseTrustedProxies(values []string) ([]*net.IPNet, error) {
	result := make([]*net.IPNet, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if !strings.Contains(value, "/") {
			ip := net.ParseIP(value)
			if ip == nil {
				return nil, ErrInvalidProxyNetwork
			}
			bits := 128
			if ip.To4() != nil {
				bits = 32
				ip = ip.To4()
			}
			result = append(result, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			return nil, ErrInvalidProxyNetwork
		}
		result = append(result, network)
	}
	return result, nil
}

// ClientIP returns the direct peer address by default. Forwarded headers are
// considered only when the direct peer belongs to trustedProxies.
func ClientIP(request *http.Request, trustedProxies []*net.IPNet) string {
	if request == nil {
		return ""
	}
	peer := remoteIP(request.RemoteAddr)
	if peer == nil || !isTrusted(peer, trustedProxies) {
		return peerString(peer, request.RemoteAddr)
	}
	forwarded := request.Header.Get("X-Forwarded-For")
	parts := strings.Split(forwarded, ",")
	for index := len(parts) - 1; index >= 0; index-- {
		candidate := net.ParseIP(strings.TrimSpace(parts[index]))
		if candidate != nil && !isTrusted(candidate, trustedProxies) {
			return candidate.String()
		}
	}
	if candidate := net.ParseIP(strings.TrimSpace(request.Header.Get("X-Real-IP"))); candidate != nil {
		return candidate.String()
	}
	return peerString(peer, request.RemoteAddr)
}

func remoteIP(address string) net.IP {
	host, _, err := net.SplitHostPort(address)
	if err == nil {
		return net.ParseIP(host)
	}
	return net.ParseIP(address)
}

func peerString(ip net.IP, address string) string {
	if ip != nil {
		return ip.String()
	}
	return address
}

func isTrusted(ip net.IP, networks []*net.IPNet) bool {
	for _, network := range networks {
		if network != nil && network.Contains(ip) {
			return true
		}
	}
	return false
}
