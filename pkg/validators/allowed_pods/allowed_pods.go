package allowed_pods

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/go-logr/logr"
	"github.com/spf13/afero"
	"gopkg.in/yaml.v3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	allowlistFile = "allowlist.yaml"
	ValidatorName = "built-in:allowed-pods"
)

type AllowlistItem struct {
	Name      string `yaml:"name"`
	Namespace string `yaml:"namespace"`
	Kind      string `yaml:"kind"`
}

func NewAllowedPodsValidator(ctx context.Context, configDir string) (common.Validator, error) {
	response := AllowedPodsValidator{
		configDir:   configDir,
		allowedPods: []unstructured.Unstructured{},
		ctx:         ctx,
	}

	var err error
	response.logger, err = logr.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	response.appFs = ctx.Value(common.FileSystemContextKey).(afero.Fs)
	return &response, nil
}

type AllowedPodsValidator struct {
	configDir    string
	appFs        afero.Fs
	allowedPods  []unstructured.Unstructured
	ctx          context.Context
	logger       logr.Logger
	fetchedKinds map[string]bool
}

func (v *AllowedPodsValidator) SetFetchedKinds(kinds map[string]bool) {
	v.fetchedKinds = kinds
}

func (v *AllowedPodsValidator) GetName() string {
	return ValidatorName
}

func (v *AllowedPodsValidator) Validate(resources []unstructured.Unstructured) ([]common.Violation, error) {
	violations, err := v.ValidateDetailed(resources)
	return common.LegacyViolations(violations), err
}

func (v *AllowedPodsValidator) ValidateDetailed(resources []unstructured.Unstructured) ([]common.DetailedViolation, error) {
	pods := common.GetPods(resources)
	rawAllowlist, err := v.readAllowlist(v.configDir)
	if err != nil {
		return nil, err
	}

	allowlist := allowListToUnstructured(rawAllowlist)

	var violations []common.DetailedViolation
	for _, pod := range pods {
		namespace, name := pod.GetNamespace(), pod.GetName()
		if rule, exempt := common.FindExemption(pod, ValidatorName); exempt {
			common.LogSystem(v.logger, common.VerbositySkipped, "is exempt",
				append(common.ResourceFields(pod.GetKind(), name, namespace), "exemption", rule.Name)...)
			continue
		}

		result := checkAllowlist(resources, allowlist, v.fetchedKinds, pod, map[[3]string]bool{})
		if result.allowed {
			common.LogSystem(v.logger, common.VerbosityValid, "found in allowlist",
				common.ResourceFields(pod.GetKind(), name, namespace)...)
			v.allowedPods = append(v.allowedPods, pod)
			continue
		}
		violations = append(violations, buildViolation(pod, result))
	}
	return violations, nil
}

func (v *AllowedPodsValidator) readAllowlist(dir string) ([]AllowlistItem, error) {
	var allowlistFileFullPath = filepath.Join(dir, allowlistFile)
	var allowlist []AllowlistItem

	content, err := afero.ReadFile(v.appFs, allowlistFileFullPath)
	if err != nil {
		common.LogSystemError(v.logger, err, "couldn't read allowlist file", "path", allowlistFileFullPath)
		return nil, err
	} else {
		err := yaml.Unmarshal(content, &allowlist)
		if err != nil {
			common.LogSystemError(v.logger, err, "couldn't parse allowlist file", "path", allowlistFileFullPath)
			return nil, err
		}
	}

	return allowlist, nil
}

type allowlistResult struct {
	allowed bool
	roots   []unstructured.Unstructured // top-most owners reached without finding an allowlisted resource
	issues  []string                    // owner references that could not be resolved
	// owner kinds that weren't fetched, so their instances could not be resolved
	missingTypes []common.ResourceType
}

func matchesAllowlist(allowlist []unstructured.Unstructured, item unstructured.Unstructured) bool {
	return common.IndexFunc(allowlist, func(entry unstructured.Unstructured) bool {
		return item.GetKind() == entry.GetKind() &&
			item.GetName() == entry.GetName() &&
			item.GetNamespace() == entry.GetNamespace()
	}) != -1
}

