package common

import (
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// ExemptionRule exempts resources from validation. A resource matches a rule when it matches all of the
// rule's selectors (Labels and Namespaces). The rule then applies to the listed Validators, or to all
// validators if none are listed.
//
// WARNING: labels are workload-controlled metadata. Anyone who can create or label a resource can make it
// match a rule that has no Namespaces. Exemptions are a guard against administrator mistakes, not a security boundary.
type ExemptionRule struct {
	Name       string            `yaml:"name"`
	Labels     map[string]string `yaml:"labels"`
	Namespaces []string          `yaml:"namespaces"`
	Validators []string          `yaml:"validators"`
}

// LegacyExemptionRuleName is the name of the rule that is derived from the deprecated exempt.labelName and
// exempt.labelValue fields in config.yaml.
const LegacyExemptionRuleName = "legacy-config"

var (
	// ExemptionRules are the configured exemption rules. They are loaded from exemptions.yaml.
	ExemptionRules []ExemptionRule
)

// Validate returns an error if the rule is not well formed.
func (r ExemptionRule) Validate() error {
	if r.Name == "" {
		return fmt.Errorf("exemption rule must have a name")
	}
	if len(r.Labels) == 0 && len(r.Namespaces) == 0 {
		return fmt.Errorf("exemption rule %q must specify labels, namespaces, or both", r.Name)
	}
	for _, v := range r.Validators {
		if v == "" {
			return fmt.Errorf("exemption rule %q has an empty validator name", r.Name)
		}
	}
	return nil
}

func (r ExemptionRule) appliesToValidator(validatorName string) bool {
	return len(r.Validators) == 0 || slices.Contains(r.Validators, validatorName)
}

func (r ExemptionRule) matches(resource unstructured.Unstructured) bool {
	if len(r.Namespaces) > 0 && !slices.Contains(r.Namespaces, resource.GetNamespace()) {
		return false
	}
	resourceLabels := resource.GetLabels()
	for key, value := range r.Labels {
		if actual, ok := resourceLabels[key]; !ok || actual != value {
			return false
		}
	}
	return true
}

// FindExemption returns the first rule that exempts the resource from the named validator.
func FindExemption(resource unstructured.Unstructured, validatorName string) (ExemptionRule, bool) {
	rules := ExemptionRules
	// ExemptPodLabelName is deprecated; it is honored for library consumers that still set it directly.
	if ExemptPodLabelName != "" {
		rules = append(slices.Clone(rules), ExemptionRule{
			Name:   LegacyExemptionRuleName,
			Labels: map[string]string{ExemptPodLabelName: ExemptPodLabelValue},
		})
	}
	for _, rule := range rules {
		if rule.appliesToValidator(validatorName) && rule.matches(resource) {
			return rule, true
		}
	}
	return ExemptionRule{}, false
}

// IsExemptForValidator returns true if the resource is exempt from the named validator.
func IsExemptForValidator(resource unstructured.Unstructured, validatorName string) bool {
	_, exempt := FindExemption(resource, validatorName)
	return exempt
}

// IsExempt reports whether the resource matches the deprecated global exemption label.
//
// Deprecated: use IsExemptForValidator or FindExemption to apply validator-specific exemption rules.
func IsExempt(resource unstructured.Unstructured) bool {
	if ExemptPodLabelName == "" {
		return false
	}
	return (ExemptionRule{
		Labels: map[string]string{ExemptPodLabelName: ExemptPodLabelValue},
	}).matches(resource)
}
