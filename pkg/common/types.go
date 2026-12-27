package common

import (
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type FileSystemContextKeyType string

const FileSystemContextKey FileSystemContextKeyType = "fs"

type Validator interface {
	/*
		The return violations slice is non-nil if invalid resources were found
		The return error is non-nil if another type of error was encountered
	*/
	Validate(resources []unstructured.Unstructured) (violations []Violation, err error)
	GetName() string
}

// DetailedValidator is an optional interface implemented by validators that return structured
// details and suggestions in addition to the legacy Violation fields.
type DetailedValidator interface {
	ValidateDetailed(resources []unstructured.Unstructured) (violations []DetailedViolation, err error)
}

/*
FetchedKindsAware is an optional interface for validators that need to know which resource kinds were fetched.
Validation calls SetFetchedKinds() before calling Validate().
*/
type FetchedKindsAware interface {
	SetFetchedKinds(kinds map[string]bool)
}

type Violation struct {
	Message       string                     // an error describing the violation
	Resource      *unstructured.Unstructured // the violating resource
	Level         int                        // verbosity level: 0 is the most severe
	ValidatorName string
}

// DetailedViolation extends Violation with structured details and suggestions.
type DetailedViolation struct {
	Violation
	Details     []Detail
	Suggestions []Suggestion
}

// LegacyViolations returns the Violation portion of detailed results.
func LegacyViolations(violations []DetailedViolation) []Violation {
	if len(violations) == 0 {
		return nil
	}
	legacy := make([]Violation, len(violations))
	for i := range violations {
		legacy[i] = violations[i].Violation
	}
	return legacy
}

// Detail is a named list of values describing a violation, such as container images.
type Detail struct {
	Key       string
	Values    []string
	Validator string // empty if the detail describes the resource; otherwise the validator it belongs to
	Inline    bool   // render each value on its own line as "[key] value", rather than a key with nested values
}

// String renders the detail as key=value, or key=[v1, v2] for multiple values.
func (d Detail) String() string {
	if len(d.Values) == 1 {
		return d.Key + "=" + d.Values[0]
	}
	return d.Key + "=[" + strings.Join(d.Values, ", ") + "]"
}

type AbortFunc func() (bool, error)

// Suggestion is a configuration change that may resolve a violation. It is only shown in the HTML report.
type Suggestion struct {
	Validator string        // the validator whose check the suggestion belongs to
	Intro     string        // for example "You can add these root resources to the allowlist.yaml file:"
	Snippet   string        // YAML to add to the configuration file
	Type      *ResourceType // set if the suggestion is to add a resource type
}

// ResourceType identifies a resource type to add to additionalResourceTypes.yaml.
type ResourceType struct {
	Group    string
	Version  string
	Kind     string
	Resource string // the plural name; empty if unknown
}
