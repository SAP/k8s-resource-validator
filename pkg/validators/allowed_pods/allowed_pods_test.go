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

		It("pod with ownerReference lacking controller=true is NOT allowed via owner", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			ownerUID := types.UID("rs1-uid-5678")
			// Controller field is nil (not set) — should not confer trust.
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
			Expect(violationsArray).To(HaveLen(1))
		})

		It("pod is NOT in allowlist", func() {
			allowedPodsValidator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			allowedPodUnstructuredResource.SetName("not-allowed")
			allowedPodUnstructuredResource.Object["spec"] = map[string]interface{}{
				"containers": []interface{}{
					map[string]interface{}{"name": "app", "image": "example/app:v1"},
					map[string]interface{}{"name": "sidecar", "image": "example/sidecar:v2"},
				},
				"initContainers": []interface{}{
					map[string]interface{}{"name": "init", "image": "example/init:v1"},
				},
				"serviceAccountName": "test-account",
			}
			Expect(allowedPodUnstructuredResource.GetOwnerReferences()).To(BeEmpty())
			result := checkAllowlist(
				[]unstructured.Unstructured{allowedPodUnstructuredResource},
				nil,
				allowedPodUnstructuredResource,
			)

			Expect(result.allowed).To(BeFalse())
			Expect(result.roots).To(HaveLen(1))
			Expect(result.roots[0].GetKind()).To(Equal(common.KIND_POD))
			Expect(result.roots[0].GetName()).To(Equal("not-allowed"))
			Expect(result.roots[0].GetNamespace()).To(Equal(namespace))
			Expect(result.issues).To(BeEmpty())
			violationsArray, err := allowedPodsValidator.Validate([]unstructured.Unstructured{allowedPodUnstructuredResource})
			Expect(err).To(Succeed())
			Expect(violationsArray).To(HaveLen(1))
			Expect(violationsArray[0].Resource.GetKind()).To(Equal(common.KIND_POD))
			Expect(violationsArray[0].Resource.GetName()).To(Equal("not-allowed"))
			Expect(violationsArray[0].Resource.GetNamespace()).To(Equal(namespace))
			Expect(violationsArray[0].Message).To(Equal(
				"NOT found in allowlist; roots=[Pod namespace/not-allowed]; " +
					"images=[example/app:v1, example/sidecar:v2]; " +
					"initImages=[example/init:v1]; serviceAccount=test-account",
			))

			allowedPods := allowedPodsValidator.(*AllowedPodsValidator).allowedPods
			Expect(allowedPods).To(HaveLen(0))
		})

		It("keeps readable images when some container data is malformed", func() {
			pod := makeTestResource("v1", "Pod", "test-pod", namespace)
			pod.Object["spec"] = map[string]interface{}{
				"containers": []interface{}{
					map[string]interface{}{"name": "app", "image": "example/app:v1"},
					"invalid-container",
					map[string]interface{}{"name": "missing-image"},
				},
			}

			validator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			violations, err := validator.Validate([]unstructured.Unstructured{pod})
			Expect(err).To(Succeed())
			Expect(violations).To(HaveLen(1))
			Expect(violations[0].Message).To(Equal(
				"NOT found in allowlist; roots=[Pod namespace/test-pod]; " +
					"images=[example/app:v1]; some container images could not be read; " +
					"serviceAccount=not provided",
			))
		})

		It("returns the Deployment root of an unlisted pod ownership chain", func() {
			deployment := makeTestResource("apps/v1", "Deployment", "example-deployment", namespace)

			replicaSet := makeTestResource("apps/v1", "ReplicaSet", "example-rs", namespace)
			replicaSet.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(deployment),
			})

			pod := allowedPodUnstructuredResource
			pod.SetName("example-pod")
			pod.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(replicaSet),
			})

			result := checkAllowlist(
				[]unstructured.Unstructured{pod, replicaSet, deployment},
				nil,
				pod,
			)

			Expect(result.allowed).To(BeFalse())
			Expect(result.roots).To(HaveLen(1))
			Expect(result.roots[0].GetKind()).To(Equal("Deployment"))
			Expect(result.roots[0].GetName()).To(Equal(deployment.GetName()))
			Expect(result.roots[0].GetNamespace()).To(Equal(namespace))
			Expect(result.issues).To(BeEmpty())
		})

		It("resolves a cluster-scoped owner of a namespaced resource", func() {
			gatewayClass := makeTestResource(
				"gateway.networking.k8s.io/v1", "GatewayClass", "test-class", "",
			)
			gatewayClass.SetUID("gatewayclass-uid")

			deployment := makeTestResource("apps/v1", "Deployment", "test-deployment", namespace)
			deployment.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(gatewayClass),
			})

			result := checkAllowlist(
				[]unstructured.Unstructured{deployment, gatewayClass},
				nil,
				deployment,
			)

			Expect(result.allowed).To(BeFalse())
			Expect(result.roots).To(HaveLen(1))
			Expect(result.roots[0].GetKind()).To(Equal("GatewayClass"))
			Expect(result.roots[0].GetName()).To(Equal(gatewayClass.GetName()))
			Expect(result.roots[0].GetNamespace()).To(BeEmpty())
			Expect(result.issues).To(BeEmpty())
		})

		It("rejects an allowlisted owner from another namespace", func() {
			owner := makeTestResource("apps/v1", "Deployment", "test-owner", "other-namespace")
			owner.SetUID("owner-uid")

			pod := makeTestResource("v1", "Pod", "test-pod", namespace)
			pod.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(owner),
			})

			result := checkAllowlist(
				[]unstructured.Unstructured{pod, owner},
				[]unstructured.Unstructured{owner},
				pod,
			)

			Expect(result.allowed).To(BeFalse())
			Expect(result.roots).To(BeEmpty())
			Expect(result.issues).To(ConsistOf(
				"Pod namespace/test-pod references Deployment namespace/test-owner: " +
					"cross-namespace owner reference (child=namespace, owner=other-namespace)",
			))
		})

		It("does not follow a replacement owner with a different UID", func() {
			cronJob := makeTestResource("batch/v1", "CronJob", "cleanup", namespace)

			job := makeTestResource("batch/v1", "Job", "cleanup-123", namespace)
			job.SetUID("new-job-uid")
			job.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(cronJob),
			})

			jobReference := makeTestOwnerReference(job)
			jobReference.UID = "old-job-uid"
			pod := allowedPodUnstructuredResource
			pod.SetName("cleanup-pod")
			pod.SetOwnerReferences([]metav1.OwnerReference{
				jobReference,
			})

			result := checkAllowlist(
				[]unstructured.Unstructured{pod, job, cronJob},
				[]unstructured.Unstructured{cronJob},
				pod,
			)

			Expect(result.allowed).To(BeFalse())
			Expect(result.roots).To(BeEmpty())
			Expect(result.issues).To(ConsistOf(
				"Pod namespace/cleanup-pod references Job namespace/cleanup-123: " +
					"owner UID mismatch (referenced=old-job-uid, collected=new-job-uid)",
			))
		})

		It("returns both roots when all owner paths are unlisted", func() {
			firstOwner := makeTestResource("apps/v1", "Deployment", "first-owner", namespace)

			secondOwner := makeTestResource("apps/v1", "Deployment", "second-owner", namespace)

			pod := allowedPodUnstructuredResource
			pod.SetName("unlisted-pod")
			pod.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(firstOwner),
				makeTestOwnerReference(secondOwner),
			})

			result := checkAllowlist(
				[]unstructured.Unstructured{pod, firstOwner, secondOwner},
				nil,
				pod,
			)

			Expect(result.allowed).To(BeFalse())
			Expect(result.roots).To(HaveLen(2))
			rootNames := []string{}
			for _, root := range result.roots {
				Expect(root.GetKind()).To(Equal("Deployment"))
				Expect(root.GetNamespace()).To(Equal(namespace))
				rootNames = append(rootNames, root.GetName())
			}
			Expect(rootNames).To(ConsistOf("first-owner", "second-owner"))
			Expect(result.issues).To(BeEmpty())
		})

		It("accepts a pod when one owner path cycles and another is allowlisted", func() {
			firstOwner := makeTestResource("apps/v1", "Deployment", "first-owner", namespace)
			firstOwner.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(firstOwner),
			})

			secondOwner := makeTestResource("apps/v1", "Deployment", "second-owner", namespace)

			pod := allowedPodUnstructuredResource
			pod.SetName("example-pod")
			pod.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(firstOwner),
				makeTestOwnerReference(secondOwner),
			})

			result := checkAllowlist(
				[]unstructured.Unstructured{pod, firstOwner, secondOwner},
				[]unstructured.Unstructured{secondOwner},
				pod,
			)

			Expect(result.allowed).To(BeTrue())
			Expect(result.roots).To(BeEmpty())
			Expect(result.issues).To(BeEmpty())
		})

		It("returns a shared root only once", func() {
			deployment := makeTestResource("apps/v1", "Deployment", "shared-root", namespace)

			firstOwner := makeTestResource("apps/v1", "ReplicaSet", "first-owner", namespace)

			secondOwner := makeTestResource("apps/v1", "ReplicaSet", "second-owner", namespace)

			rootReference := []metav1.OwnerReference{
				makeTestOwnerReference(deployment),
			}
			firstOwner.SetOwnerReferences(rootReference)
			secondOwner.SetOwnerReferences(rootReference)

			pod := allowedPodUnstructuredResource
			pod.SetName("example-pod")
			pod.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(firstOwner),
				makeTestOwnerReference(secondOwner),
			})

			result := checkAllowlist(
				[]unstructured.Unstructured{pod, firstOwner, secondOwner, deployment},
				nil,
				pod,
			)

			Expect(result.allowed).To(BeFalse())
			Expect(result.roots).To(HaveLen(1))
			Expect(result.roots[0].GetKind()).To(Equal("Deployment"))
			Expect(result.roots[0].GetName()).To(Equal("shared-root"))
			Expect(result.roots[0].GetNamespace()).To(Equal(namespace))
			Expect(result.issues).To(BeEmpty())
		})

		It("reports the last resolved object and its missing owner", func() {
			missingCronJob := makeTestResource("batch/v1", "CronJob", "cleanup", namespace)
			job := makeTestResource("batch/v1", "Job", "cleanup-123", namespace)
			job.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(missingCronJob),
			})

			pod := allowedPodUnstructuredResource
			pod.SetName("cleanup-pod")
			pod.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(job),
			})

			result := checkAllowlist(
				[]unstructured.Unstructured{pod, job},
				nil,
				pod,
			)

			Expect(result.allowed).To(BeFalse())
			Expect(result.roots).To(BeEmpty())
			Expect(result.issues).To(HaveLen(1))
			Expect(result.issues[0]).To(ContainSubstring("Job namespace/cleanup-123"))
			Expect(result.issues[0]).To(ContainSubstring("CronJob namespace/cleanup"))
			Expect(result.issues[0]).To(ContainSubstring("not found in collected resources"))
			validator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			violations, err := validator.Validate([]unstructured.Unstructured{pod, job})
			Expect(err).To(Succeed())
			Expect(violations).To(HaveLen(1))
			Expect(violations[0].Message).To(ContainSubstring(
				"NOT found in allowlist; root=unknown; " +
					"issue=Job namespace/cleanup-123 references CronJob namespace/cleanup: " +
					"owner not found in collected resources",
			))
		})

		It("reports an ownership cycle and continues validating other pods", func() {
			firstOwner := makeTestResource("apps/v1", "Deployment", "owner-a", namespace)
			firstOwner.SetUID("owner-a-uid")

			secondOwner := makeTestResource("apps/v1", "Deployment", "owner-b", namespace)
			secondOwner.SetUID("owner-b-uid")

			firstOwner.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(secondOwner),
			})
			secondOwner.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(firstOwner),
			})

			pod := makeTestResource("v1", "Pod", "cycle-pod", namespace)
			pod.SetOwnerReferences([]metav1.OwnerReference{
				makeTestOwnerReference(firstOwner),
			})
			otherPod := makeTestResource("v1", "Pod", "other-pod", namespace)

			validator, err := NewAllowedPodsValidator(ctx, configDirectory)
			Expect(err).To(Succeed())

			violations, err := validator.Validate([]unstructured.Unstructured{
				pod, otherPod, firstOwner, secondOwner,
			})
			Expect(err).To(Succeed())
			Expect(violations).To(HaveLen(2))
			Expect(violations[0].Resource.GetName()).To(Equal("cycle-pod"))
			Expect(violations[0].Message).To(ContainSubstring(
				"issue=ownership cycle detected at Deployment " + namespace + "/owner-a",
			))
			Expect(violations[1].Resource.GetName()).To(Equal("other-pod"))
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

func makeTestResource(apiVersion, kind, name, namespace string) unstructured.Unstructured {
	resource := unstructured.Unstructured{}
	resource.SetAPIVersion(apiVersion)
	resource.SetKind(kind)
	resource.SetName(name)
	resource.SetNamespace(namespace)
	resource.SetUID(types.UID(
		fmt.Sprintf("%s/%s/%s", kind, namespace, name),
	))
	return resource
}

func makeTestOwnerReference(resource unstructured.Unstructured) metav1.OwnerReference {
	return *metav1.NewControllerRef(&resource, resource.GroupVersionKind())
}
