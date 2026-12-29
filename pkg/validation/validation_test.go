package validation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/SAP/k8s-resource-validator/pkg/validators/fake"
	"github.com/SAP/k8s-resource-validator/pkg/validators/privileged_pods"
	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"
	"github.com/tonglil/buflogr"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	testclient "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

var (
	scheme          *runtime.Scheme
	ctx             context.Context
	configDirectory string
	appFs           afero.Fs
	logger          logr.Logger
	logBuffer       bytes.Buffer
)

type detailedTestValidator struct{}

func (detailedTestValidator) GetName() string { return "detailed-test" }

func (detailedTestValidator) Validate([]unstructured.Unstructured) ([]common.Violation, error) {
	return []common.Violation{{Message: "legacy", ValidatorName: "detailed-test"}}, nil
}

func (detailedTestValidator) ValidateDetailed([]unstructured.Unstructured) ([]common.DetailedViolation, error) {
	return []common.DetailedViolation{{
		Violation: common.Violation{Message: "detailed", ValidatorName: "detailed-test"},
		Details:   []common.Detail{{Key: "detail", Values: []string{"value"}}},
	}}, nil
}

func TestResourceValidator(t *testing.T) {
	RegisterFailHandler(Fail)
	suiteConfig, reporterConfig := GinkgoConfiguration()
	reporterConfig.JUnitReport = "tests.xml"
	RunSpecs(t, "Resource Validator Test Suite", suiteConfig, reporterConfig)
}