// checkAllowlist reports whether item or any of its owners (recursively) is in the allowlist.
// Each ownerReference is resolved against allResources, which is authoritative: it must match an
// existing resource by kind, name, and UID, and must be in the same namespace unless it is
// cluster-scoped. The "controller" flag is deliberately not required, since anyone who can create
// a pod can set it, so it conveys no trust.
func checkAllowlist(allResources, allowlist []unstructured.Unstructured, fetchedKinds map[string]bool, item unstructured.Unstructured, visited map[[3]string]bool) allowlistResult {
	if matchesAllowlist(allowlist, item) {
		return allowlistResult{allowed: true}
	}

	key := [3]string{item.GetKind(), item.GetNamespace(), item.GetName()}
	if visited[key] {
		return allowlistResult{} // ownership cycle
	}
	visited[key] = true

	references := item.GetOwnerReferences()
	if len(references) == 0 {
		return allowlistResult{roots: []unstructured.Unstructured{item}}
	}

	result := allowlistResult{}
	resolvedAny := false
	for _, ref := range references {
		ownerIdx := common.IndexFunc(allResources, func(r unstructured.Unstructured) bool {
			return r.GetKind() == ref.Kind &&
				r.GetName() == ref.Name &&
				(r.GetNamespace() == item.GetNamespace() || r.GetNamespace() == "") &&
				r.GetUID() == ref.UID
		})
		if ownerIdx == -1 {
			result.issues = append(result.issues, unresolvedOwnerIssue(allResources, item, ref, fetchedKinds))
			if fetchedKinds != nil && !fetchedKinds[ref.Kind] {
				result.missingTypes = appendMissingType(result.missingTypes, common.ResourceTypeFromOwnerReference(ref.APIVersion, ref.Kind))
			}
			continue
		}
		resolvedAny = true

		found := checkAllowlist(allResources, allowlist, fetchedKinds, allResources[ownerIdx], visited)
		if found.allowed {
			return found
		}
		for _, root := range found.roots {
			if !containsResource(result.roots, root) {
				result.roots = append(result.roots, root)
			}
		}
		result.issues = append(result.issues, found.issues...)
		for _, missing := range found.missingTypes {
			result.missingTypes = appendMissingType(result.missingTypes, missing)
		}
	}
	if !resolvedAny {
		// none of the owners could be resolved, so this item is the top of the chain that is known
		result.roots = []unstructured.Unstructured{item}
	}
	return result
}

func appendMissingType(list []common.ResourceType, item common.ResourceType) []common.ResourceType {
	for _, existing := range list {
		if existing.Kind == item.Kind && existing.Group == item.Group {
			return list
		}
	}
	return append(list, item)
}

func containsResource(list []unstructured.Unstructured, item unstructured.Unstructured) bool {
	return common.IndexFunc(list, func(r unstructured.Unstructured) bool {
		return r.GetKind() == item.GetKind() && r.GetNamespace() == item.GetNamespace() && r.GetName() == item.GetName()
	}) != -1
}

func unresolvedOwnerIssue(allResources []unstructured.Unstructured, item unstructured.Unstructured, ref metav1.OwnerReference, fetchedKinds map[string]bool) string {
	reason := "owner not found in collected resources"
	if fetchedKinds != nil && !fetchedKinds[ref.Kind] {
		reason = "owner kind is not in additionalResourceTypes.yaml, so it was not fetched"
	}
	for _, r := range allResources {
		if r.GetKind() != ref.Kind || r.GetName() != ref.Name {
			continue
		}
		if r.GetNamespace() != item.GetNamespace() && r.GetNamespace() != "" {
			reason = fmt.Sprintf("owner is in a different namespace (%s)", r.GetNamespace())
		} else {
			reason = fmt.Sprintf("owner UID mismatch (referenced=%s, collected=%s)", ref.UID, r.GetUID())
		}
		break
	}
	return fmt.Sprintf("%s %s/%s references %s %s: %s", item.GetKind(), item.GetNamespace(), item.GetName(), ref.Kind, ref.Name, reason)
}

func buildViolation(pod unstructured.Unstructured, result allowlistResult) common.DetailedViolation {
	violation := common.NewDetailedViolation(pod, "NOT found in allowlist", 1, ValidatorName)
	if len(result.issues) > 0 {
		violation.Details = append(violation.Details,
			common.Detail{Key: common.DetailIssue, Values: result.issues, Validator: ValidatorName, Inline: true})
	}

	roots := make([]string, 0, len(result.roots))
	for _, root := range result.roots {
		name := root.GetName()
		if root.GetNamespace() != "" {
			name = root.GetNamespace() + "/" + name
		}
		roots = append(roots, root.GetKind()+" "+name)
	}
	if len(roots) > 0 {
		violation.Details = append(violation.Details, common.Detail{Key: common.DetailRoots, Values: roots, Validator: ValidatorName})
	}
	if len(result.roots) > 0 {
		violation.Suggestions = append(violation.Suggestions, common.AllowlistSuggestion(ValidatorName, result.roots))
	}
	for _, missing := range result.missingTypes {
		violation.Suggestions = append(violation.Suggestions, common.ResourceTypeSuggestion(ValidatorName, missing))
	}
	return violation
}

func allowListToUnstructured(allowList []AllowlistItem) []unstructured.Unstructured {
	response := make([]unstructured.Unstructured, len(allowList))

	for i, e := range allowList {
		obj := unstructured.Unstructured{}
		obj.SetName(e.Name)
		obj.SetNamespace(e.Namespace)
		obj.SetKind(e.Kind)
		response[i] = obj
	}

	return response
}
