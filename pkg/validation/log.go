package validation

import (
	"context"
	"fmt"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/go-logr/logr"
)

const LOGGER_NAME = common.ComponentName

type LogFormat int

const (
	FormatLegacy LogFormat = iota
	FormatStructured
)

type logOptions struct {
	format LogFormat
}

type LogOption func(*logOptions)

func WithFormat(format LogFormat) LogOption {
	return func(o *logOptions) { o.format = format }
}

// LogViolations writes violations to the logger using the legacy format.
//
// Deprecated: use LogDetailedViolations to log structured violations and select an output format.
func LogViolations(ctx context.Context, violations []common.Violation, thresholdLevelForErrors int) error {
	detailed := make([]common.DetailedViolation, len(violations))
	for i, violation := range violations {
		detailed[i] = common.DetailedViolation{Violation: violation}
	}
	return logDetailedViolations(ctx, detailed, thresholdLevelForErrors, logOptions{format: FormatLegacy})
}

// LogDetailedViolations writes detailed violations to the logger.
func LogDetailedViolations(ctx context.Context, violations []common.DetailedViolation, thresholdLevelForErrors int, opts ...LogOption) error {
	options := logOptions{format: FormatLegacy}
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	return logDetailedViolations(ctx, violations, thresholdLevelForErrors, options)
}

func logDetailedViolations(ctx context.Context, violations []common.DetailedViolation, thresholdLevelForErrors int, options logOptions) error {
	logger, err := logr.FromContext(ctx)
	if err != nil {
		return err
	}

	if options.format != FormatLegacy && options.format != FormatStructured {
		return fmt.Errorf("unsupported violation log format %d", options.format)
	}

	if len(violations) == 0 {
		if options.format == FormatStructured {
			common.LogSystem(logger, common.VerbositySkipped, "all resources are valid")
		} else {
			logger.WithName(LOGGER_NAME).V(common.VerbositySkipped).Info("all resources are valid")
		}
		return nil
	}

	for _, violation := range violations {
		if violation.Violation.Resource == nil {
			return fmt.Errorf("violation from validator %q has no resource", violation.ValidatorName)
		}
		isError := violation.Level <= thresholdLevelForErrors
		if options.format == FormatStructured {
			logStructured(logger, violation, isError)
		} else {
			logLegacy(logger.WithName(LOGGER_NAME), violation, isError)
		}
	}

	return nil
}

func logStructured(logger logr.Logger, violation common.DetailedViolation, isError bool) {
	severity := "info"
	if isError {
		severity = "error"
	}
	fields := []any{"component", common.ComponentName, "severity", severity, "verbosity", violation.Level}
	fields = append(fields, common.ResourceFields(
		violation.Resource.GetKind(), violation.Resource.GetName(), violation.Resource.GetNamespace())...)
	fields = append(fields, "validator", violation.ValidatorName, "details", violation.Message)
	for _, detail := range violation.Details {
		fields = append(fields, detail.Key, detail.Values)
	}

	if isError {
		logger.Error(nil, "violation", fields...)
	} else {
		logger.V(violation.Level).Info("violation", fields...)
	}
}

func logLegacy(logger logr.Logger, violation common.DetailedViolation, isError bool) {
	resourceString := fmt.Sprintf("name: %s; namespace: %s, kind: %s",
		violation.Resource.GetName(),
		violation.Resource.GetNamespace(),
		violation.Resource.GetKind(),
	)
	violationString := fmt.Sprintf("validator: %s; message: %s",
		violation.ValidatorName,
		violation.Message,
	)
	if len(violation.Details) > 0 {
		violationString += "; " + common.DetailsString(violation.Details)
	}

	if isError {
		logger.Error(nil, "error violations", resourceString, violationString)
	} else {
		logger.V(violation.Level).Info("info violations", resourceString, violationString)
	}
}
