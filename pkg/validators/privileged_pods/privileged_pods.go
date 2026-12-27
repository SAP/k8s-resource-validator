package privileged_pods

import (
	"context"
	"errors"
	"fmt"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/go-logr/logr"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/strings/slices"
)

var (
	// excessiveCapabilities lists Linux capabilities (without the CAP_ prefix, as Kubernetes omits it)
	// that are considered dangerous and should not be added to containers.
	excessiveCapabilities = []string{
		"SYS_ADMIN",       // broad system administration; nearly equivalent to root
		"NET_ADMIN",       // full network configuration (interfaces, routing, firewall)
		"SYS_PTRACE",      // trace/inspect arbitrary processes
		"SYS_MODULE",      // load/unload kernel modules
		"DAC_OVERRIDE",    // bypass file permission checks
		"DAC_READ_SEARCH", // bypass file read-permission checks
		"SYS_RAWIO",       // raw I/O port and memory access
		"SETUID",          // change UID, allowing privilege escalation
		"SETGID",          // change GID, allowing privilege escalation
		"SYS_TIME",        // set system clock; allows timestamp manipulation
		"SYS_BOOT",        // reboot or load new kernel; allows node disruption
	}
	errPodResource             = errors.New("object is not type pod")
	errUnstructuredPodResource = errors.New("unstructured pod resource is nil")
)

const (
	ValidatorName       = "built-in:privileged-pods"
	privilegedReasonTpl = "securityContext %s value is %s\n"
)

func NewPrivilegedPodsValidator(ctx context.Context) (common.Validator, error) {
	response := PrivilegedPodsValidator{ctx: ctx}

	var err error
	response.logger, err = logr.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	return &response, nil
}

type PrivilegedPodsValidator struct {
	preApprovedPods []unstructured.Unstructured
	ctx             context.Context
	logger          logr.Logger
}

func (v *PrivilegedPodsValidator) GetName() string {
	return ValidatorName
}

/*
*

	the return violations array is non-nil if invalid resources were found
	the return error is non-nil if another type of error was encountered
*/
func (v *PrivilegedPodsValidator) Validate(resources []unstructured.Unstructured) ([]common.Violation, error) {
	detailed, err := v.ValidateDetailed(resources)
	return common.LegacyViolations(detailed), err
}

func (v *PrivilegedPodsValidator) ValidateDetailed(resources []unstructured.Unstructured) ([]common.DetailedViolation, error) {
	pods := common.GetPods(resources)
	var violations []common.DetailedViolation
	for _, pod := range pods {
		namespace, name := pod.GetNamespace(), pod.GetName()
		if rule, exempt := common.FindExemption(pod, ValidatorName); exempt {
			common.LogSystem(v.logger, common.VerbositySkipped, "is exempt",
				append(common.ResourceFields(pod.GetKind(), name, namespace), "exemption", rule.Name)...)
			continue
		}

		idx := common.IndexFunc(v.preApprovedPods, func(p unstructured.Unstructured) bool {
			return p.GetName() == pod.GetName() && p.GetNamespace() == pod.GetNamespace() && p.GetKind() == pod.GetKind()
		})
		if idx >= 0 {
			common.LogSystem(v.logger, common.VerbositySkipped, "is exempt",
				common.ResourceFields(pod.GetKind(), name, namespace)...)
			continue
		}

		var err error
		violations, err = v.handlePrivilegedPod(pod, violations, namespace, name)
		if err != nil {
			return nil, err
		}
	}
	return violations, nil
}

func (v *PrivilegedPodsValidator) SetPreApprovedPods(pods []unstructured.Unstructured) {
	v.preApprovedPods = pods
}

func (v *PrivilegedPodsValidator) handlePrivilegedPod(p unstructured.Unstructured, violations []common.DetailedViolation, namespace, name string) ([]common.DetailedViolation, error) {
	privilegedPodMsg, err := isPrivilegedPod(p)
	if err != nil {
		return nil, err
	}

	if privilegedPodMsg != "" {
		violation := common.NewDetailedViolation(p, "found privileged pod", 1, ValidatorName)
		violations = append(violations, violation)
	}
	return violations, nil
}

