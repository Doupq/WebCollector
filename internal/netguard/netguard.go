package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var ErrUnsafeAddress = errors.New("URL resolves to a non-public network address")

type Resolver interface {
	LookupIPAddr(context.Context, string) ([]net.IPAddr, error)
}

type resolverFunc func(context.Context, string) ([]net.IPAddr, error)

func (f resolverFunc) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return f(ctx, host)
}

// ValidateURL permits only HTTP(S) URLs whose every resolved address is public.
func ValidateURL(ctx context.Context, rawURL string) error {
	return validateURL(ctx, rawURL, net.DefaultResolver)
}

func validateURL(ctx context.Context, rawURL string, resolver Resolver) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil || u.Host == "" ||
		(u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.Opaque != "" {
		return fmt.Errorf("%w: invalid HTTP(S) URL", ErrUnsafeAddress)
	}
	host := strings.TrimSuffix(strings.Trim(u.Hostname(), "[]"), ".")
	if host == "" || strings.Contains(host, "%") {
		return fmt.Errorf("%w: invalid host", ErrUnsafeAddress)
	}
	if port := u.Port(); port != "" {
		value, parseErr := strconv.Atoi(port)
		if parseErr != nil || value < 1 || value > 65535 {
			return fmt.Errorf("%w: invalid port", ErrUnsafeAddress)
		}
	}

	if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
		if !isPublic(ip) {
			return fmt.Errorf("%w: %s", ErrUnsafeAddress, ip)
		}
		return nil
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") ||
		strings.HasSuffix(strings.ToLower(host), ".local") || strings.HasSuffix(strings.ToLower(host), ".internal") {
		return fmt.Errorf("%w: local hostname %q", ErrUnsafeAddress, host)
	}

	addresses, err := resolver.LookupIPAddr(ctx, host)
	if err != nil || len(addresses) == 0 {
		if err == nil {
			err = errors.New("DNS returned no addresses")
		}
		return fmt.Errorf("resolve public host %q: %w", host, err)
	}
	for _, item := range addresses {
		ip, ok := netip.AddrFromSlice(item.IP)
		if !ok || !isPublic(ip) {
			return fmt.Errorf("%w: host %q resolved to %s", ErrUnsafeAddress, host, item.IP)
		}
	}
	return nil
}

func isPublic(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	if ip.Is4() {
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() ||
			ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
			return false
		}
		for _, prefix := range []string{
			"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24",
			"192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15",
			"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		} {
			if netip.MustParsePrefix(prefix).Contains(ip) {
				return false
			}
		}
		return true
	}
	if !ip.IsGlobalUnicast() || !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, prefix := range []string{
		"2001::/23", "2001:db8::/32", "2002::/16",
		"3fff::/20", "64:ff9b::/96", "64:ff9b:1::/48",
	} {
		if netip.MustParsePrefix(prefix).Contains(ip) {
			return false
		}
	}
	return true
}

// NewHTTPClient creates a client that pins each connection to a validated public
// DNS result, disables environment proxies, and validates every redirect target.
func NewHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if ip, parseErr := netip.ParseAddr(strings.Trim(host, "[]")); parseErr == nil {
				if !isPublic(ip) {
					return nil, fmt.Errorf("%w: %s", ErrUnsafeAddress, ip)
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			if err := validateURL(ctx, "http://"+net.JoinHostPort(host, port)+"/", net.DefaultResolver); err != nil {
				return nil, err
			}
			addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, item := range addresses {
				ip, ok := netip.AddrFromSlice(item.IP)
				if !ok || !isPublic(ip) {
					return nil, fmt.Errorf("%w: host %q resolved to %s", ErrUnsafeAddress, host, item.IP)
				}
				conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			if lastErr == nil {
				lastErr = errors.New("DNS returned no addresses")
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return ValidateURL(req.Context(), req.URL.String())
		},
	}
}
