package readiness

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/go-logr/logr"
	"github.com/spf13/afero"
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/SAP/k8s-resource-validator/pkg/common"
)

const (
	ValidatorName     = "built-in:readiness"
	readinesslistFile = "readinesslist.yaml"
)

type ReadinesslistItem struct {
	Name      string `yaml:"name"`
	Namespace string `yaml:"namespace"`
	Kind      string `yaml:"kind"`
}

func NewReadinessValidator(ctx context.Context, configDir string, ignoreMissingResources bool) (common.Validator, error) {
	response := ReadinessValidator{configDir: configDir, ctx: ctx, ignoreMissingResources: ignoreMissingResources}

	var err error
	response.logger, err = logr.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	response.appFs = ctx.Value(common.FileSystemContextKey).(afero.Fs)
	return &response, nil
}

type ReadinessValidator struct {
	appFs                  afero.Fs
	ctx                    context.Context
	configDir              string
	logger                 logr.Logger
	ignoreMissingResources bool
	fetchedKinds           map[string]bool
}

func (v *ReadinessValidator) GetName() string {
	return ValidatorName
}

func (v *ReadinessValidator) SetFetchedKinds(kinds map[string]bool) {
	v.fetchedKinds = kinds
}

// validates all the resources from readinesslist are ready
func (v *ReadinessValidator) Validate(resources []unstructured.Unstructured) ([]common.Violation, error) {
	detailed, err := v.ValidateDetailed(resources)
	return common.LegacyViolations(detailed), err
}

func (v *ReadinessValidator) ValidateDetailed(resources []unstructured.Unstructured) ([]common.DetailedViolation, error) {
	var violations []common.DetailedViolation
	var readinesslist []ReadinesslistItem
	readinesslist, err := v.readReadinesslist(v.configDir)
	if err != nil {
		return nil, err
	}

	var cumulativeErr error

	for _, readinesslistItem := range readinesslist {
		resource, found := getReadinesslistItemResource(resources, readinesslistItem)
		if !found {
			if v.fetchedKinds != nil && !v.fetchedKinds[readinesslistItem.Kind] {
				common.LogSystem(v.logger, common.VerbosityWarning,
					"kind is not declared in additionalResourceTypes.yaml, so readiness was NOT checked; add the resource type to additionalResourceTypes.yaml",
					common.ResourceFields(readinesslistItem.Kind, readinesslistItem.Name, readinesslistItem.Namespace)...)
				continue
			}
			if v.ignoreMissingResources {
				common.LogSystem(v.logger, common.VerbositySkipped, "could not find readinesslist item, but set to ignore",
					common.ResourceFields(readinesslistItem.Kind, readinesslistItem.Name, readinesslistItem.Namespace)...)
			} else {
				violation := common.NewDetailedViolation(*resource, "readiness violation: resource not found", 1, ValidatorName)
				violations = append(violations, violation)
			}
			continue
		}

		var isReady bool
		isReady, err = isResourceReady(resource)
		if err != nil {
			msg := fmt.Sprintf("could not determine readiness of resource Kind: %s Name: %s Namespace: %s",
				resource.GetKind(), resource.GetName(), resource.GetNamespace())
			cumulativeErr = errors.Join(cumulativeErr, err, errors.New(msg))
			common.LogSystemError(v.logger, err, msg,
				common.ResourceFields(resource.GetKind(), resource.GetName(), resource.GetNamespace())...)
			continue
		}

		if isReady {
			common.LogSystem(v.logger, common.VerbosityValid, "resource is ready",
				common.ResourceFields(resource.GetKind(), resource.GetName(), resource.GetNamespace())...)
		} else {
			violation := common.NewDetailedViolation(*resource, "readiness violation: resource is not ready", 1, ValidatorName)
			violations = append(violations, violation)
		}
	}

	return violations, cumulativeErr
}

func (v *ReadinessValidator) readReadinesslist(dir string) ([]ReadinesslistItem, error) {
	readinesslistFileFullPath := filepath.Join(dir, readinesslistFile)
	var readinesslist []ReadinesslistItem

	content, err := afero.ReadFile(v.appFs, readinesslistFileFullPath)
	if err != nil {
		common.LogSystemError(v.logger, err, "couldn't find readinesslist file",
			"path", readinesslistFileFullPath)
		return nil, err
	} else {
		err := yaml.Unmarshal(content, &readinesslist)
		if err != nil {
			common.LogSystemError(v.logger, err, "couldn't parse readinesslist file",
				"path", readinesslistFileFullPath)
			return nil, err
		}
	}

	return readinesslist, nil
}

func getReadinesslistItemResource(resources []unstructured.Unstructured, readinesslistItem ReadinesslistItem) (*unstructured.Unstructured, bool) {
	idx := common.IndexFunc(resources, func(resourceIter unstructured.Unstructured) bool {
		return readinesslistItem.Kind == resourceIter.GetKind() &&
			readinesslistItem.Name == resourceIter.GetName() &&
			readinesslistItem.Namespace == resourceIter.GetNamespace()
	})

	if idx > -1 {
		return &resources[idx], true
	}

	resource := unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "v1",
			"kind":       readinesslistItem.Kind,
			"metadata": map[string]interface{}{
				"name":      readinesslistItem.Name,
				"namespace": readinesslistItem.Namespace,
			},
		},
	}

	return &resource, false
}

func isResourceReady(resource *unstructured.Unstructured) (bool, error) {
	conditions, conditionsFound, err := unstructured.NestedFieldNoCopy(resource.Object, "status", "conditions")
	if err != nil {
		return false, err
	}
	if conditionsFound {
		conditionSlice, ok := conditions.([]interface{})
		if !ok {
			return false, nil
		}
		idx := common.IndexFunc(conditionSlice, func(condition interface{}) bool {
			conditionAsMap, ok := condition.(map[string]interface{})
			if !ok {
				return false
			}
			condType, ok := conditionAsMap["type"].(string)
			if !ok {
				return false
			}
			condStatus, ok := conditionAsMap["status"].(string)
			if !ok {
				return false
			}
			return condType == "Ready" && condStatus == "True"
		})
		if idx > -1 {
			return true, nil
		} else {
			return false, nil
		}
	} else {
		ready, readyFieldFound, err := unstructured.NestedBool(resource.Object, "status", "ready")
		if err != nil {
			return false, err
		}
		if readyFieldFound {
			return ready, nil
		} else {
			return false, nil
		}
	}
}
