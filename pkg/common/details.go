package common

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	DetailImages         = "images"
	DetailInitImages     = "initImages"
	DetailServiceAccount = "serviceAccount"
	DetailRoots          = "roots"
	DetailIssue          = "issue"
	notProvided          = "not provided"
	unreadable           = "unreadable"
)

// PodDetails describes a pod's container images, init container images and service account.
// Values that are missing or malformed are reported explicitly rather than omitted.
func PodDetails(pod unstructured.Unstructured) []Detail {
	details := []Detail{}
	if images, ok := readContainerImages(pod, "containers"); len(images) > 0 || !ok {
		details = append(details, Detail{Key: DetailImages, Values: markUnreadable(images, ok)})
	}
	if images, ok := readContainerImages(pod, "initContainers"); len(images) > 0 || !ok {
		details = append(details, Detail{Key: DetailInitImages, Values: markUnreadable(images, ok)})
	}

	serviceAccount, found, err := unstructured.NestedString(pod.Object, "spec", "serviceAccountName")
	switch {
	case err != nil:
		serviceAccount = unreadable
	case !found || serviceAccount == "":
		serviceAccount = notProvided
	}
	return append(details, Detail{Key: DetailServiceAccount, Values: []string{serviceAccount}, Inline: true})
}

func markUnreadable(images []string, ok bool) []string {
	if !ok {
		return append(images, unreadable)
	}
	return images
}

// readContainerImages returns the images under spec.<field>; ok is false if any entry couldn't be read.
func readContainerImages(pod unstructured.Unstructured, field string) (images []string, ok bool) {
	containers, _, err := unstructured.NestedSlice(pod.Object, "spec", field)
	if err != nil {
		return nil, false
	}

	ok = true
	for _, container := range containers {
		fields, isMap := container.(map[string]interface{})
		image, isString := "", false
		if isMap {
			image, isString = fields["image"].(string)
		}
		if !isString || image == "" {
			ok = false
			continue
		}
		images = append(images, image)
	}
	return images, ok
}

// MergeDetails appends details whose keys aren't already present.
func MergeDetails(existing []Detail, more ...Detail) []Detail {
	for _, detail := range more {
		duplicate := false
		for _, e := range existing {
			if e.Key == detail.Key && e.Validator == detail.Validator {
				duplicate = true
				break
			}
		}
		if !duplicate {
			existing = append(existing, detail)
		}
	}
	return existing
}

// DetailsString renders details as "key=value; key=value".
func DetailsString(details []Detail) string {
	out := ""
	for i, d := range details {
		if i > 0 {
			out += "; "
		}
		out += d.String()
	}
	return out
}
