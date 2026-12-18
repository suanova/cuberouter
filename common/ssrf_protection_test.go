package common

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSSRFProtectionRejectsLiteralPrivateAndReservedIPs(t *testing.T) {
	protection := &SSRFProtection{
		AllowPrivateIp:   false,
		DomainFilterMode: false,
		IpFilterMode:     false,
	}

	tests := []string{
		"127.0.0.1",
		"10.0.0.1",
		"169.254.169.254",
		"fc00::1",
		"::ffff:127.0.0.1",
	}
	for _, host := range tests {
		t.Run(host, func(t *testing.T) {
			require.Error(t, protection.ValidateNetworkTarget(host, 80))
		})
	}
}

func TestSSRFProtectionAllowsPrivateIPWhenExplicitlyEnabled(t *testing.T) {
	protection := &SSRFProtection{
		AllowPrivateIp:   true,
		DomainFilterMode: false,
		IpFilterMode:     false,
	}

	require.NoError(t, protection.ValidateNetworkTarget("10.0.0.1", 80))
}

func TestSSRFProtectionRejectsResolvedPrivateIP(t *testing.T) {
	protection := &SSRFProtection{
		AllowPrivateIp:         false,
		DomainFilterMode:       false,
		IpFilterMode:           false,
		ApplyIPFilterForDomain: true,
	}

	require.NoError(t, protection.ValidateNetworkTarget("example.com", 80))
	require.Error(t, protection.ValidateResolvedIP("example.com", net.ParseIP("169.254.169.254")))
}

func TestNewSSRFProtectionFromFetchSettingParsesPortRanges(t *testing.T) {
	protection, err := NewSSRFProtectionFromFetchSetting(false, false, false, nil, nil, []string{"80", "8000-8001"}, true)
	require.NoError(t, err)

	require.NoError(t, protection.ValidateNetworkTarget("example.com", 8001))
	require.Error(t, protection.ValidateNetworkTarget("example.com", 9000))
}

func TestValidateURLContextHonorsCanceledContext(t *testing.T) {
	protection, err := NewSSRFProtectionFromFetchSetting(false, false, false, nil, nil, []string{"80", "443"}, true)
	require.NoError(t, err)
	previousLookup := lookupIPAddr
	t.Cleanup(func() { lookupIPAddr = previousLookup })
	lookupStarted := make(chan struct{})
	lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		close(lookupStarted)
		<-ctx.Done()
		return nil, ctx.Err()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err = protection.ValidateURLContext(ctx, "https://example.com/a.png")
	<-lookupStarted
	require.Error(t, err)
	assert.Contains(t, err.Error(), "context deadline exceeded")
}

func TestValidateURLAppliesIPPolicyToResolvedDomain(t *testing.T) {
	protection, err := NewSSRFProtectionFromFetchSetting(false, false, false, nil, nil, []string{"80", "443"}, true)
	require.NoError(t, err)
	previousLookup := lookupIPAddr
	t.Cleanup(func() { lookupIPAddr = previousLookup })

	var resolvedHost string
	lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		resolvedHost = host
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	err = protection.ValidateURLContext(context.Background(), "http://example.test/asset.png")
	require.Error(t, err)
	assert.Equal(t, "example.test", resolvedHost)

	lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	require.NoError(t, protection.ValidateURLContext(context.Background(), "https://example.test/asset.png"))
}
