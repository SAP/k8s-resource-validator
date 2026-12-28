package allowed_pods

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/go-logr/logr"
	"github.com/spf13/afero"
	"go.yaml.in/yaml/v4"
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
			v.logger.Info(fmt.Sprintf("pod exempted from allowed-pods validation: %s/%s", namespace, name))
			continue
		}

		if isInAllowlist(resources, allowlist, pod) {
			v.logger.V(2).Info(fmt.Sprintf("found in allowlist: %s/%s", namespace, name))
			v.allowedPods = append(v.allowedPods, pod)
			continue
		}
		violation := common.NewViolation(pod, "NOT found in allowlist", 1, ValidatorName)
		violations = append(violations, violation)
	}
	return violations, nil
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

func isInAllowlist(allResources []unstructured.Unstructured, allowlist []unstructured.Unstructured, item unstructured.Unstructured) bool {
	idx := common.IndexFunc(allowlist, func(itemIter unstructured.Unstructured) bool {
		return item.GetKind() == itemIter.GetKind() &&
			item.GetName() == itemIter.GetName() &&
			item.GetNamespace() == itemIter.GetNamespace()
	})

	if idx > -1 {
		return true
	}

	// Resolve each ownerReference against the authoritative allResources list.
	// We require a full identity match (kind, name, namespace, UID) and that the
	// reference is marked as a controller, so self-declared ownerReferences on a
	// directly-created pod cannot be used to impersonate an allowlisted owner.
	for _, ref := range item.GetOwnerReferences() {
		if ref.Controller == nil || !*ref.Controller {
			continue
		}
		ownerIdx := common.IndexFunc(allResources, func(r unstructured.Unstructured) bool {
			return r.GetKind() == ref.Kind &&
				r.GetName() == ref.Name &&
				r.GetNamespace() == item.GetNamespace() &&
				r.GetUID() == ref.UID
		})
		if ownerIdx == -1 {
			// Referenced owner does not exist in the submitted resources; reject.
			continue
		}
		if isInAllowlist(allResources, allowlist, allResources[ownerIdx]) {
			return true
		}
	}

	return false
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
