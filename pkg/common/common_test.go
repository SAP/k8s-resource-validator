package common

import (
	"context"
	"testing"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/testr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/afero"

	// "github.com/SAP/k8s-resource-validator/pkg/validators/fake"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

var (
	configDirectory string
	appFs           afero.Fs
	logger          logr.Logger
	ctx             context.Context
)

func TestCommon(t *testing.T) {
	RegisterFailHandler(Fail)
	suiteConfig, reporterConfig := GinkgoConfiguration()
	reporterConfig.JUnitReport = "tests.xml"
	RunSpecs(t, "Common Test Suite", suiteConfig, reporterConfig)
}

var _ = Describe("Utils", func() {
	BeforeEach(func() {
		configDirectory = "/config/"
	})

	Describe("Test utils", func() {
		BeforeEach(func() {
			ctx = context.Background()
			appFs = afero.NewMemMapFs()
			logger = testr.New(&testing.T{})
			ctx = logr.NewContext(ctx, logger)
			ctx = context.WithValue(ctx, FileSystemContextKey, appFs)
		})

		It("keeps the original positional Violation literal shape", func() {
			violation := Violation{"message", nil, 1, "validator"}
			Expect(violation.Message).To(Equal("message"))
			Expect(violation.ValidatorName).To(Equal("validator"))
		})

		It("resource is exempt", func() {
			ExemptPodLabelName = "label1"
			ExemptPodLabelValue = "exempt"
			var labels map[string]string = make(map[string]string)
			labels["label1"] = "exempt"

			resource := unstructured.Unstructured{
				Object: map[string]interface{}{
					"apiVersion": "v1",
					"kind":       KIND_POD,
					"metadata": map[string]interface{}{
						"name":      "name",
						"namespace": "namespace",
					},
				},
			}

			resource.SetLabels(labels)

			Expect(IsExempt(resource)).To(BeTrue())
			Expect(IsExemptForValidator(resource, "built-in:test")).To(BeTrue())
		})

		It("resource is not exempt when label does not match", func() {
			ExemptPodLabelName = "label1"
			ExemptPodLabelValue = "exempt"
			resource := unstructured.Unstructured{
				Object: map[string]interface{}{
					"apiVersion": "v1",
					"kind":       KIND_POD,
					"metadata": map[string]interface{}{
						"name":      "name",
						"namespace": "namespace",
					},
				},
			}

			Expect(IsExempt(resource)).To(BeFalse())
			Expect(IsExemptForValidator(resource, "built-in:test")).To(BeFalse())
		})

		It("resource is not exempt when ExemptPodLabelName is empty (default, opt-in disabled)", func() {
			ExemptPodLabelName = ""
			ExemptPodLabelValue = ""
			// Even if a pod carries what used to be the gardener exemption label,
			// it must NOT be treated as exempt when the operator has not configured exemptions.
			var labels map[string]string = make(map[string]string)
			labels["resources.gardener.cloud/managed-by"] = "gardener"

			resource := unstructured.Unstructured{
				Object: map[string]interface{}{
					"apiVersion": "v1",
					"kind":       KIND_POD,
					"metadata": map[string]interface{}{
						"name":      "name",
						"namespace": "namespace",
					},
				},
			}
			resource.SetLabels(labels)

			Expect(IsExempt(resource)).To(BeFalse())
			Expect(IsExemptForValidator(resource, "built-in:test")).To(BeFalse())
		})

		Describe("exemption rules", func() {
			var pod unstructured.Unstructured

			BeforeEach(func() {
				pod = unstructured.Unstructured{Object: map[string]interface{}{
					"apiVersion": "v1",
					"kind":       KIND_POD,
					"metadata":   map[string]interface{}{"name": "name", "namespace": "kube-system"},
				}}
				pod.SetLabels(map[string]string{"managed-by": "gardener"})
			})

			AfterEach(func() {
				ExemptionRules = nil
			})

			It("matches only the listed validators", func() {
				ExemptionRules = []ExemptionRule{{Name: "g", Labels: map[string]string{"managed-by": "gardener"}, Validators: []string{"built-in:freshness"}}}
				Expect(IsExemptForValidator(pod, "built-in:freshness")).To(BeTrue())
				Expect(IsExemptForValidator(pod, "built-in:privileged-pods")).To(BeFalse())
			})

			It("applies to all validators when none are listed", func() {
				ExemptionRules = []ExemptionRule{{Name: "g", Labels: map[string]string{"managed-by": "gardener"}}}
				Expect(IsExemptForValidator(pod, "built-in:privileged-pods")).To(BeTrue())
			})

			It("requires the namespace to match as well as the labels", func() {
				ExemptionRules = []ExemptionRule{{Name: "g", Labels: map[string]string{"managed-by": "gardener"}, Namespaces: []string{"garden"}}}
				Expect(IsExemptForValidator(pod, "built-in:freshness")).To(BeFalse())
				pod.SetNamespace("garden")
				Expect(IsExemptForValidator(pod, "built-in:freshness")).To(BeTrue())
			})

			It("requires all labels to match", func() {
				ExemptionRules = []ExemptionRule{{Name: "g", Labels: map[string]string{"managed-by": "gardener", "other": "x"}}}
				Expect(IsExemptForValidator(pod, "built-in:freshness")).To(BeFalse())
			})

			It("uses any matching rule", func() {
				ExemptionRules = []ExemptionRule{
					{Name: "kyma", Labels: map[string]string{"managed-by": "kyma"}},
					{Name: "gardener", Labels: map[string]string{"managed-by": "gardener"}},
				}
				rule, ok := FindExemption(pod, "built-in:freshness")
				Expect(ok).To(BeTrue())
				Expect(rule.Name).To(Equal("gardener"))
			})

			It("rejects rules without a name or selector", func() {
				Expect(ExemptionRule{Labels: map[string]string{"a": "b"}}.Validate()).NotTo(Succeed())
				Expect(ExemptionRule{Name: "x"}.Validate()).NotTo(Succeed())
				Expect(ExemptionRule{Name: "x", Namespaces: []string{"ns"}}.Validate()).To(Succeed())
			})
		})

		It("new violation", func() {
			resource := unstructured.Unstructured{
				Object: map[string]interface{}{
					"apiVersion": "v1",
					"kind":       KIND_POD,
					"metadata": map[string]interface{}{
						"name":      "name",
						"namespace": "namespace",
					},
				},
			}

			violationMessage := "message"
			violationLevel := 5
			validatorName := "validatorName"
			violation := NewViolation(resource, violationMessage, violationLevel, validatorName)

			Expect(violation.Level).To(Equal(violationLevel))
			Expect(violation.Message).To(Equal(violationMessage))
			Expect(violation.ValidatorName).To(Equal(violation.ValidatorName))
			Expect(violation.Resource.GetName()).To(Equal(violation.Resource.GetName()))
		})

		It("get pods", func() {
			podResource := unstructured.Unstructured{
				Object: map[string]interface{}{
					"apiVersion": "v1",
					"kind":       KIND_POD,
					"metadata": map[string]interface{}{
						"name":      "name",
						"namespace": "namespace",
					},
				},
			}

			otherResource := unstructured.Unstructured{
				Object: map[string]interface{}{
					"apiVersion": "v1",
					"kind":       KIND_REPLICA_SET,
					"metadata": map[string]interface{}{
						"name":      "name",
						"namespace": "namespace",
					},
				},
			}

			resources := []unstructured.Unstructured{podResource, otherResource}

			pods := GetPods(resources)
			Expect(len(pods)).To(Equal(1))
		})

		It("get owner references", func() {
			resource := unstructured.Unstructured{
				Object: map[string]interface{}{
					"apiVersion": "v1",
					"kind":       KIND_POD,
					"metadata": map[string]interface{}{
						"name":      "name",
						"namespace": "namespace",
					},
				},
			}

			ownerName := "owner"
			ownerResource := unstructured.Unstructured{
				Object: map[string]interface{}{
					"apiVersion": "v1",
					"kind":       KIND_REPLICA_SET,
					"metadata": map[string]interface{}{
						"name":      ownerName,
						"namespace": "namespace",
					},
				},
			}

			owner1 := metav1.OwnerReference{
				Kind: KIND_REPLICA_SET,
				Name: ownerName,
			}

			resource.SetOwnerReferences([]metav1.OwnerReference{owner1})

			resources := []unstructured.Unstructured{resource, ownerResource}

			foundOwner, err := GetOwnerReferences(resources, resource)
			Expect(err).To(Succeed())
			Expect(foundOwner[0].Name).To(Equal(ownerName))
		})

		It("group violations by resource", func() {
			validatorNameA := "a"
			validatorNameB := "b"

			resource1 := unstructured.Unstructured{
				Object: map[string]interface{}{
					"apiVersion": "v1",
					"kind":       KIND_POD,
					"metadata": map[string]interface{}{
						"name":      "pod1",
						"namespace": "namespace",
					},
				},
			}

			violation1 := Violation{Resource: &resource1, ValidatorName: validatorNameA}

			resource2 := unstructured.Unstructured{
				Object: map[string]interface{}{
					"apiVersion": "v1",
					"kind":       KIND_POD,
					"metadata": map[string]interface{}{
						"name":      "pod2",
						"namespace": "namespace",
					},
				},
			}

			violation2 := Violation{Resource: &resource2, ValidatorName: validatorNameA}

			violation3 := Violation{Resource: &resource2, ValidatorName: validatorNameB}

			violations := []Violation{violation1, violation2, violation3}
			groupedViolations := GetViolationsGroupedByResource(violations)
			Expect(len(groupedViolations)).To(Equal(2))
		})
	})
})
