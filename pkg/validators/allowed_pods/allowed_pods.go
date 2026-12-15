package allowed_pods

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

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
	configDir   string
	appFs       afero.Fs
	allowedPods []unstructured.Unstructured
	ctx         context.Context
	logger      logr.Logger
}

func (v *AllowedPodsValidator) GetName() string {
	return ValidatorName
}

func (v *AllowedPodsValidator) Validate(resources []unstructured.Unstructured) ([]common.Violation, error) {
	pods := common.GetPods(resources)
	rawAllowlist, err := v.readAllowlist(v.configDir)
	if err != nil {
		return nil, err
	}

	allowlist := allowListToUnstructured(rawAllowlist)

	var violations []common.Violation
	for _, pod := range pods {
		namespace, name := pod.GetNamespace(), pod.GetName()
		if common.IsExempt(pod) {
			v.logger.V(2).Info(fmt.Sprintf("is exempt: %s/%s", namespace, name))
			continue
		}
		result := checkAllowlist(resources, allowlist, pod)
		if result.allowed {
			v.logger.V(2).Info(fmt.Sprintf("found in allowlist: %s/%s", namespace, name))
			v.allowedPods = append(v.allowedPods, pod)
			continue
		}
		message := buildViolationMessage(pod, result)
		violation := common.NewViolation(pod, message, 1, ValidatorName)
		violations = append(violations, violation)
	}
	return violations, nil
}

func buildViolationMessage(pod unstructured.Unstructured, result allowlistResult) string {
	parts := []string{"NOT found in allowlist"}

	rootNames := []string{}
	for _, root := range result.roots {
		name := root.GetName()
		if root.GetNamespace() != "" {
			name = root.GetNamespace() + "/" + name
		}
		rootNames = append(rootNames, root.GetKind()+" "+name)
	}
	if len(rootNames) == 0 {
		parts = append(parts, "root=unknown")
	} else {
		parts = append(parts, "roots=["+strings.Join(rootNames, ", ")+"]")
	}
	for _, issue := range result.issues {
		parts = append(parts, "issue="+issue)
	}
	images, invalidImages := readContainerImages(pod, "containers")
	if len(images) > 0 {
		parts = append(parts, "images=["+strings.Join(images, ", ")+"]")
	}
	if invalidImages {
		parts = append(parts, "some container images could not be read")
	}
	initImages, invalidInitImages := readContainerImages(pod, "initContainers")
	if len(initImages) > 0 {
		parts = append(parts, "initImages=["+strings.Join(initImages, ", ")+"]")
	}
	if invalidInitImages {
		parts = append(parts, "some init-container images could not be read")
	}
	serviceAccount, found, err := unstructured.NestedString(
		pod.Object, "spec", "serviceAccountName",
	)
	if err != nil {
		parts = append(parts, "service account could not be read")
	} else if !found || serviceAccount == "" {
		parts = append(parts, "serviceAccount=not provided")
	} else {
		parts = append(parts, "serviceAccount="+serviceAccount)
	}

	return strings.Join(parts, "; ")
}

func readContainerImages(pod unstructured.Unstructured, field string) (images []string, invalidData bool) {
	containers, _, err := unstructured.NestedSlice(pod.Object, "spec", field)
	if err != nil {
		return nil, true
	}

	images = make([]string, 0, len(containers))
	for _, container := range containers {
		fields, ok := container.(map[string]interface{})
		if !ok {
			invalidData = true
			continue
		}

		image, ok := fields["image"].(string)
		if !ok || image == "" {
			invalidData = true
			continue
		}

		images = append(images, image)
	}
	return images, invalidData
}

func (v *AllowedPodsValidator) readAllowlist(dir string) ([]AllowlistItem, error) {
	var allowlistFileFullPath = filepath.Join(dir, allowlistFile)
	var allowlist []AllowlistItem

	content, err := afero.ReadFile(v.appFs, allowlistFileFullPath)
	if err != nil {
		v.logger.Error(err, "couldn't read allowlist file", allowlistFileFullPath)
		return nil, err
	} else {
		err := yaml.Unmarshal(content, &allowlist)
		if err != nil {
			v.logger.Error(err, "couldn't parse allowlist file")
			return nil, err
		}
	}

	return allowlist, nil
}

func matchesAllowlist(allowlist []unstructured.Unstructured, item unstructured.Unstructured) bool {
	return common.IndexFunc(allowlist, func(entry unstructured.Unstructured) bool {
		return item.GetKind() == entry.GetKind() &&
			item.GetName() == entry.GetName() &&
			item.GetNamespace() == entry.GetNamespace()
	}) != -1
}

type allowlistResult struct {
	allowed bool
	roots   []unstructured.Unstructured
	issues  []string
}

