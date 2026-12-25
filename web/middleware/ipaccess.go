package middleware

import (
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/lanwenhong/lgobase/web"
)

var ErrInvalidIPAccessConfig = errors.New("middleware: invalid IP access configuration")

// IPAccessConfig defines an IP allowlist and denylist. Deny entries take
// precedence. With a non-empty Allow list, an address must match an allow
// entry and must not match a deny entry.
type IPAccessConfig struct {
	Allow []string
	Deny  []string
	IP    func(*http.Request) net.IP
}

type ipAccessPolicy struct {
	allow []*net.IPNet
	deny  []*net.IPNet
	ip    func(*http.Request) net.IP
}

// NewIPAccess validates an IP access policy and returns middleware.
func NewIPAccess(config IPAccessConfig) (web.HandlerFunc, error) {
	policy, err := newIPAccessPolicy(config)
	if err != nil {
		return nil, err
	}
	return func(c *web.Context) {
		if c == nil || c.Request == nil {
			return
		}
		ip := policy.ip(c.Request)
		if !policy.allowed(ip) {
			_ = c.Error(http.StatusForbidden, "ip_denied", "request source is not allowed")
			c.Abort()
			return
		}
		c.Next()
	}, nil
}

// IPAccess is the convenient setup form. Invalid policies panic during setup.
func IPAccess(config IPAccessConfig) web.HandlerFunc {
	handler, err := NewIPAccess(config)
	if err != nil {
		panic(err)
	}
	return handler
}

func newIPAccessPolicy(config IPAccessConfig) (ipAccessPolicy, error) {
	allow, err := parseIPNetworks(config.Allow)
	if err != nil {
		return ipAccessPolicy{}, err
	}
	deny, err := parseIPNetworks(config.Deny)
	if err != nil {
		return ipAccessPolicy{}, err
	}
	if config.IP == nil {
		config.IP = directPeerIP
	}
	return ipAccessPolicy{allow: allow, deny: deny, ip: config.IP}, nil
}

func parseIPNetworks(values []string) ([]*net.IPNet, error) {
	result := make([]*net.IPNet, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if strings.Contains(value, "/") {
			_, network, err := net.ParseCIDR(value)
			if err != nil {
				return nil, ErrInvalidIPAccessConfig
			}
			result = append(result, network)
			continue
		}
		ip := net.ParseIP(value)
		if ip == nil {
			return nil, ErrInvalidIPAccessConfig
		}
		bits := 128
		if ipv4 := ip.To4(); ipv4 != nil {
			ip = ipv4
			bits = 32
		}
		result = append(result, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
	}
	return result, nil
}

func (p ipAccessPolicy) allowed(ip net.IP) bool {
	if ip == nil {
		return len(p.allow) == 0 && len(p.deny) == 0
	}
	for _, network := range p.deny {
		if network.Contains(ip) {
			return false
		}
	}
	if len(p.allow) == 0 {
		return true
	}
	for _, network := range p.allow {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func directPeerIP(request *http.Request) net.IP {
	if request == nil {
		return nil
	}
	remote := strings.TrimSpace(request.RemoteAddr)
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return net.ParseIP(host)
	}
	return net.ParseIP(remote)
}
