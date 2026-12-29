package validation

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/go-logr/logr"
	"k8s.io/client-go/kubernetes"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/homedir"
)

var alreadyTriedToConnect bool = false
var kubeconfig string

func init() {
	kubeconfig = os.Getenv("KUBECONFIG")
}

type K8SProvider struct {
	Dynamic   dynamic.Interface
	ClientSet kubernetes.Interface
}

type ClusterInfo struct {
	Context       string
	APIServerHost string
}

func getClient() (*K8SProvider, ClusterInfo, error) {
	var provider K8SProvider
	clusterInfo := ClusterInfo{}

	if !alreadyTriedToConnect {
		// ensure flag.String() is allocated only once to avoid resource exhaustion
		alreadyTriedToConnect = true

		configIsResolved := false
		contextName := ""
		// create the in-cluster config
		config, err := rest.InClusterConfig()
		if err == nil {
			configIsResolved = true
			contextName = "in-cluster"
		}

		// ...if that fails, create an out-of-cluster config based on KUBECONFIG env var
		if !configIsResolved {
			if len(kubeconfig) > 0 {
				config, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
				if err == nil {
					configIsResolved = true
					contextName = kubeContextName(kubeconfig)
				}
			}
		}

		// ...if that fails, create an out-of-cluster config based on ~/.kube/config file
		if !configIsResolved {
			if home := homedir.HomeDir(); home != "" {
				kubeconfig = filepath.Join(home, ".kube", "config")
			} else {
				kubeconfig = ""
			}

			config, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
			if err != nil {
				return nil, clusterInfo, err
			}
			contextName = kubeContextName(kubeconfig)
		}

		provider.Dynamic, err = dynamic.NewForConfig(config)
		if err != nil {
			return nil, clusterInfo, err
		}

		provider.ClientSet, err = kubernetes.NewForConfig(config)
		if err != nil {
			return nil, clusterInfo, err
		}
		clusterInfo = ClusterInfo{
			Context:       contextName,
			APIServerHost: sanitizeAPIServerHost(config.Host),
		}

	}
	return &provider, clusterInfo, nil
}

func kubeContextName(path string) string {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if path != "" {
		rules.ExplicitPath = path
	}
	config, err := rules.Load()
	if err != nil || config.CurrentContext == "" {
		return "unknown"
	}
	return config.CurrentContext
}

func sanitizeAPIServerHost(serverURL string) string {
	parsed, err := url.Parse(serverURL)
	if err != nil {
		return "unavailable"
	}
	host := parsed.Hostname()
	if host == "" {
		return "unavailable"
	}
	if port := parsed.Port(); port != "" {
		return net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

var builtInResourceTypes = []struct {
	kind string
	gvr  schema.GroupVersionResource
}{
	{common.KIND_POD, schema.GroupVersionResource{Group: "", Version: "v1", Resource: "pods"}},
	{common.KIND_DEPLOYMENT, schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}},
	{common.KIND_REPLICA_SET, schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "replicasets"}},
	{common.KIND_STATEFUL_SET, schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "statefulsets"}},
	{common.KIND_REPLICATION_CONTROLLER, schema.GroupVersionResource{Group: "", Version: "v1", Resource: "replicationcontrollers"}},
	{common.KIND_DAEMON_SET, schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "daemonsets"}},
	{common.KIND_JOB, schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}},
	{common.KIND_CRON_JOB, schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "cronjobs"}},
}

/*
fetchResourcesOfKind lists the resources of a type. It also returns the kind of that type, or an empty string if the list failed.
*/
func fetchResourcesOfKind(ctx context.Context, client K8SProvider, gvr schema.GroupVersionResource) ([]unstructured.Unstructured, string, error) {
	logger, _ := logr.FromContext(ctx)
	resources, err := client.Dynamic.Resource(gvr).List(ctx, metav1.ListOptions{})
	if err != nil {
		common.LogSystemError(logger, err, "failed to list resource", "resource", gvr.Resource)
		return nil, "", fmt.Errorf("failed to list %s: %w", gvr.Resource, err)
	}
	common.LogSystem(logger, common.VerbosityValid, fmt.Sprintf("there are %d %s in the cluster", len(resources.Items), gvr.Resource))
	return resources.Items, strings.TrimSuffix(resources.GetObjectKind().GroupVersionKind().Kind, "List"), nil
}

/*
fetchResources lists the built-in resource types and the additional resource types.
It also returns the set of resource kinds available to validators and any collection errors.
Failed lists are logged and skipped.
*/
func fetchResources(ctx context.Context, client K8SProvider, additionalResourceTypes []schema.GroupVersionResource) ([]unstructured.Unstructured, map[string]bool, error) {
	var allResources []unstructured.Unstructured
	fetchedKinds := map[string]bool{}
	var cumulativeErr error

	for _, builtIn := range builtInResourceTypes {
		resources, _, err := fetchResourcesOfKind(ctx, client, builtIn.gvr)
		cumulativeErr = errors.Join(cumulativeErr, err)
		allResources = append(allResources, resources...)
		fetchedKinds[builtIn.kind] = true
	}

	for _, s := range additionalResourceTypes {
		gvr := schema.GroupVersionResource{Group: s.Group, Version: s.Version, Resource: s.Resource}
		resources, kind, err := fetchResourcesOfKind(ctx, client, gvr)
		cumulativeErr = errors.Join(cumulativeErr, err)
		allResources = append(allResources, resources...)
		if kind != "" {
			fetchedKinds[kind] = true
		}
	}

	return allResources, fetchedKinds, cumulativeErr
}
