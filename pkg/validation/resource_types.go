package validation

import (
	"strings"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// resolveSuggestedResourceTypes fills in the plural resource name of suggested resource types, using API discovery.
// Types that can't be resolved are left without a resource name.
func resolveSuggestedResourceTypes(client *K8SProvider, violations []common.DetailedViolation) {
	if client == nil || client.ClientSet == nil {
		return
	}

	resourceNames := map[schema.GroupVersionKind]string{}
	for i := range violations {
		for j := range violations[i].Suggestions {
			suggestion := &violations[i].Suggestions[j]
			if suggestion.Type == nil || suggestion.Type.Version == "" {
				continue
			}
			gvk := schema.GroupVersionKind{Group: suggestion.Type.Group, Version: suggestion.Type.Version, Kind: suggestion.Type.Kind}
			name, looked := resourceNames[gvk]
			if !looked {
				name = discoverResourceName(client, gvk)
				resourceNames[gvk] = name
			}
			suggestion.Type.Resource = name
			suggestion.RenderSnippet()
		}
	}
}

func discoverResourceName(client *K8SProvider, gvk schema.GroupVersionKind) string {
	list, err := client.ClientSet.Discovery().ServerResourcesForGroupVersion(gvk.GroupVersion().String())
	if err != nil || list == nil {
		return ""
	}
	for _, resource := range list.APIResources {
		// sub-resources, such as "deployments/status", share the kind of their parent
		if resource.Kind == gvk.Kind && !strings.Contains(resource.Name, "/") {
			return resource.Name
		}
	}
	return ""
}
