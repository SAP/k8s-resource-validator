package freshness

import (
	"context"
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/SAP/k8s-resource-validator/pkg/common"
)

const ValidatorName = "built-in:freshness"

func NewFreshnessValidator(ctx context.Context, freshnessThresholdInHours int32) (common.Validator, error) {
	response := FreshnessValidator{freshnessThresholdInHours: freshnessThresholdInHours, ctx: ctx}

	var err error
	response.logger, err = logr.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	return &response, nil
}

type FreshnessValidator struct {
	freshnessThresholdInHours int32
	ctx                       context.Context
	logger                    logr.Logger
}

func (v *FreshnessValidator) GetName() string {
	return ValidatorName
}

/*
*
 */
func (v *FreshnessValidator) Validate(resources []unstructured.Unstructured) (violations []common.Violation, err error) {
	detailed, err := v.ValidateDetailed(resources)
	return common.LegacyViolations(detailed), err
}

func (v *FreshnessValidator) ValidateDetailed(resources []unstructured.Unstructured) (violations []common.DetailedViolation, err error) {
	pods := common.GetPods(resources)

	for _, p := range pods {
		if rule, exempt := common.FindExemption(p, ValidatorName); exempt {
			common.LogSystem(v.logger, common.VerbositySkipped, "is exempt from checking for freshness",
				append(common.ResourceFields(p.GetKind(), p.GetName(), p.GetNamespace()), "exemption", rule.Name)...)
		} else {
			podIsStale := isPodStale(p, v.freshnessThresholdInHours)
			if podIsStale {
				violation := common.NewDetailedViolation(p, "Pod is stale", 1, ValidatorName)
				violations = append(violations, violation)
			} else {
				common.LogSystem(v.logger, common.VerbosityValid, "pod is fresh",
					common.ResourceFields(p.GetKind(), p.GetName(), p.GetNamespace())...)
			}
		}
	}

	return
}

func isPodStale(pod unstructured.Unstructured, freshnessThresholdInHours int32) bool {
	creationTimestamp := pod.GetCreationTimestamp()
	if time.Time.IsZero(creationTimestamp.Time) {
		// don't report stale pod if creation time is not set (e.g. when running tests)
		return false
	}
	diff := metav1.Now().Sub(creationTimestamp.Time)
	return diff.Hours() > float64(freshnessThresholdInHours)
}
