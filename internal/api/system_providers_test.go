package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/MoranWeissman/sharko/internal/providers"
)

// V2-cleanup-55.5: GET /api/v1/providers must report the configured prefix.
// providerDisplay() has always computed (type, region, prefix), but the
// response JSON only carried type/region/status — prefix appeared solely in
// a warn log. The UI no longer depends on this endpoint for prefix (it
// hydrates from GET /connections since PR #446), but the endpoint should be
// honest for other API consumers.
//
// v4.2.1 (RC-420, finding 3): configured_provider is the cluster-login store
// (the one whose health gives the status), so the prefix comes from that
// store's config.
func TestGetProviders_ReportsPrefix(t *testing.T) {
	srv := newTestServer()
	installCredProvider(srv, healthTestStubCredProvider{}, nil, &providers.ClusterTestProviderConfig{
		Type:   "aws-sm",
		Region: "eu-west-1",
		Prefix: "clusters/",
	})

	req := httptest.NewRequest("GET", "/api/v1/providers", nil)
	w := httptest.NewRecorder()
	srv.handleGetProviders(w, req)

	if w.Code != 200 {
		t.Fatalf("expected status 200, got %d", w.Code)
	}

	var body struct {
		ConfiguredProvider map[string]interface{} `json:"configured_provider"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.ConfiguredProvider == nil {
		t.Fatal("expected configured_provider in response, got nil")
	}

	if got := body.ConfiguredProvider["prefix"]; got != "clusters/" {
		t.Errorf("expected prefix=%q in response, got %v", "clusters/", got)
	}
	if got := body.ConfiguredProvider["type"]; got != "aws-sm" {
		t.Errorf("expected type=aws-sm, got %v", got)
	}
	if got := body.ConfiguredProvider["region"]; got != "eu-west-1" {
		t.Errorf("expected region=eu-west-1, got %v", got)
	}
	// healthTestStubCredProvider.HealthCheck returns nil → connected.
	if got := body.ConfiguredProvider["status"]; got != "connected" {
		t.Errorf("expected status=connected, got %v", got)
	}
}

// A cluster-test-only install has no addon-secret config, so prefix falls
// back to empty — the key must still be present (empty string), never absent,
// so consumers get a stable shape.
func TestGetProviders_PrefixKeyPresentWhenEmpty(t *testing.T) {
	srv := newTestServer()
	installCredProvider(srv, healthTestStubCredProvider{}, nil, &providers.ClusterTestProviderConfig{Type: "k8s-secrets"})

	req := httptest.NewRequest("GET", "/api/v1/providers", nil)
	w := httptest.NewRecorder()
	srv.handleGetProviders(w, req)

	if w.Code != 200 {
		t.Fatalf("expected status 200, got %d", w.Code)
	}

	var body struct {
		ConfiguredProvider map[string]interface{} `json:"configured_provider"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.ConfiguredProvider == nil {
		t.Fatal("expected configured_provider in response, got nil")
	}

	prefix, present := body.ConfiguredProvider["prefix"]
	if !present {
		t.Fatal("expected prefix key to be present in configured_provider")
	}
	if prefix != "" {
		t.Errorf("expected empty prefix for cluster-test-only install, got %v", prefix)
	}
	if got := body.ConfiguredProvider["type"]; got != "k8s-secrets" {
		t.Errorf("expected type=k8s-secrets (cluster-test fallback), got %v", got)
	}
}

// V3-P1.1: GET /api/v1/providers must report addon_secret_status when the
// addon-secret backend is missing or invalid (e.g., "argocd" which is rejected
// by NewAddonSecretProvider). The UI uses this to require an explicit addon-
// secret backend choice when the user picks "argocd" for cluster-credentials.
func TestGetProviders_AddonSecretStatus_OK(t *testing.T) {
	srv := newTestServer()
	installCredProvider(srv, healthTestStubCredProvider{}, &providers.AddonSecretProviderConfig{
		Type:   "aws-sm",
		Region: "us-east-1",
	}, nil)

	req := httptest.NewRequest("GET", "/api/v1/providers", nil)
	w := httptest.NewRecorder()
	srv.handleGetProviders(w, req)

	if w.Code != 200 {
		t.Fatalf("expected status 200, got %d", w.Code)
	}

	var body struct {
		ConfiguredProvider map[string]interface{} `json:"configured_provider"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}

	// When addon-secret backend is valid, addon_secret_status is "ok" (or absent
	// — the response omits it when status is ok to reduce noise).
	status, present := body.ConfiguredProvider["addon_secret_status"]
	if present && status != "ok" {
		t.Errorf("expected addon_secret_status absent or ok, got %v", status)
	}
}

func TestGetProviders_AddonSecretStatus_Missing(t *testing.T) {
	srv := newTestServer()
	installCredProvider(srv, healthTestStubCredProvider{}, &providers.AddonSecretProviderConfig{
		Type: "", // no addon-secret backend configured
	}, nil)

	req := httptest.NewRequest("GET", "/api/v1/providers", nil)
	w := httptest.NewRecorder()
	srv.handleGetProviders(w, req)

	if w.Code != 200 {
		t.Fatalf("expected status 200, got %d", w.Code)
	}

	var body struct {
		ConfiguredProvider map[string]interface{} `json:"configured_provider"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}

	status := body.ConfiguredProvider["addon_secret_status"]
	if status != "missing" {
		t.Errorf("expected addon_secret_status=missing when Type is empty, got %v", status)
	}
	message := body.ConfiguredProvider["addon_secret_message"]
	if message == nil || message == "" {
		t.Error("expected non-empty addon_secret_message when status=missing")
	}
}

func TestGetProviders_AddonSecretStatus_InvalidArgoCD(t *testing.T) {
	srv := newTestServer()
	installCredProvider(srv, healthTestStubCredProvider{}, &providers.AddonSecretProviderConfig{
		Type: "argocd", // rejected by NewAddonSecretProvider
	}, nil)

	req := httptest.NewRequest("GET", "/api/v1/providers", nil)
	w := httptest.NewRecorder()
	srv.handleGetProviders(w, req)

	if w.Code != 200 {
		t.Fatalf("expected status 200, got %d", w.Code)
	}

	var body struct {
		ConfiguredProvider map[string]interface{} `json:"configured_provider"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}

	status := body.ConfiguredProvider["addon_secret_status"]
	if status != "invalid_argocd" {
		t.Errorf("expected addon_secret_status=invalid_argocd when Type=argocd, got %v", status)
	}
	message := body.ConfiguredProvider["addon_secret_message"]
	if message == nil || message == "" {
		t.Error("expected non-empty addon_secret_message when status=invalid_argocd")
	}
}

// TestGetProviders_NameAndStatusAreTheSameStore (v4.2.1, RC-420 finding 3):
// cluster logins on Kubernetes Secrets, addon secrets on AWS. The page used to
// say "AWS Secrets Manager, Connected" — the name from the AWS setting, the
// status from a check on the Kubernetes store; AWS was never checked. Now
// configured_provider names the store that was checked, and the AWS store is
// reported on its own, with no "connected" claim.
//
// Break-test: put s.providerDisplay() back as the name source in
// handleGetProviders and the type comes back as "aws-sm" beside a status
// that was measured on k8s-secrets.
func TestGetProviders_NameAndStatusAreTheSameStore(t *testing.T) {
	srv := newTestServer()
	installCredProvider(srv, healthTestStubCredProvider{},
		&providers.AddonSecretProviderConfig{Type: "aws-sm", Region: "eu-west-1", Prefix: "addons/"},
		&providers.ClusterTestProviderConfig{Type: "k8s-secrets", Namespace: "sharko"})

	w := httptest.NewRecorder()
	srv.handleGetProviders(w, httptest.NewRequest("GET", "/api/v1/providers", nil))
	var body struct {
		ConfiguredProvider  map[string]interface{} `json:"configured_provider"`
		AddonSecretProvider map[string]interface{} `json:"addon_secret_provider"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	cp := body.ConfiguredProvider
	if cp["type"] != "k8s-secrets" || cp["status"] != "connected" {
		t.Fatalf("configured_provider = type %v status %v, want k8s-secrets connected (the store that was checked)", cp["type"], cp["status"])
	}
	if cp["region"] != "" || cp["prefix"] != "" {
		t.Errorf("configured_provider carries region %v prefix %v from the AWS add-on setting; want empty for k8s-secrets", cp["region"], cp["prefix"])
	}
	as := body.AddonSecretProvider
	if as == nil {
		t.Fatal("addon_secret_provider missing; the add-on secret store must be reported on its own")
	}
	if as["type"] != "aws-sm" || as["region"] != "eu-west-1" || as["prefix"] != "addons/" {
		t.Errorf("addon_secret_provider = %v, want aws-sm / eu-west-1 / addons/", as)
	}
	if _, claimsHealth := as["status"]; claimsHealth {
		t.Error("addon_secret_provider claims a status, but that store is not checked on this endpoint")
	}
}

// With no cluster-login type set, an install on the in-cluster auto-default
// reads ArgoCD's own cluster Secrets; the name says so.
func TestGetProviders_AutoDefaultArgoCDIsNamed(t *testing.T) {
	srv := newTestServer()
	installCredProvider(srv, &providers.ArgoCDProvider{}, nil, &providers.ClusterTestProviderConfig{})
	got := srv.clusterLoginTypeForTest()
	if got != "argocd" {
		t.Fatalf("cluster-login type = %q, want argocd", got)
	}
}

// Nothing chosen at all: configured_provider and addon_secret_provider are
// both null (the shape the e2e ai_test pins).
func TestGetProviders_NothingChosenIsNull(t *testing.T) {
	srv := newTestServer()
	w := httptest.NewRecorder()
	srv.handleGetProviders(w, httptest.NewRequest("GET", "/api/v1/providers", nil))
	var body map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["configured_provider"] != nil || body["addon_secret_provider"] != nil {
		t.Fatalf("with nothing chosen: %v, want both null", body)
	}
}

func (s *Server) clusterLoginTypeForTest() string {
	typ, _, _ := s.clusterLoginDisplay()
	return typ
}
