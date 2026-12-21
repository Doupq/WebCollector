package netguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

func fakeResolver(values ...string) Resolver {
	return resolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
		result := make([]net.IPAddr, 0, len(values))
		for _, value := range values {
			result = append(result, net.IPAddr{IP: net.ParseIP(value)})
		}
		return result, nil
	})
}

func TestValidateURLRejectsNonPublicLiteralAddresses(t *testing.T) {
	addresses := []string{
		"http://localhost/",
		"http://127.0.0.1/",
		"http://10.0.0.1/",
		"http://172.16.0.1/",
		"http://192.168.1.1/",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/",
		"http://224.0.0.1/",
		"http://0.0.0.0/",
		"http://[::1]/",
		"http://[::]/",
		"http://[fc00::1]/",
		"http://[fe80::1]/",
		"http://[ff02::1]/",
		"http://[2001:db8::1]/",
		"http://[::ffff:127.0.0.1]/",
	}
	for _, rawURL := range addresses {
		t.Run(rawURL, func(t *testing.T) {
			if err := validateURL(context.Background(), rawURL, fakeResolver()); !errors.Is(err, ErrUnsafeAddress) {
				t.Fatalf("expected ErrUnsafeAddress, got %v", err)
			}
		})
	}
}

func TestValidateURLAllowsPublicIPAddresses(t *testing.T) {
	for _, rawURL := range []string{
		"https://8.8.8.8/",
		"https://[2001:4860:4860::8888]/",
	} {
		if err := validateURL(context.Background(), rawURL, fakeResolver()); err != nil {
			t.Errorf("expected public URL %q to pass, got %v", rawURL, err)
		}
	}
}

func TestValidateURLRejectsDNSWithAnyNonPublicAnswer(t *testing.T) {
	err := validateURL(context.Background(), "https://mixed.example/path", fakeResolver("8.8.8.8", "192.168.1.2"))
	if !errors.Is(err, ErrUnsafeAddress) {
		t.Fatalf("expected mixed DNS answer to be rejected, got %v", err)
	}
}

func TestValidateURLRejectsDNSFailureAndEmptyAnswer(t *testing.T) {
	failed := resolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
		return nil, errors.New("DNS unavailable")
	})
	if err := validateURL(context.Background(), "https://missing.example/", failed); err == nil {
		t.Fatal("expected DNS failure to reject URL")
	}
	if err := validateURL(context.Background(), "https://empty.example/", fakeResolver()); err == nil {
		t.Fatal("expected empty DNS answer to reject URL")
	}
}

func TestValidateURLRejectsUnsafeSchemesCredentialsAndPorts(t *testing.T) {
	for _, rawURL := range []string{
		"file:///etc/passwd",
		"ftp://example.com/file",
		"https://user:pass@example.com/",
		"https://example.com:99999/",
		"https://example.com:0/",
	} {
		if err := validateURL(context.Background(), rawURL, fakeResolver("8.8.8.8")); err == nil {
			t.Errorf("expected URL %q to be rejected", rawURL)
		}
	}
}

func TestHTTPClientRedirectPolicyRejectsPrivateTarget(t *testing.T) {
	client := NewHTTPClient(time.Second)
	if client.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("HTTP client must not use environment proxies")
	}
	request, err := http.NewRequest(http.MethodGet, "http://127.0.0.1/private", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckRedirect(request, []*http.Request{{}}); !errors.Is(err, ErrUnsafeAddress) {
		t.Fatalf("expected private redirect to be rejected, got %v", err)
	}
}

func TestIsPublicRejectsSpecialPurposeRanges(t *testing.T) {
	for _, value := range []string{
		"100.64.0.1", "192.0.2.1", "198.18.0.1", "203.0.113.1",
		"2001:db8::1", "2002::1", "64:ff9b::a00:1",
	} {
		if isPublic(netip.MustParseAddr(value)) {
			t.Errorf("special-purpose address %s was accepted", value)
		}
	}
}


func TestIsPublicRejectsIANAIPv6SpecialPurposeRanges(t *testing.T) {
	for _, value := range []string{
		"2001::1",       // IETF protocol assignments
		"2001:1::1",     // Port Control Protocol anycast
		"2001:20::1",    // ORCHIDv2
		"2001:30::1",    // Drone Remote ID
		"2001:db8::1",   // Documentation
		"2002::1",       // 6to4
		"3fff::1",       // Documentation
		"64:ff9b::a00:1", // IPv4/IPv6 translation
		"64:ff9b:1::1",  // Local-use translation
	} {
		if isPublic(netip.MustParseAddr(value)) {
			t.Errorf("IANA special-purpose IPv6 address %s was accepted", value)
		}
	}
}

func TestIsPublicRejectsAdditionalIPv4SpecialPurposeRanges(t *testing.T) {
	for _, value := range []string{
		"192.0.0.1",
		"192.88.99.1",
		"198.18.0.1",
		"198.51.100.1",
		"203.0.113.1",
		"240.0.0.1",
	} {
		if isPublic(netip.MustParseAddr(value)) {
			t.Errorf("special-purpose IPv4 address %s was accepted", value)
		}
	}
}
