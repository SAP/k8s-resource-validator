package validation

import (
	"context"
	"fmt"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/go-logr/logr"
)

const LOGGER_NAME string = common.ComponentName

// LogFormat determines the shape of the log lines written by LogViolations().
type LogFormat int

const (
	// FormatLegacy is the default. It is deprecated: violations are written as two pre-formatted sentences.
	FormatLegacy LogFormat = iota
	// FormatStructured writes violations as separate key/value pairs.
	FormatStructured
)

type logOptions struct {
	format LogFormat
}

// LogOption customizes LogViolations().
type LogOption func(*logOptions)

// WithFormat sets the format of the violation log lines. The default is FormatLegacy, which is deprecated.
func WithFormat(format LogFormat) LogOption {
	return func(o *logOptions) { o.format = format }
}

/*
LogViolations() writes violations to a logger.
It is a convenience method. You may choose to write violations to the log in a different format.

ctx is expected to contain the logger

thresholdLevelForErrors specifies that violations of this level or below are considered errors; others are info

The default format (FormatLegacy) is deprecated; use WithFormat(FormatStructured).
*/
func LogViolations(ctx context.Context, violations []common.Violation, thresholdLevelForErrors int, opts ...LogOption) error {
	logger, err := logr.FromContext(ctx)
	if err != nil {
		return err
	}

	options := logOptions{format: FormatLegacy}
	for _, opt := range opts {
		opt(&options)
	}

	if options.format == FormatLegacy {
		common.LogSystem(logger, common.VerbosityWarning,
			"the legacy violation log format is deprecated; use WithFormat(FormatStructured)")
	}

	if len(violations) == 0 {
		if options.format == FormatStructured {
			common.LogSystem(logger, common.VerbositySkipped, "all resources are valid")
		} else {
			logger.V(common.VerbositySkipped).Info("all resources are valid")
		}
		return nil
	}

	for _, violation := range violations {
		isError := violation.Level <= thresholdLevelForErrors
		if options.format == FormatStructured {
			logStructured(logger, violation, isError)
		} else {
			logLegacy(logger, violation, isError)
		}
	}

	return nil
}

func logStructured(logger logr.Logger, violation common.Violation, isError bool) {
	severity := "info"
	if isError {
		severity = "error"
	}
	fields := []any{"component", common.ComponentName, "severity", severity, "verbosity", violation.Level}
	fields = append(fields, common.ResourceFields(
		violation.Resource.GetKind(), violation.Resource.GetName(), violation.Resource.GetNamespace())...)
	fields = append(fields, "validator", violation.ValidatorName, "details", violation.Message)

	if isError {
		logger.Error(nil, "violation", fields...)
	} else {
		logger.V(violation.Level).Info("violation", fields...)
	}
}

func logLegacy(logger logr.Logger, violation common.Violation, isError bool) {
	resourceString := fmt.Sprintf("name: %s; namespace: %s, kind: %s",
		violation.Resource.GetName(),
		violation.Resource.GetNamespace(),
		violation.Resource.GetKind(),
	)
	violationString := fmt.Sprintf("validator: %s; message: %s",
		violation.ValidatorName,
		violation.Message,
	)

	if isError {
		logger.Error(nil, "error violations", resourceString, violationString)
	} else {
		logger.V(violation.Level).Info("info violations", resourceString, violationString)
	}
}