// isPrivilegedPod function convert a resource interface to a v1.Pod object and creates a message for suspicious configurations
// in pod's containers security context which can lead the pod to run with privileged mode. (message is empty in case of there is no privileged pod)
// it ignores pods that belongs to the allowlist.
func isPrivilegedPod(podResource interface{}) (string, error) {
	var pod v1.Pod
	err := createPodFromUnstructuredResource(podResource, &pod)
	if err != nil {
		return "", err
	}

	return doesPrivilegedContainerExist(pod), nil
}

func createPodFromUnstructuredResource(podResource interface{}, pod *v1.Pod) error {
	err := validateObjectPod(pod)
	if err != nil {
		return err
	}
	if podResource == nil {
		return errUnstructuredPodResource
	}
	err = ConvertResourceToObj(podResource.(unstructured.Unstructured), pod)
	return err
}

// ConvertResourceToObj function converts the unstructured object to the wanted object interface type.
// Unknown fields are ignored, since clusters may be newer than the vendored k8s API types.
func ConvertResourceToObj(resource unstructured.Unstructured, obj interface{}) error {
	err := runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(resource.Object, obj, false)
	return err
}

func validateObjectPod(obj interface{}) error {
	if _, ok := obj.(*v1.Pod); !ok {
		return errPodResource
	}
	return nil
}

// doesPrivilegedContainerExist gets a pod and validates each of its container types, returns a message according search findings
func doesPrivilegedContainerExist(pod v1.Pod) string {
	containersTypeContainer := append(pod.Spec.InitContainers, pod.Spec.Containers...)
	privilegedReason := foundPrivilegedVulnerabilityContainer(containersTypeContainer) + foundPrivilegedVulnerabilityContainer(pod.Spec.EphemeralContainers)
	return privilegedReason
}

func foundPrivilegedVulnerabilityContainer(containersInput interface{}) string {
	switch containers := containersInput.(type) {
	case []v1.Container:
		for _, container := range containers {
			privilegedReason := foundSecurityContextPrivilegedVulnerability(container.SecurityContext)
			if privilegedReason != "" {
				return privilegedReason
			}
		}
	case []v1.EphemeralContainer:
		for _, container := range containers {
			privilegedReason := foundSecurityContextPrivilegedVulnerability(container.SecurityContext)
			if privilegedReason != "" {
				return privilegedReason
			}
		}
	}

	return ""
}

// foundSecurityContextPrivilegedVulnerability gets a container's security context and checks for excessive permissions of configurations.
// returns reason for privileged notification.
func foundSecurityContextPrivilegedVulnerability(securityContext *v1.SecurityContext) string {
	if securityContext == nil {
		return ""
	}

	// Check if ProcMount is set to UnmaskedProcMount

	if securityContext.ProcMount != nil && *securityContext.ProcMount == v1.UnmaskedProcMount {
		return fmt.Sprintf(privilegedReasonTpl, "ProcMount", "Unmasked")
	}

	// Check if AllowPrivilegeEscalation is true
	if securityContext.AllowPrivilegeEscalation != nil && *securityContext.AllowPrivilegeEscalation {
		return fmt.Sprintf(privilegedReasonTpl, "AllowPrivilegeEscalation", "true")
	}

	// Check if Privileged is true
	if securityContext.Privileged != nil && *securityContext.Privileged {
		return fmt.Sprintf(privilegedReasonTpl, "Privileged", "true")
	}

	// Check if any of the capabilities in the Add slice are in the excessiveCapabilities slice
	if securityContext.Capabilities != nil {
		for _, capability := range securityContext.Capabilities.Add {
			if slices.Contains(excessiveCapabilities, string(capability)) {
				return fmt.Sprintf(privilegedReasonTpl, "capabilities", string(capability))
			}
		}
	}
	// If none of the checks pass, return empty string
	return ""
}
