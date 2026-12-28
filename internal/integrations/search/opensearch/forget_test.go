package opensearch

import (
	"net/http/httptest"
	"testing"

	"github.com/ghrushneshr25/querion/internal/config"
)

func TestRefreshAWSProfilesEvictsTiedClient(t *testing.T) {
	mock := newMockOpenSearch()
	srv := httptest.NewServer(mock)
	defer srv.Close()

	p := osProfile("os-aws", srv.URL, false, config.AuthTypeNone)
	p.ID = "c-aws"
	p.Credentials.Profile = "aws-profile"
	cfg := &config.Config{Profiles: []config.Profile{p}}
	cfg.Normalize()
	p = cfg.Profiles[0]

	mgr := NewManager(nil)
	defer mgr.Close()
	if _, err := mgr.clientFor(&p); err != nil {
		t.Fatal(err)
	}
	if got := mgr.RefreshAWSProfiles([]string{"other-profile"}); len(got) != 0 {
		t.Fatalf("unrelated AWS profile refreshed %v", got)
	}
	if got := mgr.RefreshAWSProfiles([]string{"aws-profile"}); len(got) != 1 || got[0] != "os-aws" {
		t.Fatalf("refreshed profiles = %v, want [os-aws]", got)
	}
	mgr.mu.Lock()
	remaining := len(mgr.clients)
	mgr.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("cached clients after AWS refresh = %d, want 0", remaining)
	}
}

func TestForgetProfilesEvictsCachedClientAndCapabilities(t *testing.T) {
	mock := newMockOpenSearch()
	srv := httptest.NewServer(mock)
	defer srv.Close()

	p := osProfile("os", srv.URL, false, config.AuthTypeNone)
	p.ID = "c1"
	cfg := &config.Config{Profiles: []config.Profile{p}}
	cfg.Normalize()
	p = cfg.Profiles[0]

	mgr := NewManager(nil)
	defer mgr.Close()

	first, err := mgr.clientFor(&p)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := config.ProfileFingerprint(p)
	if err != nil {
		t.Fatal(err)
	}
	key := profileKey(&p)
	mgr.mu.Lock()
	mgr.caps[key] = capabilityCache{fingerprint: fp}
	mgr.mu.Unlock()

	updated := p
	updated.Credentials.Password = "new-password"
	mgr.ForgetProfiles(&p, &updated)

	mgr.mu.Lock()
	clientCount := len(mgr.clients)
	capCount := len(mgr.caps)
	mgr.mu.Unlock()
	if clientCount != 0 || capCount != 0 {
		t.Fatalf("cached state not evicted: clients=%d caps=%d", clientCount, capCount)
	}

	second, err := mgr.clientFor(&updated)
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("expected a new client after profile refresh")
	}
}
