package kube

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleKubeconfig = `
apiVersion: v1
kind: Config
current-context: alpha
contexts:
- name: alpha
  context:
    cluster: alpha
    user: tester
- name: beta
  context:
    cluster: beta
    user: tester
clusters:
- name: alpha
  cluster:
    server: https://alpha.example:6443
- name: beta
  cluster:
    server: https://beta.example:6443
users:
- name: tester
  user:
    token: fake
`

func TestLoadRESTConfigUsesContextOverride(t *testing.T) {
	path := writeKubeconfig(t)

	cfg, info, err := LoadRESTConfig(Options{Kubeconfig: path, Context: "beta"})
	if err != nil {
		t.Fatal(err)
	}
	if info.Context != "beta" {
		t.Fatalf("context = %q, want beta", info.Context)
	}
	if cfg.Host != "https://beta.example:6443" || info.Server != cfg.Host {
		t.Fatalf("server cfg=%q info=%q", cfg.Host, info.Server)
	}
	if info.InCluster || info.Kubeconfig != path {
		t.Fatalf("cluster info = %+v", info)
	}
}

func TestLoadRESTConfigDefaultContext(t *testing.T) {
	path := writeKubeconfig(t)
	_, info, err := LoadRESTConfig(Options{Kubeconfig: path})
	if err != nil {
		t.Fatal(err)
	}
	if info.Context != "alpha" {
		t.Fatalf("context = %q, want alpha", info.Context)
	}
}

func TestLoadRESTConfigMissingExplicitPath(t *testing.T) {
	_, _, err := LoadRESTConfig(Options{Kubeconfig: filepath.Join(t.TempDir(), "missing")})
	if err == nil {
		t.Fatal("expected error for missing explicit kubeconfig")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("error %q", err)
	}
}

func TestLoadRESTConfigWithoutFileIsNotInCluster(t *testing.T) {
	// Point KUBECONFIG at a missing file. An empty value falls through to
	// ~/.kube/config, and the home directory is cached by client-go, so
	// this test must not rely on HOME.
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))
	_, _, err := LoadRESTConfig(Options{})
	if err == nil {
		t.Fatal("expected error when no kubeconfig and no in-cluster config")
	}
	if !strings.Contains(err.Error(), "in-cluster") {
		t.Fatalf("error %q", err)
	}
}

func TestNewClientsetSetsUserAgent(t *testing.T) {
	path := writeKubeconfig(t)
	cfg, _, err := LoadRESTConfig(Options{Kubeconfig: path})
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClientset(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if client == nil {
		t.Fatal("nil client")
	}
	if cfg.UserAgent != "" {
		t.Fatalf("LoadRESTConfig mutated UserAgent to %q", cfg.UserAgent)
	}
}

func writeKubeconfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte(sampleKubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
