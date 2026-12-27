package common

import "github.com/go-logr/logr"

const ComponentName = "k8s-resource-validator"

const (
	VerbosityError   = 0
	VerbosityWarning = 1
	VerbositySkipped = 2
	VerbosityValid   = 3
)

func ResourceFields(kind, name, namespace string) []any {
	return []any{"kind", kind, "name", name, "namespace", namespace}
}

func LogSystem(logger logr.Logger, verbosity int, details string, keysAndValues ...any) {
	logger.V(verbosity).Info("system", systemFields(details, keysAndValues)...)
}

func LogSystemError(logger logr.Logger, err error, details string, keysAndValues ...any) {
	logger.Error(err, "system", systemFields(details, keysAndValues)...)
}

func systemFields(details string, keysAndValues []any) []any {
	fields := []any{"component", ComponentName, "details", details}
	return append(fields, keysAndValues...)
}
