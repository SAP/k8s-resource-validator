package common

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// AllowlistSuggestion suggests adding the given resources to allowlist.yaml.
func AllowlistSuggestion(validator string, resources []unstructured.Unstructured) Suggestion {
	var snippet strings.Builder
	for _, resource := range resources {
		fmt.Fprintf(&snippet, "- kind: %s\n  name: %s\n", resource.GetKind(), resource.GetName())
		if resource.GetNamespace() != "" {
			fmt.Fprintf(&snippet, "  namespace: %s\n", resource.GetNamespace())
		}
	}
	return Suggestion{
		Validator: validator,
		Intro:     "You can add these root resources to the allowlist.yaml file:",
		Snippet:   snippet.String(),
	}
}

// ResourceTypeSuggestion suggests adding a resource type to additionalResourceTypes.yaml.
func ResourceTypeSuggestion(validator string, resourceType ResourceType) Suggestion {
	suggestion := Suggestion{
		Validator: validator,
		Intro:     fmt.Sprintf("You can add the `%s` kind to the additionalResourceTypes.yaml file:", resourceType.Kind),
		Type:      &resourceType,
	}
	suggestion.RenderSnippet()
	return suggestion
}

// RenderSnippet regenerates the YAML of a resource type suggestion from its Type.
func (s *Suggestion) RenderSnippet() {
	if s.Type == nil {
		return
	}
	resource := s.Type.Resource
	if resource == "" {
		resource = fmt.Sprintf("<plural of %s>", s.Type.Kind)
	}
	s.Snippet = fmt.Sprintf("- group: %s\n  version: %s\n  resource: %s\n", s.Type.Group, s.Type.Version, resource)
}

// ResourceTypeFromOwnerReference derives the resource type of an owner from its apiVersion and kind.
func ResourceTypeFromOwnerReference(apiVersion, kind string) ResourceType {
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		return ResourceType{Kind: kind}
	}
	return ResourceType{Group: gv.Group, Version: gv.Version, Kind: kind}
}

// MergeSuggestions appends suggestions that aren't already present.
func MergeSuggestions(existing []Suggestion, more ...Suggestion) []Suggestion {
	for _, suggestion := range more {
		duplicate := false
		for _, e := range existing {
			if e.Validator == suggestion.Validator && e.Intro == suggestion.Intro && e.Snippet == suggestion.Snippet {
				duplicate = true
				break
			}
		}
		if !duplicate {
			existing = append(existing, suggestion)
		}
	}
	return existing
}
