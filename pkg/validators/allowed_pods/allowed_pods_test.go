package allowed_pods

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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/SAP/k8s-resource-validator/pkg/test_utils"
)

const (
	podName       = "name"
	namespace     = "namespace"
	containerName = "test-container"

	replicaSetName = "rs1"
)

var (
	configDirectory string
	appFs           afero.Fs
	logger          logr.Logger
	ctx             context.Context
)

func TestAllowedPodsValidator(t *testing.T) {
	RegisterFailHandler(Fail)
	suiteConfig, reporterConfig := GinkgoConfiguration()
	reporterConfig.JUnitReport = "tests.xml"
	RunSpecs(t, "Allowed Pods Validator Test Suite", suiteConfig, reporterConfig)
}

var _ = Describe("Allowed Pods", func() {
	var (
		allowedPodUnstructuredResource unstructured.Unstructured
	)

	BeforeEach(func() {
		allowedPodUnstructuredResource = test_utils.CreateUnstructuredPodResource(false, podName, namespace, containerName)
		configDirectory = "/config/"
	})

	Describe("Allowed Pods", func() {
		BeforeEach(func() {
			ctx = context.Background()
			appFs = afero.NewMemMapFs()
			logger = testr.New(&testing.T{})
			ctx = logr.NewContext(ctx, logger)
			ctx = context.WithValue(ctx, common.FileSystemContextKey, appFs)
			allowedListItemsAsString := fmt.Sprintf("- name: %s\n  namespace: %s\n  kind: %s\n- name: %s\n  namespace: %s\n  kind: %s\n",
				podName, namespace, common.KIND_POD,
				replicaSetName, namespace, common.KIND_REPLICA_SET,
			)
			_ = appFs.MkdirAll(configDirectory, 0755)
			_ = afero.WriteFile(appFs, filepath.Join(configDirectory, allowlistFile), []byte(allowedListItemsAsString), 0644)
		})

		It("pod is in allowlist", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())
			violationsArray, err := allowedPodsValidator.Validate([]unstructured.Unstructured{allowedPodUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(0))

			allowedPods := allowedPodsValidator.(*AllowedPodsValidator).allowedPods
			Expect(allowedPods).To(HaveLen(1))
		})

		It("pod's owner is in allowlist", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			ownerUID := types.UID("rs1-uid-1234")
			isController := true
			owner1 := metav1.OwnerReference{
				Kind:       common.KIND_REPLICA_SET,
				Name:       replicaSetName,
				UID:        ownerUID,
				Controller: &isController,
			}

			ownerResource := unstructured.Unstructured{}
			ownerResource.SetKind(common.KIND_REPLICA_SET)
			ownerResource.SetName(replicaSetName)
			ownerResource.SetNamespace(namespace)
			ownerResource.SetUID(ownerUID)

			allowedPodUnstructuredResource.SetName("not-allowed")
			allowedPodUnstructuredResource.SetNamespace(namespace)
			allowedPodUnstructuredResource.SetOwnerReferences([]metav1.OwnerReference{owner1})
			violationsArray, err := allowedPodsValidator.Validate([]unstructured.Unstructured{allowedPodUnstructuredResource, ownerResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(0))

			allowedPods := allowedPodsValidator.(*AllowedPodsValidator).allowedPods
			Expect(allowedPods).To(HaveLen(1))
		})

		It("pod with a cluster-scoped owner in allowlist is allowed by matching UID", func() {
			allowlist := "- name: cluster-owner\n  kind: ClusterRole\n"
			Expect(afero.WriteFile(appFs, filepath.Join(configDirectory, allowlistFile), []byte(allowlist), 0644)).To(Succeed())

			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			ownerUID := types.UID("cluster-owner-uid")
			pod := test_utils.CreateUnstructuredPodResource(false, "not-allowed", namespace, containerName)
			pod.SetOwnerReferences([]metav1.OwnerReference{{
				APIVersion: "rbac.authorization.k8s.io/v1",
				Kind:       "ClusterRole",
				Name:       "cluster-owner",
				UID:        ownerUID,
			}})
			owner := unstructured.Unstructured{}
			owner.SetAPIVersion("rbac.authorization.k8s.io/v1")
			owner.SetKind("ClusterRole")
			owner.SetName("cluster-owner")
			owner.SetUID(ownerUID)

			violations, err := allowedPodsValidator.(common.DetailedValidator).ValidateDetailed([]unstructured.Unstructured{pod, owner})
			Expect(err).To(Succeed())
			Expect(violations).To(BeEmpty())
			Expect(allowedPodsValidator.(*AllowedPodsValidator).allowedPods).To(HaveLen(1))
		})

		It("pod with a cluster-scoped owner and mismatched UID is NOT allowed", func() {
			allowlist := "- name: cluster-owner\n  kind: ClusterRole\n"
			Expect(afero.WriteFile(appFs, filepath.Join(configDirectory, allowlistFile), []byte(allowlist), 0644)).To(Succeed())

			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			pod := test_utils.CreateUnstructuredPodResource(false, "not-allowed", namespace, containerName)
			pod.SetOwnerReferences([]metav1.OwnerReference{{
				Kind: "ClusterRole",
				Name: "cluster-owner",
				UID:  "referenced-uid",
			}})
			owner := unstructured.Unstructured{}
			owner.SetKind("ClusterRole")
			owner.SetName("cluster-owner")
			owner.SetUID("collected-uid")

			violations, err := allowedPodsValidator.(common.DetailedValidator).ValidateDetailed([]unstructured.Unstructured{pod, owner})
			Expect(err).To(Succeed())
			Expect(violations).To(HaveLen(1))
			Expect(violations[0].Details).To(ContainElement(common.Detail{
				Key:       common.DetailIssue,
				Values:    []string{"Pod " + namespace + "/not-allowed references ClusterRole cluster-owner: owner UID mismatch (referenced=referenced-uid, collected=collected-uid)"},
				Validator: ValidatorName,
				Inline:    true,
			}))
		})

		It("pod with a namespaced owner in another namespace is NOT allowed", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			ownerUID := types.UID("other-namespace-owner")
			pod := test_utils.CreateUnstructuredPodResource(false, "not-allowed", namespace, containerName)
			pod.SetOwnerReferences([]metav1.OwnerReference{{
				Kind: common.KIND_REPLICA_SET,
				Name: replicaSetName,
				UID:  ownerUID,
			}})
			owner := unstructured.Unstructured{}
			owner.SetKind(common.KIND_REPLICA_SET)
			owner.SetName(replicaSetName)
			owner.SetNamespace("other-namespace")
			owner.SetUID(ownerUID)

			violations, err := allowedPodsValidator.(common.DetailedValidator).ValidateDetailed([]unstructured.Unstructured{pod, owner})
			Expect(err).To(Succeed())
			Expect(violations).To(HaveLen(1))
			Expect(violations[0].Details).To(ContainElement(common.Detail{
				Key:       common.DetailIssue,
				Values:    []string{"Pod " + namespace + "/not-allowed references ReplicaSet " + replicaSetName + ": owner is in a different namespace (other-namespace)"},
				Validator: ValidatorName,
				Inline:    true,
			}))
		})

		It("pod with fake ownerReference (UID mismatch) is NOT allowed", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			isController := true
			// Pod claims to be owned by the allowlisted ReplicaSet, but UID does not match.
			owner1 := metav1.OwnerReference{
				Kind:       common.KIND_REPLICA_SET,
				Name:       replicaSetName,
				UID:        types.UID("attacker-controlled-uid"),
				Controller: &isController,
			}

			ownerResource := unstructured.Unstructured{}
			ownerResource.SetKind(common.KIND_REPLICA_SET)
			ownerResource.SetName(replicaSetName)
			ownerResource.SetNamespace(namespace)
			ownerResource.SetUID("real-uid-9999")

			allowedPodUnstructuredResource.SetName("not-allowed")
			allowedPodUnstructuredResource.SetNamespace(namespace)
			allowedPodUnstructuredResource.SetOwnerReferences([]metav1.OwnerReference{owner1})
			violationsArray, err := allowedPodsValidator.Validate([]unstructured.Unstructured{allowedPodUnstructuredResource, ownerResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(1))
		})

		It("pod with fake ownerReference (owner absent from resources) is NOT allowed", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			isController := true
			// Pod claims to be owned by the allowlisted ReplicaSet, but no such resource
			// is present in the submitted manifests.
			owner1 := metav1.OwnerReference{
				Kind:       common.KIND_REPLICA_SET,
				Name:       replicaSetName,
				UID:        types.UID("any-uid"),
				Controller: &isController,
			}

			allowedPodUnstructuredResource.SetName("not-allowed")
			allowedPodUnstructuredResource.SetNamespace(namespace)
			allowedPodUnstructuredResource.SetOwnerReferences([]metav1.OwnerReference{owner1})
			// Owner resource intentionally NOT included in the resources slice.
			violationsArray, err := allowedPodsValidator.Validate([]unstructured.Unstructured{allowedPodUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(1))
		})

		It("pod with ownerReference lacking controller=true is allowed via owner", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			ownerUID := types.UID("rs1-uid-5678")
			// The controller flag is self-asserted, so it is not required.
			owner1 := metav1.OwnerReference{
				Kind: common.KIND_REPLICA_SET,
				Name: replicaSetName,
				UID:  ownerUID,
			}

			ownerResource := unstructured.Unstructured{}
			ownerResource.SetKind(common.KIND_REPLICA_SET)
			ownerResource.SetName(replicaSetName)
			ownerResource.SetNamespace(namespace)
			ownerResource.SetUID(ownerUID)

			allowedPodUnstructuredResource.SetName("not-allowed")
			allowedPodUnstructuredResource.SetNamespace(namespace)
			allowedPodUnstructuredResource.SetOwnerReferences([]metav1.OwnerReference{owner1})
			violationsArray, err := allowedPodsValidator.Validate([]unstructured.Unstructured{allowedPodUnstructuredResource, ownerResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(0))
		})

		It("violation reports roots, images and service account", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			rs := unstructured.Unstructured{}
			rs.SetKind(common.KIND_REPLICA_SET)
			rs.SetName("other-rs")
			rs.SetNamespace(namespace)
			rs.SetUID("rs-uid")

			pod := unstructured.Unstructured{}
			pod.SetKind(common.KIND_POD)
			pod.SetName("not-allowed")
			pod.SetNamespace(namespace)
			pod.SetOwnerReferences([]metav1.OwnerReference{{Kind: common.KIND_REPLICA_SET, Name: "other-rs", UID: "rs-uid"}})
			Expect(unstructured.SetNestedField(pod.Object, "my-sa", "spec", "serviceAccountName")).To(Succeed())
			Expect(unstructured.SetNestedSlice(pod.Object, []interface{}{map[string]interface{}{"image": "img:1"}}, "spec", "containers")).To(Succeed())

			violations, err := allowedPodsValidator.(common.DetailedValidator).ValidateDetailed([]unstructured.Unstructured{pod, rs})
			Expect(err).To(Succeed())
			Expect(violations).To(HaveLen(1))
			Expect(violations[0].Details).To(ContainElements(
				common.Detail{Key: common.DetailRoots, Values: []string{"ReplicaSet " + namespace + "/other-rs"}, Validator: ValidatorName},
				common.Detail{Key: common.DetailImages, Values: []string{"img:1"}},
				common.Detail{Key: common.DetailServiceAccount, Values: []string{"my-sa"}, Inline: true},
			))
		})

		It("reports an issue for a UID mismatch and terminates on ownership cycles", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			a := unstructured.Unstructured{}
			a.SetKind("Foo")
			a.SetName("a")
			a.SetNamespace(namespace)
			a.SetUID("a-uid")
			a.SetOwnerReferences([]metav1.OwnerReference{{Kind: "Foo", Name: "b", UID: "b-uid"}})
			b := a.DeepCopy()
			b.SetName("b")
			b.SetUID("b-uid")
			b.SetOwnerReferences([]metav1.OwnerReference{{Kind: "Foo", Name: "a", UID: "a-uid"}})

			pod := unstructured.Unstructured{}
			pod.SetKind(common.KIND_POD)
			pod.SetName("not-allowed")
			pod.SetNamespace(namespace)
			pod.SetOwnerReferences([]metav1.OwnerReference{
				{Kind: "Foo", Name: "a", UID: "a-uid"},
				{Kind: common.KIND_REPLICA_SET, Name: replicaSetName, UID: "wrong"},
			})
			rs := unstructured.Unstructured{}
			rs.SetKind(common.KIND_REPLICA_SET)
			rs.SetName(replicaSetName)
			rs.SetNamespace(namespace)
			rs.SetUID("right")

			violations, err := allowedPodsValidator.(common.DetailedValidator).ValidateDetailed([]unstructured.Unstructured{pod, a, *b, rs})
			Expect(err).To(Succeed())
			Expect(violations).To(HaveLen(1))
			Expect(violations[0].Details).To(ContainElement(common.Detail{
				Key:       common.DetailIssue,
				Values:    []string{"Pod " + namespace + "/not-allowed references ReplicaSet " + replicaSetName + ": owner UID mismatch (referenced=wrong, collected=right)"},
				Validator: ValidatorName,
				Inline:    true,
			}))
		})

		It("suggests the resource type and root when the owner's kind was not fetched", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())
			allowedPodsValidator.(*AllowedPodsValidator).SetFetchedKinds(map[string]bool{common.KIND_POD: true})

			pod := unstructured.Unstructured{}
			pod.SetKind(common.KIND_POD)
			pod.SetName("not-allowed")
			pod.SetNamespace(namespace)
			pod.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "example.io/v1alpha1", Kind: "Widget", Name: "w", UID: "u"}})

			violations, err := allowedPodsValidator.(common.DetailedValidator).ValidateDetailed([]unstructured.Unstructured{pod})
			Expect(err).To(Succeed())
			Expect(violations).To(HaveLen(1))
			Expect(violations[0].Suggestions).To(HaveLen(2))
			Expect(violations[0].Suggestions[0].Snippet).To(Equal("- kind: Pod\n  name: not-allowed\n  namespace: " + namespace + "\n"))
			Expect(violations[0].Suggestions[1].Type).To(Equal(&common.ResourceType{Group: "example.io", Version: "v1alpha1", Kind: "Widget"}))
			Expect(violations[0].Suggestions[1].Snippet).To(ContainSubstring("resource: <plural of Widget>"))
		})

		It("pod is NOT in allowlist", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			allowedPodUnstructuredResource.SetName("not-allowed")
			violationsArray, err := allowedPodsValidator.Validate([]unstructured.Unstructured{allowedPodUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(1))

			allowedPods := allowedPodsValidator.(*AllowedPodsValidator).allowedPods
			Expect(allowedPods).To(HaveLen(0))
		})

		It("pod is NOT in allowlist, but is exempt", func() {
			common.ExemptPodLabelName = "label1"
			common.ExemptPodLabelValue = "exempt"
			labels := make(map[string]string)
			labels["label1"] = "exempt"

			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			allowedPodUnstructuredResource.SetName("not-allowed-but-exempt")
			allowedPodUnstructuredResource.SetLabels(labels)

			violationsArray, err := allowedPodsValidator.Validate([]unstructured.Unstructured{allowedPodUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(0))

			allowedPods := allowedPodsValidator.(*AllowedPodsValidator).allowedPods
			Expect(allowedPods).To(HaveLen(0))
		})

		It("allowlist not found", func() {
			appFs.Remove(filepath.Join(configDirectory, allowlistFile))
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			allowedPodUnstructuredResource.SetName("not-allowed")
			violationsArray, err := allowedPodsValidator.Validate([]unstructured.Unstructured{allowedPodUnstructuredResource})
			Expect(err).To(HaveOccurred())
			Expect(violationsArray).To(HaveLen(0))

			allowedPods := allowedPodsValidator.(*AllowedPodsValidator).allowedPods
			Expect(allowedPods).To(HaveLen(0))
		})
	})
})
