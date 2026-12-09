/*
Command k8s-resource-validator is a CLI that runs the built-in validators against a cluster.

This project is primarily a Go library; the CLI is a convenience built on top of it.
*/
package main

import (
	"context"
	"flag"
	"fmt"
	stdlog "log"
	"os"
	"path/filepath"
	"strings"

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
	verbosityFlag := flag.Int("verbosity", -1, "log verbosity (0-3); overrides logging.verbosity in config.yaml")
	flag.Parse()

	// load configuration
	configDirectory := "."
	configDirectoryOverride := os.Getenv("CONFIG_DIR")
	if configDirectoryOverride != "" {
		configDirectory = configDirectoryOverride
	}

	k := koanf.New(".")

	k.Load(file.Provider(filepath.Join(configDirectory, "config.yaml")), yaml.Parser())

	verbosity := common.VerbositySkipped
	if k.Exists("logging.verbosity") {
		verbosity = k.Int("logging.verbosity")
	}
	if *verbosityFlag >= 0 {
		verbosity = *verbosityFlag
	}

	// initialize context with logger and file system
	ctx := context.Background()
	var logger logr.Logger
	switch *output {
	case "text":
		stdr.SetVerbosity(verbosity)
		logger = stdr.New(stdlog.New(os.Stderr, "", stdlog.LstdFlags))
	case "json":
		stderrLogger := stdlog.New(os.Stderr, "", 0)
		logger = funcr.NewJSON(func(obj string) { stderrLogger.Println(obj) },
			funcr.Options{Verbosity: verbosity, LogTimestamp: true})
	default:
		fmt.Fprintf(os.Stderr, "unsupported --output %q: use text or json\n", *output)
		os.Exit(2)
	}
	ctx = logr.NewContext(ctx, logger)

	appFs := afero.NewOsFs()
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
	readinessValidator, err := readiness.NewReadinessValidator(ctx, configDirectory, false)
	if err == nil {
		validatorList = append(validatorList, readinessValidator)
	}

	freshnessValidator, err := freshness.NewFreshnessValidator(ctx, freshnessThresholdInHours)
	if err == nil {
		validatorList = append(validatorList, freshnessValidator)
	}

	allowedPodsValidator, err := allowed_pods.NewAllowedPodsValidator(ctx, configDirectory)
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
	violations, validateErr := validationInstance.Validate(validatorList)

	// aggregate violations
	aggregatedViolations := getCustomViolations(violations)

	// log the violations
	err = validation.LogViolations(ctx, aggregatedViolations, errorThresholdLevel, validation.WithFormat(validation.FormatStructured))
	if err != nil {
		fmt.Println(err)
	}

	os.Exit(exitCode(validateErr, err, aggregatedViolations))
}

const (
	exitOK         = 0
	exitViolations = 1
	exitIncomplete = 2
)

// violations of this level or below are errors (see docs/decisions/exit-codes.md)
const errorThresholdLevel = 0

// exitCode returns exitIncomplete if the validation could not run completely, even if violations were found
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

// perform custom post-validation manipulation, before sending violations to logger
func getCustomViolations(originalViolations []common.Violation) []common.Violation {
	customViolations := []common.Violation{}
	violationsGroupedByResource := common.GetViolationsGroupedByResource(originalViolations)
	for _, violationsPerResource := range violationsGroupedByResource {
		if len(violationsPerResource) == 1 {
			// ignore privileged pods if it's the only violation by a specific resource
			if violationsPerResource[0].ValidatorName != "built-in:privileged-pods" {
				customViolations = append(customViolations, violationsPerResource[0])
			}
		} else if len(violationsPerResource) > 1 {
			// elevate the violation level, if a specific resource caused more than one violation
			aggregatedViolation := common.Violation{}
			var sb strings.Builder
			for i, aViolation := range violationsPerResource {
				if i > 0 {
					sb.WriteString("+")
				}
				sb.WriteString(aViolation.ValidatorName)
			}
			aggregatedViolation.Resource = violationsPerResource[0].Resource
			aggregatedViolation.Level = 0 // set to highest severity
			aggregatedViolation.ValidatorName = sb.String()
			aggregatedViolation.Message = "aggregated violation"
			customViolations = append(customViolations, aggregatedViolation)
		}
	}

	return customViolations
}
