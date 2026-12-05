// Package kube loads a Kubernetes client from kubeconfig or in-cluster config.
package kube

import (
	"fmt"
	"os"
	"path/filepath"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

const userAgent = "alwayson-learn"

// Options selects which kubeconfig and context to load.
type Options struct {
	Kubeconfig string
	Context    string
}

// Cluster is the connection identity written to the startup log.
// It never includes credentials.
type Cluster struct {
	Context    string
	Server     string
	Kubeconfig string
	InCluster  bool
}

// LoadRESTConfig builds a REST config from the local kubeconfig and selected
// context. An explicit kubeconfig path that is missing is an error. When no
// kubeconfig file can be found, it falls back to in-cluster config.
func LoadRESTConfig(opts Options) (*rest.Config, Cluster, error) {
	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	if opts.Kubeconfig != "" {
		loadingRules.ExplicitPath = opts.Kubeconfig
	}

	path, found, err := resolveKubeconfig(loadingRules)
	if err != nil {
		return nil, Cluster{}, err
	}
	if !found {
		cfg, inErr := rest.InClusterConfig()
		if inErr != nil {
			return nil, Cluster{}, fmt.Errorf("no kubeconfig found and in-cluster config is unavailable: %w", inErr)
		}
		return cfg, Cluster{Server: cfg.Host, InCluster: true}, nil
	}

	overrides := &clientcmd.ConfigOverrides{}
	if opts.Context != "" {
		overrides.CurrentContext = opts.Context
	}
	clientConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, overrides)
	cfg, err := clientConfig.ClientConfig()
	if err != nil {
		return nil, Cluster{}, fmt.Errorf("loading kubeconfig: %w", err)
	}

	info := Cluster{Kubeconfig: path, Server: cfg.Host, Context: opts.Context}
	if info.Context == "" {
		raw, rawErr := clientConfig.RawConfig()
		if rawErr != nil {
			return nil, Cluster{}, fmt.Errorf("reading kubeconfig: %w", rawErr)
		}
		info.Context = raw.CurrentContext
	}
	return cfg, info, nil
}

// NewClientset builds a typed clientset. The passed config is not modified.
func NewClientset(cfg *rest.Config) (kubernetes.Interface, error) {
	if cfg == nil {
		return nil, fmt.Errorf("creating kubernetes client: nil config")
	}
	copied := rest.CopyConfig(cfg)
	if copied.UserAgent == "" {
		copied.UserAgent = userAgent
	}
	cs, err := kubernetes.NewForConfig(copied)
	if err != nil {
		return nil, fmt.Errorf("creating kubernetes client: %w", err)
	}
	return cs, nil
}

// resolveKubeconfig reports the path that would be used and whether a file
// exists there. When KUBECONFIG is a list, the first existing path wins.
func resolveKubeconfig(rules *clientcmd.ClientConfigLoadingRules) (string, bool, error) {
	if rules.ExplicitPath != "" {
		_, err := os.Stat(rules.ExplicitPath)
		if err == nil {
			return rules.ExplicitPath, true, nil
		}
		if os.IsNotExist(err) {
			return rules.ExplicitPath, false, fmt.Errorf("kubeconfig %q not found", rules.ExplicitPath)
		}
		return rules.ExplicitPath, false, fmt.Errorf("stat kubeconfig %q: %w", rules.ExplicitPath, err)
	}

	if env := os.Getenv(clientcmd.RecommendedConfigPathEnvVar); env != "" {
		for _, p := range filepath.SplitList(env) {
			if p == "" {
				continue
			}
			if _, err := os.Stat(p); err == nil {
				return p, true, nil
			}
		}
		return env, false, nil
	}

	path := clientcmd.RecommendedHomeFile
	if _, err := os.Stat(path); err == nil {
		return path, true, nil
	}
	return path, false, nil
}
