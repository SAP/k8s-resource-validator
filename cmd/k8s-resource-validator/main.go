/*
Command k8s-resource-validator runs the built-in validators against a cluster.

This project is primarily a Go library; the CLI is a convenience built on top of it.
*/
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	stdlog "log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	"github.com/go-logr/stdr"
	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
	"github.com/spf13/afero"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/SAP/k8s-resource-validator/pkg/validation"
	"github.com/SAP/k8s-resource-validator/pkg/validators/allowed_pods"
	"github.com/SAP/k8s-resource-validator/pkg/validators/freshness"
	"github.com/SAP/k8s-resource-validator/pkg/validators/privileged_pods"
	"github.com/SAP/k8s-resource-validator/pkg/validators/readiness"
)

func main() {
	const outputUsage = "output format: text (key=value) or json (one JSON object per line; use 'jq -s .' to get an array)"
	output := flag.String("output", "text", outputUsage)
	flag.StringVar(output, "o", "text", "shorthand for --output")
	reportPath := flag.String("report", "", "write an HTML report to PATH; without a value, writes validator-<timestamp>.html to the current directory")
	flag.StringVar(reportPath, "r", "", "shorthand for --report")
	verbosityFlag := flag.Int("verbosity", -1, "log verbosity (0-3); overrides logging.verbosity in config.yaml")
	flag.CommandLine.Parse(withDefaultReportPath(os.Args[1:], time.Now()))

	appFs := afero.NewOsFs()
	configDir := validation.ResolveConfigDirectory(appFs, "config.yaml")
	k := koanf.New(".")
	_ = k.Load(file.Provider(filepath.Join(configDir, "config.yaml")), yaml.Parser())

	verbosity := common.VerbositySkipped
	if k.Exists("logging.verbosity") {
		verbosity = k.Int("logging.verbosity")
	}
	if *verbosityFlag >= 0 {
		verbosity = *verbosityFlag
	}

	logger, err := newLogger(*output, verbosity, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	logger, systemMessages := collectSystemMessages(logger)

	ctx := context.Background()
	ctx = logr.NewContext(ctx, logger)
	ctx = context.WithValue(ctx, common.FileSystemContextKey, appFs)

	// create validation instance
	validationInstance, err := validation.NewValidation(ctx)
	if err != nil {
		panic(err)
	}

	var freshnessThresholdInHours int32 = 24 * 28 // 4 weeks
	if k.Int("freshness.thresholdInHours") != 0 {
		freshnessThresholdInHours = int32(k.Int("freshness.thresholdInHours"))
	}

	// instantiate relevant validators
	var validatorList []common.Validator
	readinessValidator, err := readiness.NewReadinessValidator(ctx, validation.ResolveConfigDirectory(appFs, "readinesslist.yaml"), false)
	if err == nil {
		validatorList = append(validatorList, readinessValidator)
	}

	freshnessValidator, err := freshness.NewFreshnessValidator(ctx, freshnessThresholdInHours)
	if err == nil {
		validatorList = append(validatorList, freshnessValidator)
	}

	allowedPodsValidator, err := allowed_pods.NewAllowedPodsValidator(ctx, validation.ResolveConfigDirectory(appFs, "allowlist.yaml"))
	if err == nil {
		validatorList = append(validatorList, allowedPodsValidator)
	}

	privilegedPodsValidator, err := privileged_pods.NewPrivilegedPodsValidator(ctx)
	if err == nil {
		validatorList = append(validatorList, privilegedPodsValidator)
	}

	// optionally, set an abort function
	// validationInstance.SetAbortFunc(func() bool {
	// 	return len(validationInstance.Resources) == 0 // place your custom abort logic here
	// })

	// perform the validation
	violations, validateErr := validationInstance.ValidateDetailed(validatorList)
	validateErr = errors.Join(validateErr, validationInstance.GetCollectionError())

	clusterInfo := validation.ClusterInfo{Context: "unavailable", APIServerHost: "unavailable"}
	if validationInstance.Client != nil {
		clusterInfo = validationInstance.GetClusterInfo()
		logger.Info("target cluster", "component", common.ComponentName,
			"context", clusterInfo.Context, "apiServerHost", clusterInfo.APIServerHost)
	}

	// aggregate violations
	aggregatedViolations := getCustomViolations(violations)

	// log the violations
	err = validation.LogDetailedViolations(ctx, aggregatedViolations, errorThresholdLevel,
		validation.WithFormat(validation.FormatStructured))
	if err != nil {
		logger.Error(err, "failed to log violations")
	}

	if *reportPath != "" {
		reportErr := writeHTMLReport(*reportPath, aggregatedViolations, systemMessages.all(), validateErr, clusterInfo)
		if reportErr != nil {
			logger.Error(reportErr, "failed to write HTML report")
			if err == nil {
				err = reportErr
			}
		} else {
			logger.Info("HTML report written", "path", *reportPath)
		}
	}

	os.Exit(exitCode(validateErr, err, common.LegacyViolations(aggregatedViolations)))
}

// withDefaultReportPath gives --report/-r a default file name if it is not followed by a value,
// since the flag package can't express an optional value.
func withDefaultReportPath(args []string, now time.Time) []string {
	result := make([]string, 0, len(args))
	for i, arg := range args {
		if arg == "--" {
			result = append(result, args[i:]...)
			break
		}
		switch arg {
		case "-r", "--r", "-report", "--report":
			if i+1 == len(args) || strings.HasPrefix(args[i+1], "-") {
				arg += "=validator-" + now.Format("20060102-150405") + ".html"
			}
		}
		result = append(result, arg)
	}
	return result
}

const (
	exitOK              = 0
	exitViolations      = 1
	exitIncomplete      = 2
	errorThresholdLevel = common.VerbosityError
)

func exitCode(validateErr, logErr error, violations []common.Violation) int {
	if validateErr != nil || logErr != nil {
		return exitIncomplete
	}
	for _, violation := range violations {
		if violation.Level <= errorThresholdLevel {
			return exitViolations
		}
	}
	return exitOK
}

func newLogger(output string, verbosity int, destination io.Writer) (logr.Logger, error) {
	switch output {
	case "text":
		stdr.SetVerbosity(verbosity)
		return stdr.New(stdlog.New(destination, "", stdlog.LstdFlags)), nil
	case "json":
		logger := stdlog.New(destination, "", 0)
		return funcr.NewJSON(func(line string) { logger.Println(line) }, funcr.Options{
			Verbosity:    verbosity,
			LogTimestamp: true,
		}), nil
	default:
		return logr.Logger{}, fmt.Errorf("unsupported --output %q: use text or json", output)
	}
}

// perform custom post-validation manipulation, before sending violations to logger
func getCustomViolations(originalViolations []common.DetailedViolation) []common.DetailedViolation {
	customViolations := []common.DetailedViolation{}
	violationsGroupedByResource := common.GetDetailedViolationsGroupedByResource(originalViolations)
	for _, violationsPerResource := range violationsGroupedByResource {
		if len(violationsPerResource) == 1 {
			// ignore privileged pods if it's the only violation by a specific resource
			if violationsPerResource[0].ValidatorName != "built-in:privileged-pods" {
				customViolations = append(customViolations, violationsPerResource[0])
			}
		} else if len(violationsPerResource) > 1 {
			// elevate the violation level, if a specific resource caused more than one violation
			aggregatedViolation := common.DetailedViolation{}
			var validators, details strings.Builder
			for i, aViolation := range violationsPerResource {
				if i > 0 {
					validators.WriteString("+")
					details.WriteByte('\n')
				}
				validators.WriteString(aViolation.ValidatorName)
				aggregatedViolation.Details = common.MergeDetails(aggregatedViolation.Details, aViolation.Details...)
				aggregatedViolation.Suggestions = common.MergeSuggestions(aggregatedViolation.Suggestions, aViolation.Suggestions...)
				details.WriteString(aViolation.ValidatorName)
				details.WriteString(": ")
				details.WriteString(aViolation.Message)
			}
			aggregatedViolation.Violation = violationsPerResource[0].Violation
			aggregatedViolation.Level = 0 // set to highest severity
			aggregatedViolation.ValidatorName = validators.String()
			aggregatedViolation.Message = details.String()
			customViolations = append(customViolations, aggregatedViolation)
		}
	}

	return customViolations
}