var _ = Describe("k8s-resource-validator tests", func() {
	BeforeEach(func() {
		os.Unsetenv("CONFIG_DIR")
		configDirectory = defaultConfigDirectory

		appFs = afero.NewMemMapFs()
		logger = buflogr.NewWithBuffer(&logBuffer)
		ctx = context.Background()
		ctx = logr.NewContext(ctx, logger)
		ctx = context.WithValue(ctx, common.FileSystemContextKey, appFs)

		scheme = runtime.NewScheme()

		_ = appsv1.AddToScheme(scheme)
		_ = corev1.AddToScheme(scheme)
		_ = batchv1.AddToScheme(scheme)
	})

	It("validate with no validators", func() {
		pod1Name := "name"
		namespace1 := "namespace"

		pod1 := &unstructured.Unstructured{}
		pod1.SetAPIVersion("v1")
		pod1.SetKind(common.KIND_POD)
		pod1.SetName(pod1Name)
		pod1.SetNamespace(namespace1)

		client := &K8SProvider{
			Dynamic:   testclient.NewSimpleDynamicClient(scheme, pod1),
			ClientSet: k8sfake.NewSimpleClientset(pod1),
		}

		validation, err := NewValidation(ctx)
		validation.SetClient(client)
		Expect(err).To(Succeed())

		violations, err := validation.Validate(nil)
		Expect(err).To(Succeed())

		Expect(len(violations)).To(Equal(0))
	})

	DescribeTable("logs resource list failures while returning collected violations",
		func(resource string, detailed bool) {
			Expect(appFs.MkdirAll(configDirectory, 0755)).To(Succeed())
			Expect(afero.WriteFile(appFs, filepath.Join(configDirectory, additionalResourceTypesFile),
				[]byte("- group: gateway.networking.k8s.io\n  version: v1\n  resource: gatewayclasses\n"), 0644)).To(Succeed())

			privileged := true
			pod := &corev1.Pod{
				TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: common.KIND_POD},
				ObjectMeta: metav1.ObjectMeta{Name: "privileged", Namespace: "default"},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name: "container", Image: "test",
						SecurityContext: &corev1.SecurityContext{Privileged: &privileged},
					}},
				},
			}
			dynamicClient := testclient.NewSimpleDynamicClientWithCustomListKinds(scheme,
				map[schema.GroupVersionResource]string{
					{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gatewayclasses"}: "GatewayClassList",
				}, pod)
			groupResource := schema.GroupResource{Resource: resource}
			var listErr error
			if resource == "gatewayclasses" {
				listErr = k8sErrors.NewNotFound(groupResource, "")
			} else {
				listErr = k8sErrors.NewForbidden(groupResource, "", fmt.Errorf("permission denied"))
			}
			dynamicClient.PrependReactor("list", resource, func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, listErr
			})
			client := &K8SProvider{
				Dynamic:   dynamicClient,
				ClientSet: k8sfake.NewSimpleClientset(),
			}

			instance, err := NewValidation(ctx)
			Expect(err).To(Succeed())
			instance.SetClient(client)
			validator, err := privileged_pods.NewPrivilegedPodsValidator(ctx)
			Expect(err).To(Succeed())

			logLengthBefore := logBuffer.Len()
			var violations []common.Violation
			if detailed {
				result, validateErr := instance.ValidateDetailed([]common.Validator{validator})
				Expect(validateErr).To(Succeed())
				violations = common.LegacyViolations(result)
			} else {
				violations, err = instance.Validate([]common.Validator{validator})
				Expect(err).To(Succeed())
			}
			Expect(violations).To(HaveLen(1))
			Expect(violations[0].Resource.GetName()).To(Equal(pod.GetName()))
			Expect(errors.Is(instance.GetCollectionError(), listErr)).To(BeTrue())
			out := logBuffer.String()[logLengthBefore:]
			Expect(out).To(ContainSubstring("failed to list resource"))
			Expect(out).To(ContainSubstring(resource))
			Expect(out).To(ContainSubstring(listErr.Error()))
			Expect(LogViolations(ctx, violations, 0)).To(Succeed())
			Expect(logBuffer.String()[logLengthBefore:]).To(ContainSubstring("found privileged pod"))
		},
		Entry("missing GatewayClass API with Validate", "gatewayclasses", false),
		Entry("missing GatewayClass API with ValidateDetailed", "gatewayclasses", true),
		Entry("forbidden built-in resource with Validate", "deployments", false),
		Entry("forbidden built-in resource with ValidateDetailed", "deployments", true),
	)

	It("validate with fake validator", func() {
		client := &K8SProvider{
			Dynamic:   testclient.NewSimpleDynamicClient(scheme),
			ClientSet: k8sfake.NewSimpleClientset(),
		}

		numberOfViolations := 2
		validation, err := NewValidation(ctx)
		validation.SetClient(client)
		Expect(err).To(Succeed())

		fakeValidator, err := fake.NewFakeValidator(ctx, numberOfViolations, false)
		Expect(err).To(Succeed())

		violations, err := validation.Validate([]common.Validator{fakeValidator})
		Expect(err).To(Succeed())

		Expect(len(violations)).To(Equal(numberOfViolations))
	})

	It("validate should fail with error", func() {
		client := &K8SProvider{
			Dynamic:   testclient.NewSimpleDynamicClient(scheme),
			ClientSet: k8sfake.NewSimpleClientset(),
		}

		numberOfViolations := 2
		validation, err := NewValidation(ctx)
		validation.SetClient(client)
		Expect(err).To(Succeed())

		fakeValidator, err := fake.NewFakeValidator(ctx, numberOfViolations, true)
		Expect(err).To(Succeed())

		violations, err := validation.Validate([]common.Validator{fakeValidator})
		Expect(err).To(Not(Succeed()))

		Expect(len(violations)).To(Equal(0))
	})

	It("write violations to log", func() {
		const message = "unique message 123"
		const validatorName = "unique validator 456"
		const resourceName = "unique resource 789"

		resource := &unstructured.Unstructured{}
		resource.SetAPIVersion("v1")
		resource.SetKind(common.KIND_POD)
		resource.SetName(resourceName)
		resource.SetNamespace("namespace")
		errorViolation := common.Violation{Message: message, ValidatorName: validatorName, Resource: resource, Level: 0}
		infoViolation := common.Violation{Message: message, ValidatorName: validatorName, Resource: resource, Level: 1}
		violations := []common.Violation{errorViolation, infoViolation}

		logLengthBefore := len(logBuffer.String())
		var legacyLog func(context.Context, []common.Violation, int) error = LogViolations
		err := legacyLog(ctx, violations, 0)
		Expect(err).To(Succeed())

		out := logBuffer.String()[logLengthBefore:]

		Expect(out).To(ContainSubstring("info violations"))
		Expect(out).To(ContainSubstring("error violations"))

		Expect(out).To(ContainSubstring(message))
		Expect(out).To(ContainSubstring(validatorName))
		Expect(out).To(ContainSubstring(resourceName))
	})

	It("keeps the legacy validation API and exposes detailed results separately", func() {
		instance := Validation{PreValidated: true, logger: logr.Discard()}
		validator := detailedTestValidator{}

		detailed, err := instance.ValidateDetailed([]common.Validator{validator})
		Expect(err).To(Succeed())
		Expect(detailed).To(HaveLen(1))
		Expect(detailed[0].Details).To(Equal([]common.Detail{{Key: "detail", Values: []string{"value"}}}))

		legacy, err := instance.Validate([]common.Validator{validator})
		Expect(err).To(Succeed())
		Expect(legacy).To(HaveLen(1))
		Expect(legacy[0].Message).To(Equal("detailed"))
	})

	It("writes violations to log in structured format", func() {
		resource := &unstructured.Unstructured{}
		resource.SetAPIVersion("v1")
		resource.SetKind(common.KIND_POD)
		resource.SetName("res-name")
		resource.SetNamespace("res-namespace")
		errorViolation := common.Violation{Message: "details-text", ValidatorName: "val-name", Resource: resource, Level: 0}
		infoViolation := common.Violation{Message: "details-text", ValidatorName: "val-name", Resource: resource, Level: 1}

		logLengthBefore := len(logBuffer.String())
		err := LogDetailedViolations(ctx, []common.DetailedViolation{
			{Violation: errorViolation},
			{Violation: infoViolation},
		}, 0, WithFormat(FormatStructured))
		Expect(err).To(Succeed())

		out := logBuffer.String()[logLengthBefore:]
		Expect(out).NotTo(ContainSubstring("deprecated"))
		Expect(out).To(ContainSubstring("severity error"))
		Expect(out).To(ContainSubstring("severity info"))
		Expect(out).To(ContainSubstring("verbosity 1"))
		Expect(out).To(ContainSubstring("component k8s-resource-validator"))
		Expect(out).To(ContainSubstring("kind Pod"))
		Expect(out).To(ContainSubstring("name res-name"))
		Expect(out).To(ContainSubstring("namespace res-namespace"))
		Expect(out).To(ContainSubstring("validator val-name"))
		Expect(out).To(ContainSubstring("details details-text"))
	})

	It("keeps the deprecated legacy logging API output compatible", func() {
		logLengthBefore := len(logBuffer.String())
		Expect(LogViolations(ctx, nil, 0)).To(Succeed())
		out := logBuffer.String()[logLengthBefore:]
		Expect(out).To(ContainSubstring("all resources are valid"))
		Expect(out).NotTo(ContainSubstring("deprecated"))
	})

	It("write to log with no violations", func() {
		violations := []common.Violation{}

		logLengthBefore := len(logBuffer.String())
		err := LogViolations(ctx, violations, 1)
		Expect(err).To(Succeed())

		out := logBuffer.String()[logLengthBefore:]
		Expect(out).To(ContainSubstring("valid"))
	})

	It("abort validation", func() {
		abortConfigMapName := "name"
		abortConfigMapNamespace := "namespace"
		AbortValidationConfigMapField := "abort"

		abortConfigMap := &corev1.ConfigMap{}
		abortConfigMap.SetName(abortConfigMapName)
		abortConfigMap.SetNamespace(abortConfigMapNamespace)
		data := make(map[string]string)
		data[AbortValidationConfigMapField] = "true"
		abortConfigMap.Data = data

		client := &K8SProvider{
			Dynamic:   testclient.NewSimpleDynamicClient(scheme, abortConfigMap),
			ClientSet: k8sfake.NewSimpleClientset(abortConfigMap),
		}

		validation, err := NewValidation(ctx)
		validation.SetClient(client)
		validation.AbortValidationConfigMapField = AbortValidationConfigMapField
		validation.AbortValidationConfigMapName = abortConfigMapName
		validation.AbortValidationConfigMapNamespace = abortConfigMapNamespace
		Expect(err).To(Succeed())

		aborted, _ := validation.preValidate()

		Expect(aborted).To(BeTrue())
	})

	It("do not abort validation (configmap field is not true)", func() {
		abortConfigMapName := "name"
		abortConfigMapNamespace := "namespace"
		AbortValidationConfigMapField := "abort"

		abortConfigMap := &corev1.ConfigMap{}
		abortConfigMap.SetName(abortConfigMapName)
		abortConfigMap.SetNamespace(abortConfigMapNamespace)
		data := make(map[string]string)
		data[AbortValidationConfigMapField] = "false"
		abortConfigMap.Data = data

		client := &K8SProvider{
			Dynamic:   testclient.NewSimpleDynamicClient(scheme, abortConfigMap),
			ClientSet: k8sfake.NewSimpleClientset(abortConfigMap),
		}

		validation, err := NewValidation(ctx)
		validation.SetClient(client)
		validation.AbortValidationConfigMapField = AbortValidationConfigMapField
		validation.AbortValidationConfigMapName = abortConfigMapName
		validation.AbortValidationConfigMapNamespace = abortConfigMapNamespace
		Expect(err).To(Succeed())

		aborted, _ := validation.preValidate()

		Expect(aborted).To(BeFalse())
	})

	It("do not abort validation (configmap field not found)", func() {
		abortConfigMapName := "name"
		abortConfigMapNamespace := "namespace"
		AbortValidationConfigMapField := "abort"

		abortConfigMap := &corev1.ConfigMap{}
		abortConfigMap.SetName(abortConfigMapName)
		abortConfigMap.SetNamespace(abortConfigMapNamespace)
		data := make(map[string]string)
		data["doesnotexist"] = "true"
		abortConfigMap.Data = data

		client := &K8SProvider{
			Dynamic:   testclient.NewSimpleDynamicClient(scheme, abortConfigMap),
			ClientSet: k8sfake.NewSimpleClientset(abortConfigMap),
		}

		validation, err := NewValidation(ctx)
		validation.SetClient(client)
		validation.AbortValidationConfigMapField = AbortValidationConfigMapField
		validation.AbortValidationConfigMapName = abortConfigMapName
		validation.AbortValidationConfigMapNamespace = abortConfigMapNamespace
		Expect(err).To(Succeed())

		aborted, _ := validation.preValidate()

		Expect(aborted).To(BeFalse())
	})

	It("additional resource types file parsing error", func() {
		additionalResourceTyepeAsString := "-- "
		_ = appFs.MkdirAll(configDirectory, 0755)
		_ = afero.WriteFile(appFs, filepath.Join(configDirectory, additionalResourceTypesFile), []byte(additionalResourceTyepeAsString), 0644)

		client := &K8SProvider{
			Dynamic:   testclient.NewSimpleDynamicClient(scheme),
			ClientSet: k8sfake.NewSimpleClientset(),
		}

		validation, err := NewValidation(ctx)
		validation.SetClient(client)
		Expect(err).To(Succeed())

		grvs, err := validation.readAdditionalResourceTypes(configDirectory)
		Expect(err).To(Not(Succeed()))

		Expect(grvs).To(BeNil())
	})

	It("additional resource types file doesn't exist", func() {
		client := &K8SProvider{
			Dynamic:   testclient.NewSimpleDynamicClient(scheme),
			ClientSet: k8sfake.NewSimpleClientset(),
		}

		validation, err := NewValidation(ctx)
		validation.SetClient(client)
		Expect(err).To(Succeed())

		grvs, err := validation.readAdditionalResourceTypes(configDirectory)
		Expect(err).To(Succeed())

		Expect(grvs).To(BeNil())
	})

	It("load configuration", func() {
		a := "abort-ns1"
		b := "abort-n1"
		c := "abort-f1"
		d := "exempt-ln1"
		e := "exempt-lv1"

		configAsString := fmt.Sprintf("abort:\n  configMapNamespace: \"%s\"\n  configMapName: \"%s\"\n  configMapField: \"%s\"\nexempt:\n  labelName: \"%s\"\n  labelValue: \"%s\"\n", a, b, c, d, e)
		_ = appFs.MkdirAll(configDirectory, 0755)
		_ = afero.WriteFile(appFs, filepath.Join(configDirectory, configFileName), []byte(configAsString), 0644)

		client := &K8SProvider{
			Dynamic:   testclient.NewSimpleDynamicClient(scheme),
			ClientSet: k8sfake.NewSimpleClientset(),
		}

		validation, err := NewValidation(ctx)
		validation.SetClient(client)
		Expect(err).To(Succeed())

		validation.loadConfiguration()

		Expect(validation.AbortValidationConfigMapNamespace).To(Equal(a))
		Expect(validation.AbortValidationConfigMapName).To(Equal(b))
		Expect(validation.AbortValidationConfigMapField).To(Equal(c))
		Expect(validation.legacyExemption.Labels).To(Equal(map[string]string{d: e}))
	})

	Describe("exemptions file", func() {
		AfterEach(func() {
			common.ExemptionRules = nil
		})

		writeFile := func(name, content string) {
			_ = appFs.MkdirAll(configDirectory, 0755)
			_ = afero.WriteFile(appFs, filepath.Join(configDirectory, name), []byte(content), 0644)
		}

		It("loads rules", func() {
			writeFile(exemptionsFileName, "- name: gardener\n  labels:\n    managed-by: gardener\n  namespaces: [garden]\n  validators: [\"built-in:freshness\"]\n")
			_, err := NewValidation(ctx)
			Expect(err).To(Succeed())
			Expect(common.ExemptionRules).To(Equal([]common.ExemptionRule{{
				Name: "gardener", Labels: map[string]string{"managed-by": "gardener"},
				Namespaces: []string{"garden"}, Validators: []string{"built-in:freshness"},
			}}))
		})

		It("has no rules when the file is missing", func() {
			_, err := NewValidation(ctx)
			Expect(err).To(Succeed())
			Expect(common.ExemptionRules).To(BeEmpty())
		})

		It("fails on unknown fields", func() {
			writeFile(exemptionsFileName, "- name: x\n  labels: {a: b}\n  validator: [\"built-in:freshness\"]\n")
			_, err := NewValidation(ctx)
			Expect(err).To(HaveOccurred())
		})

		It("fails on rules without selectors", func() {
			writeFile(exemptionsFileName, "- name: x\n")
			_, err := NewValidation(ctx)
			Expect(err).To(HaveOccurred())
		})

		It("fails on duplicate names", func() {
			writeFile(exemptionsFileName, "- name: x\n  labels: {a: b}\n- name: x\n  labels: {c: d}\n")
			_, err := NewValidation(ctx)
			Expect(err).To(HaveOccurred())
		})

		It("uses the deprecated config.yaml field only when there is no exemptions file", func() {
			writeFile(configFileName, "exempt:\n  labelName: \"l\"\n  labelValue: \"v\"\n")
			_, err := NewValidation(ctx)
			Expect(err).To(Succeed())
			Expect(common.ExemptionRules).To(HaveLen(1))
			Expect(common.ExemptionRules[0].Name).To(Equal(common.LegacyExemptionRuleName))

			writeFile(exemptionsFileName, "- name: new\n  labels: {a: b}\n")
			_, err = NewValidation(ctx)
			Expect(err).To(Succeed())
			Expect(common.ExemptionRules).To(HaveLen(1))
			Expect(common.ExemptionRules[0].Name).To(Equal("new"))
		})
	})

	It("resolves config directory: CONFIG_DIR, then /config/, then pwd", func() {
		_ = appFs.MkdirAll(defaultConfigDirectory, 0755)

		Expect(ResolveConfigDirectory(appFs, "readinesslist.yaml")).To(Equal("."))

		_ = afero.WriteFile(appFs, filepath.Join(defaultConfigDirectory, "readinesslist.yaml"), []byte("[]"), 0644)
		Expect(ResolveConfigDirectory(appFs, "readinesslist.yaml")).To(Equal(defaultConfigDirectory))

		os.Setenv("CONFIG_DIR", "/custom/")
		Expect(ResolveConfigDirectory(appFs, "readinesslist.yaml")).To(Equal("/custom/"))
	})
})
