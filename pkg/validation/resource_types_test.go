package validation

import (
	"testing"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func TestResolveSuggestedResourceTypes(t *testing.T) {
	clientSet := k8sfake.NewSimpleClientset()
	clientSet.Resources = []*metav1.APIResourceList{{
		GroupVersion: "example.io/v1",
		APIResources: []metav1.APIResource{
			{Name: "policies/status", Kind: "Policy"},
			{Name: "policies", Kind: "Policy"},
		},
	}}

	violations := []common.DetailedViolation{{Suggestions: []common.Suggestion{
		common.ResourceTypeSuggestion("v", common.ResourceType{Group: "example.io", Version: "v1", Kind: "Policy"}),
		common.ResourceTypeSuggestion("v", common.ResourceType{Group: "unknown.io", Version: "v1", Kind: "Thing"}),
	}}}
	resolveSuggestedResourceTypes(&K8SProvider{ClientSet: clientSet}, violations)

	want := []string{
		"- group: example.io\n  version: v1\n  resource: policies\n",
		"- group: unknown.io\n  version: v1\n  resource: <plural of Thing>\n",
	}
	for i, suggestion := range violations[0].Suggestions {
		if suggestion.Snippet != want[i] {
			t.Errorf("snippet %d = %q, want %q", i, suggestion.Snippet, want[i])
		}
	}
}