func checkAllowlist(allResources []unstructured.Unstructured, allowlist []unstructured.Unstructured, item unstructured.Unstructured) allowlistResult {
	return checkAllowlistWithPath(allResources, allowlist, item, make(map[[3]string]bool))
}

func checkAllowlistWithPath(allResources []unstructured.Unstructured, allowlist []unstructured.Unstructured, item unstructured.Unstructured, path map[[3]string]bool) allowlistResult {
	if matchesAllowlist(allowlist, item) {
		return allowlistResult{allowed: true}
	}

	key := [3]string{
		item.GetKind(),
		item.GetNamespace(),
		item.GetName(),
	}
	if path[key] {
		name := item.GetName()
		if item.GetNamespace() != "" {
			name = item.GetNamespace() + "/" + name
		}
		return allowlistResult{
			issues: []string{
				fmt.Sprintf("ownership cycle detected at %s %s", item.GetKind(), name),
			},
		}
	}

	path[key] = true
	defer delete(path, key)

	ownerReferences, err := common.GetOwnerReferences(allResources, item)
	if err != nil {
		return allowlistResult{}
	}
	if len(ownerReferences) == 0 {
		return allowlistResult{
			roots: []unstructured.Unstructured{item},
		}
	}
	result := allowlistResult{}
	seenRoots := make(map[[3]string]bool)
	for _, reference := range ownerReferences {
		resolution := resolveOwner(allResources, item.GetNamespace(), reference)
		owner := resolution.owner

		if matchesAllowlist(allowlist, owner) {
			return allowlistResult{allowed: true}
		}

		if !resolution.resolved {
			result.issues = append(result.issues,
				fmt.Sprintf(
					"%s %s/%s references %s %s/%s: %s",
					item.GetKind(), item.GetNamespace(), item.GetName(),
					owner.GetKind(), owner.GetNamespace(), owner.GetName(),
					resolution.reason,
				),
			)
			continue
		}

		found := checkAllowlistWithPath(allResources, allowlist, owner, path)
		if found.allowed {
			return allowlistResult{allowed: true}
		}

		for _, root := range found.roots {
			key := [3]string{
				root.GetKind(),
				root.GetNamespace(),
				root.GetName(),
			}
			if !seenRoots[key] {
				seenRoots[key] = true
				result.roots = append(result.roots, root)
			}
		}

		result.issues = append(result.issues, found.issues...)
	}

	return result
}

type ownerResolution struct {
	owner    unstructured.Unstructured
	resolved bool
	reason   string
}

func resolveOwner(allResources []unstructured.Unstructured, namespace string, reference metav1.OwnerReference) ownerResolution {
	owner := unstructured.Unstructured{}
	owner.SetName(reference.Name)
	owner.SetNamespace(namespace)
	owner.SetKind(reference.Kind)
	reason := "owner not found in collected resources"

	if reference.UID == "" {
		index := common.IndexFunc(allResources, func(resource unstructured.Unstructured) bool {
			return resource.GetKind() == reference.Kind &&
				resource.GetName() == reference.Name &&
				resource.GetNamespace() == namespace
		})
		if index != -1 {
			return ownerResolution{
				owner:    allResources[index],
				resolved: true,
			}
		}
		return ownerResolution{owner: owner, reason: reason}
	}

	matchesOwner := func(resource unstructured.Unstructured) bool {
		return resource.GetKind() == reference.Kind &&
			resource.GetName() == reference.Name &&
			(resource.GetNamespace() == namespace ||
				resource.GetNamespace() == "")
	}
	ownerIndex := common.IndexFunc(allResources, func(resource unstructured.Unstructured) bool {
		return resource.GetUID() == reference.UID &&
			resource.GetKind() == reference.Kind &&
			resource.GetName() == reference.Name
	})
	if ownerIndex != -1 {
		resource := allResources[ownerIndex]
		if resource.GetNamespace() != namespace && resource.GetNamespace() != "" {
			return ownerResolution{
				owner: owner,
				reason: fmt.Sprintf(
					"cross-namespace owner reference (child=%s, owner=%s)",
					namespace, resource.GetNamespace(),
				),
			}
		}
		return ownerResolution{owner: resource, resolved: true}
	}

	replacementIndex := common.IndexFunc(allResources, func(resource unstructured.Unstructured) bool {
		return matchesOwner(resource) &&
			resource.GetAPIVersion() == reference.APIVersion &&
			resource.GetUID() != "" &&
			resource.GetUID() != reference.UID
	})
	if replacementIndex != -1 {
		reason = fmt.Sprintf(
			"owner UID mismatch (referenced=%s, collected=%s)",
			reference.UID, allResources[replacementIndex].GetUID(),
		)
	}

	return ownerResolution{owner: owner, reason: reason}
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
