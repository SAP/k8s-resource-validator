package common

import "github.com/go-logr/logr"

// ComponentName identifies log lines that originate in this project; it is the value of the "component" field.
const ComponentName = "k8s-resource-validator"

// Verbosity levels of log lines. A lower number is more severe.
const (
	// VerbosityError: violations that are errors
	VerbosityError = 0
	// VerbosityWarning: violations that are warnings/info; system warnings
	VerbosityWarning = 1
	// VerbositySkipped: skipped checks that may hide violations (e.g. exempt resources);
	// system messages about misconfiguration or missing configuration files
	VerbositySkipped = 2
	// VerbosityValid: checks that resulted in a valid state; system messages that things worked
	VerbosityValid = 3
)

const (
	systemMessage = "system"
)

// ResourceFields returns the key/value pairs that identify a resource in a log line.
func ResourceFields(kind, name, namespace string) []any {
	return []any{"kind", kind, "name", name, "namespace", namespace}
}

// LogSystem writes a system (non-violation) line: msg is "system" and the free text is in the "details" field.
func LogSystem(logger logr.Logger, verbosity int, details string, keysAndValues ...any) {
	logger.V(verbosity).Info(systemMessage, systemFields(details, keysAndValues)...)
}

// LogSystemError writes a system error line.
func LogSystemError(logger logr.Logger, err error, details string, keysAndValues ...any) {
	logger.Error(err, systemMessage, systemFields(details, keysAndValues)...)
}

func systemFields(details string, keysAndValues []any) []any {
	fields := []any{"component", ComponentName, "details", details}
	return append(fields, keysAndValues...)
}
