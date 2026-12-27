package common

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

var _ = Describe("PodDetails", func() {
	It("reports images, init images and service account", func() {
		pod := unstructured.Unstructured{Object: map[string]interface{}{
			"spec": map[string]interface{}{
				"serviceAccountName": "sa",
				"containers":         []interface{}{map[string]interface{}{"image": "a:1"}, map[string]interface{}{"image": "b:2"}},
				"initContainers":     []interface{}{map[string]interface{}{"image": "init:1"}},
			},
		}}
		Expect(PodDetails(pod)).To(Equal([]Detail{
			{Key: DetailImages, Values: []string{"a:1", "b:2"}},
			{Key: DetailInitImages, Values: []string{"init:1"}},
			{Key: DetailServiceAccount, Values: []string{"sa"}, Inline: true},
		}))
	})

	It("flags unreadable images and a missing service account", func() {
		pod := unstructured.Unstructured{Object: map[string]interface{}{
			"spec": map[string]interface{}{
				"containers": []interface{}{map[string]interface{}{"image": "a:1"}, map[string]interface{}{"name": "no-image"}},
			},
		}}
		Expect(PodDetails(pod)).To(Equal([]Detail{
			{Key: DetailImages, Values: []string{"a:1", "unreadable"}},
			{Key: DetailServiceAccount, Values: []string{"not provided"}, Inline: true},
		}))
	})
})
