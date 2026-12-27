package readiness

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/testr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/SAP/k8s-resource-validator/pkg/test_utils"
)

const (
	podName       = "name"
	namespace     = "namespace"
	containerName = "test-container"
)

var (
	configDirectory string
	appFs           afero.Fs
	logger          logr.Logger
	ctx             context.Context
)

func TestReadinessValidator(t *testing.T) {
	RegisterFailHandler(Fail)
	suiteConfig, reporterConfig := GinkgoConfiguration()
	reporterConfig.JUnitReport = "tests.xml"
	RunSpecs(t, "Readiness Validator Test Suite", suiteConfig, reporterConfig)
}

var _ = Describe("Readiness", func() {
	var (
		readinessUnstructuredResource unstructured.Unstructured
	)

	BeforeEach(func() {
		readinessUnstructuredResource = test_utils.CreateUnstructuredPodResource(false, podName, namespace, containerName)
		configDirectory = "/config/"
	})

	Describe("Fresh Resources", func() {
		BeforeEach(func() {
			ctx = context.Background()
			appFs = afero.NewMemMapFs()
			logger = testr.New(&testing.T{})
			ctx = logr.NewContext(ctx, logger)
			ctx = context.WithValue(ctx, common.FileSystemContextKey, appFs)

			readinessListItemsAsString := fmt.Sprintf("- name: %s\n  namespace: %s\n  kind: %s\n",
				podName, namespace, common.KIND_POD,
			)
			_ = appFs.MkdirAll(configDirectory, 0755)
			_ = afero.WriteFile(appFs, filepath.Join(configDirectory, readinesslistFile), []byte(readinessListItemsAsString), 0644)
		})

		It("pod is ready (conditions)", func() {
			readinessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			readyCondition := make(map[string]interface{})
			readyCondition["type"] = "Ready"
			readyCondition["status"] = "True"
			readyConditions := []interface{}{readyCondition}
			unstructured.SetNestedField(readinessUnstructuredResource.Object, readyConditions, "status", "conditions")

			violationsArray, err := readinessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(0))
		})

		It("pod is ready (ready is true)", func() {
			readinessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			unstructured.SetNestedField(readinessUnstructuredResource.Object, true, "status", "ready")

			violationsArray, err := readinessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(0))
		})

		It("pod is not ready (conditions)", func() {
			readinessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			readyCondition := make(map[string]interface{})
			readyCondition["type"] = "Ready"
			readyCondition["status"] = "False"
			readyConditions := []interface{}{readyCondition}
			unstructured.SetNestedField(readinessUnstructuredResource.Object, readyConditions, "status", "conditions")

			violationsArray, err := readinessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(1))
		})

		It("pod is not ready (missing status)", func() {
			freshnessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			violationsArray, err := freshnessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(1))
		})

		It("could not read readiness file", func() {
			freshnessValidator, err := NewReadinessValidator(ctx, "/doesnotexist/", false)
			Expect(err).To(Succeed())

			violationsArray, err := freshnessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(HaveOccurred())
			Expect(violationsArray).To(HaveLen(0))
		})

		It("could not parse readiness file", func() {
			freshnessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			readinessListItemsAsString := "-- "
			_ = afero.WriteFile(appFs, filepath.Join(configDirectory, readinesslistFile), []byte(readinessListItemsAsString), 0644)

			violationsArray, err := freshnessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(HaveOccurred())
			Expect(violationsArray).To(HaveLen(0))
		})

		It("resource in readiness list not found", func() {
			readinessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			readinessListItemsAsString := fmt.Sprintf("- name: %s\n  namespace: %s\n  kind: %s\n",
				"doesnotexist", namespace, common.KIND_POD,
			)
			_ = afero.WriteFile(appFs, filepath.Join(configDirectory, readinesslistFile), []byte(readinessListItemsAsString), 0644)

			violationsArray, err := readinessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(1))
			Expect(violationsArray[0].Message).To(Equal("readiness violation: resource not found"))
		})

		It("resource kind not declared in additional resource types is not checked", func() {
			readinessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			readinessListItemsAsString := fmt.Sprintf("- name: %s\n  namespace: %s\n  kind: %s\n",
				"default", namespace, "Istio",
			)
			_ = afero.WriteFile(appFs, filepath.Join(configDirectory, readinesslistFile), []byte(readinessListItemsAsString), 0644)
			readinessValidator.(common.FetchedKindsAware).SetFetchedKinds(map[string]bool{common.KIND_POD: true})

			violationsArray, err := readinessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(0))
		})

		It("condition entry is a scalar (not a map) - treated as not ready, no panic", func() {
			readinessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			// scalar string instead of map[string]interface{}
			unstructured.SetNestedField(readinessUnstructuredResource.Object, []interface{}{"scalar-string"}, "status", "conditions")

			violationsArray, err := readinessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(1))
		})

		It("condition entry is null - treated as not ready, no panic", func() {
			readinessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			unstructured.SetNestedField(readinessUnstructuredResource.Object, []interface{}{nil}, "status", "conditions")

			violationsArray, err := readinessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(1))
		})

		It("condition entry has missing type field - treated as not ready, no panic", func() {
			readinessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			condition := map[string]interface{}{
				"status": "True",
				// "type" field intentionally omitted
			}
			unstructured.SetNestedField(readinessUnstructuredResource.Object, []interface{}{condition}, "status", "conditions")

			violationsArray, err := readinessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(1))
		})

		It("condition entry has wrong-type fields (non-string type/status) - treated as not ready, no panic", func() {
			readinessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			// Bypass SetNestedField (which rejects non-string values) by writing directly into the object map.
			condition := map[string]interface{}{
				"type":   42,    // int instead of string
				"status": false, // bool instead of string
			}
			status := map[string]interface{}{"conditions": []interface{}{condition}}
			readinessUnstructuredResource.Object["status"] = status

			violationsArray, err := readinessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(1))
		})

		It("mixed valid and malformed condition entries - still finds Ready=True", func() {
			readinessValidator, err := NewReadinessValidator(ctx, configDirectory, false)
			Expect(err).To(Succeed())

			// Bypass SetNestedField for entries with non-string values.
			malformed := map[string]interface{}{"type": 99, "status": nil}
			ready := map[string]interface{}{"type": "Ready", "status": "True"}
			status := map[string]interface{}{
				"conditions": []interface{}{"scalar", nil, malformed, ready},
			}
			readinessUnstructuredResource.Object["status"] = status

			violationsArray, err := readinessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(0))
		})

		It("resource in readiness list not found, but ignoring", func() {
			readinessValidator, err := NewReadinessValidator(ctx, configDirectory, true)
			Expect(err).To(Succeed())

			readinessListItemsAsString := fmt.Sprintf("- name: %s\n  namespace: %s\n  kind: %s\n",
				"doesnotexist", namespace, common.KIND_POD,
			)
			_ = afero.WriteFile(appFs, filepath.Join(configDirectory, readinesslistFile), []byte(readinessListItemsAsString), 0644)

			violationsArray, err := readinessValidator.Validate([]unstructured.Unstructured{readinessUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(0))
		})
	})
})
