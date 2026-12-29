package validation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/go-logr/logr"
	"github.com/spf13/afero"
	"gopkg.in/yaml.v3"

	koanfYaml "github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/rawbytes"
	"github.com/knadh/koanf/v2"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	additionalResourceTypesFile = "additionalResourceTypes.yaml"
	configFileName              = "config.yaml"
	exemptionsFileName          = "exemptions.yaml"
	defaultConfigDirectory      = "/config/"
)

type Validation struct {
	Client                            *K8SProvider
	Resources                         []unstructured.Unstructured
	AbortValidationConfigMapField     string
	AbortValidationConfigMapName      string
	AbortValidationConfigMapNamespace string
	abortFunc                         common.AbortFunc
	ctx                               context.Context
	appFs                             afero.Fs
	logger                            logr.Logger
	PreValidated                      bool
	clusterInfo                       ClusterInfo
	fetchErr                          error
	fetchedKinds                      map[string]bool
	legacyExemption                   *common.ExemptionRule
}

func NewValidation(ctx context.Context) (*Validation, error) {
	response := Validation{}
	response.ctx = ctx
	response.appFs = ctx.Value(common.FileSystemContextKey).(afero.Fs)
	logger, err := logr.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	response.logger = logger

	response.loadConfiguration()
	if err := response.loadExemptions(); err != nil {
		return nil, err
	}

	response.PreValidated = false

	// set default values
	response.AbortValidationConfigMapField = "deploying"
	response.AbortValidationConfigMapName = "landscape-state"
	response.AbortValidationConfigMapNamespace = "center"

	return &response, nil
}

/*
If this function is not called, a new client will be created in preValidate()
*/
func (v *Validation) SetContext(context context.Context) {
	v.ctx = context
}
func (v *Validation) SetAppFileSystem(appFs afero.Fs) {
	v.appFs = appFs
}
func (v *Validation) SetLogger(logger logr.Logger) {
	v.logger = logger
}

func (v *Validation) SetClient(client *K8SProvider) {
	v.Client = client
}

// GetClusterInfo returns the cluster metadata discovered when the client was created.
func (v *Validation) GetClusterInfo() ClusterInfo {
	return v.clusterInfo
}

// GetCollectionError returns resource-list errors from the most recent collection,
// or nil if no collection has run or all lists succeeded.
// These errors are logged but are not returned by Validate or ValidateDetailed.
func (v *Validation) GetCollectionError() error {
	return v.fetchErr
}

func (v *Validation) SetAbortFunc(abortFunc common.AbortFunc) {
	v.abortFunc = abortFunc
}

func (v *Validation) preValidate() (bool, error) {
	if !v.PreValidated {
		if v.Client == nil {
			var err error
			v.Client, v.clusterInfo, err = getClient()
			if err != nil {
				common.LogSystemError(v.logger, err, "unable to create client")
				return false, err
			}
		}

		additionalResourceTypes, err := v.readAdditionalResourceTypes(ResolveConfigDirectory(v.appFs, additionalResourceTypesFile))
		if err != nil {
			return false, err
		}

		v.Resources, v.fetchedKinds, v.fetchErr = fetchResources(v.ctx, *v.Client, additionalResourceTypes)

		if v.abortFunc == nil {
			shouldAbort, abortMessage, err := v.shouldAbortValidation(v.ctx, *v.Client)
			if err != nil {
				common.LogSystemError(v.logger, err, "error determining whether should abort the validation")
				return true, err
			}

			common.LogSystem(v.logger, common.VerbositySkipped, abortMessage)
			if shouldAbort {
				return true, nil
			}
		} else {
			return v.abortFunc()
		}

		v.PreValidated = true
	}

	return false, nil
}

/*
returns a slice of violations (empty if no violations are found).
Resource list failures are logged and skipped, not returned as errors.
*/
func (v *Validation) Validate(validators []common.Validator) ([]common.Violation, error) {
	violations, err := v.ValidateDetailed(validators)
	return common.LegacyViolations(violations), err
}

// ValidateDetailed returns violations with structured details and suggestions where available.
// Resource list failures are logged and skipped, not returned as errors.
func (v *Validation) ValidateDetailed(validators []common.Validator) ([]common.DetailedViolation, error) {
	var cumulativeErr error
	var violations []common.DetailedViolation

	aborted, err := v.preValidate()
	if err != nil {
		cumulativeErr = errors.Join(cumulativeErr, err)
		return violations, cumulativeErr
	}
	if aborted {
		return violations, cumulativeErr
	}

	v.warnAboutUnknownExemptionValidators(validators)

	for _, validator := range validators {
		func() {
			name := fmt.Sprintf("%T", validator)
			defer func() {
				if r := recover(); r != nil {
					panicErr := fmt.Errorf("validator %s panicked: %v", name, r)
					cumulativeErr = errors.Join(cumulativeErr, panicErr)
					common.LogSystemError(v.logger, panicErr, "validator panicked", "validator", name)
				}
			}()
			name = validator.GetName()
			if aware, ok := validator.(common.FetchedKindsAware); ok {
				aware.SetFetchedKinds(v.fetchedKinds)
			}
			var newViolations []common.DetailedViolation
			var err error
			if detailedValidator, ok := validator.(common.DetailedValidator); ok {
				newViolations, err = detailedValidator.ValidateDetailed(v.Resources)
			} else {
				var legacyViolations []common.Violation
				legacyViolations, err = validator.Validate(v.Resources)
				for _, violation := range legacyViolations {
					newViolations = append(newViolations, common.DetailedViolation{Violation: violation})
				}
			}
			if err != nil {
				cumulativeErr = errors.Join(cumulativeErr, err)
				common.LogSystemError(v.logger, err, "validator failed", "validator", name)
			}
			if len(newViolations) > 0 {
				violations = append(violations, newViolations...)
			}
		}()
	}

	resolveSuggestedResourceTypes(v.Client, violations)

	return violations, cumulativeErr
}

func (v *Validation) readAdditionalResourceTypes(dir string) ([]schema.GroupVersionResource, error) {
	var additionalResourceTypes []schema.GroupVersionResource

	additionalResourceTypesFullPath := filepath.Join(dir, additionalResourceTypesFile)

	content, err := afero.ReadFile(v.appFs, additionalResourceTypesFullPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			common.LogSystem(v.logger, common.VerbositySkipped, "couldn't find additional resource types file",
				"path", additionalResourceTypesFullPath)
			return nil, nil
		}
		common.LogSystemError(v.logger, err, "couldn't read additional resource types file",
			"path", additionalResourceTypesFullPath)
		return nil, err
	} else {
		err := yaml.Unmarshal(content, &additionalResourceTypes)
		if err != nil {
			common.LogSystemError(v.logger, err, "couldn't parse additional resource types file",
				"path", additionalResourceTypesFullPath)
			return nil, err
		}
	}

	return additionalResourceTypes, nil
}

/*
ResolveConfigDirectory returns the directory in which fileName is expected to be located.

If the CONFIG_DIR environment variable is set, it is used.
Otherwise, /config/ is used if fileName exists there, and the current directory is used if not.
*/
func ResolveConfigDirectory(appFs afero.Fs, fileName string) string {
	configDirectoryOverride := os.Getenv("CONFIG_DIR")
	if configDirectoryOverride != "" {
		return configDirectoryOverride
	}
	if exists, _ := afero.Exists(appFs, filepath.Join(defaultConfigDirectory, fileName)); exists {
		return defaultConfigDirectory
	}
	return "."
}

/*
	returns true if validation should be aborted. E.g. resources are currently being deployed.

return values:

	shouldAbort bool - true if should abort
	reason string    - reason for abortion
	err error        - in case an error occurred
*/
func (v *Validation) shouldAbortValidation(ctx context.Context, client K8SProvider) (bool, string, error) {
	configMap, err := client.ClientSet.CoreV1().ConfigMaps(v.AbortValidationConfigMapNamespace).Get(ctx, v.AbortValidationConfigMapName, metav1.GetOptions{})
	if err != nil {
		// if configMap not present, we perform validation anyway
		if k8sErrors.IsNotFound(err) {
			return false, fmt.Sprintf("Abort configMap %s not found: Resuming validation", v.AbortValidationConfigMapName), nil
		}
		return false, "", err
	}

	shouldAbort, ok := configMap.Data[v.AbortValidationConfigMapField]
	if !ok {
		// if field not present, we perform validation anyway
		return false, fmt.Sprintf("Field %s not found in abort configMap: Resuming validation", v.AbortValidationConfigMapField), nil
	}

	if string(shouldAbort) == "true" {
		message := fmt.Sprintf("Abort configMap %s set to \"true\": Aborting validation", v.AbortValidationConfigMapName)
		return true, message, nil
	}

	message := fmt.Sprintf("Abort configMap %s found, but field %s is NOT set to \"true\": Resuming validation", v.AbortValidationConfigMapName, v.AbortValidationConfigMapField)
	return false, message, nil
}

/*
loadExemptions sets common.ExemptionRules from exemptions.yaml.

The deprecated exempt field of config.yaml is only used if exemptions.yaml does not exist.
A missing file means there are no exemptions. A malformed file is an error.
*/
func (v *Validation) loadExemptions() error {
	common.ExemptionRules = nil

	path := filepath.Join(ResolveConfigDirectory(v.appFs, exemptionsFileName), exemptionsFileName)
	content, err := afero.ReadFile(v.appFs, path)
	fileExists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		common.LogSystemError(v.logger, err, "couldn't read exemptions file", "path", path)
		return err
	}

	if v.legacyExemption != nil {
		if fileExists {
			common.LogSystem(v.logger, common.VerbositySkipped,
				"ignoring deprecated exempt field in "+configFileName+" because "+exemptionsFileName+" exists",
				"path", path)
		} else {
			common.LogSystem(v.logger, common.VerbositySkipped,
				"the exempt field in "+configFileName+" is deprecated; move it to "+exemptionsFileName+
					" and restrict it to specific namespaces and validators")
			common.ExemptionRules = []common.ExemptionRule{*v.legacyExemption}
		}
	}

	if !fileExists {
		if v.legacyExemption == nil {
			common.LogSystem(v.logger, common.VerbositySkipped, "couldn't find exemptions file", "path", path)
		}
		return nil
	}

	var rules []common.ExemptionRule
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)
	if err := decoder.Decode(&rules); err != nil && !errors.Is(err, io.EOF) {
		common.LogSystemError(v.logger, err, "couldn't parse exemptions file", "path", path)
		return err
	}
	seen := map[string]bool{}
	for _, rule := range rules {
		if err := rule.Validate(); err != nil {
			common.LogSystemError(v.logger, err, "invalid exemptions file", "path", path)
			return err
		}
		if seen[rule.Name] {
			err := fmt.Errorf("duplicate exemption rule name %q", rule.Name)
			common.LogSystemError(v.logger, err, "invalid exemptions file", "path", path)
			return err
		}
		seen[rule.Name] = true
	}
	common.ExemptionRules = rules
	return nil
}

// warnAboutUnknownExemptionValidators logs exemption rules that refer to validators that are not being run,
// which usually indicates a typo.
func (v *Validation) warnAboutUnknownExemptionValidators(validators []common.Validator) {
	running := map[string]bool{}
	for _, validator := range validators {
		running[validator.GetName()] = true
	}
	for _, rule := range common.ExemptionRules {
		for _, name := range rule.Validators {
			if !running[name] {
				common.LogSystem(v.logger, common.VerbositySkipped, "exemption rule refers to a validator that is not being run",
					"exemption", rule.Name, "validator", name)
			}
		}
	}
}

func (v *Validation) loadConfiguration() {
	k := koanf.New(".")

	content, err := afero.ReadFile(v.appFs, filepath.Join(ResolveConfigDirectory(v.appFs, configFileName), configFileName))
	if err != nil {
		return
	}
	k.Load(rawbytes.Provider(content), koanfYaml.Parser())

	v.legacyExemption = nil
	if k.String("exempt.labelName") != "" {
		v.legacyExemption = &common.ExemptionRule{
			Name:   common.LegacyExemptionRuleName,
			Labels: map[string]string{k.String("exempt.labelName"): k.String("exempt.labelValue")},
		}
	}

	if k.String("abort.configMapName") != "" {
		v.AbortValidationConfigMapName = k.String("abort.configMapName")
	}

	if k.String("abort.configMapNamespace") != "" {
		v.AbortValidationConfigMapNamespace = k.String("abort.configMapNamespace")
	}

	if k.String("abort.configMapField") != "" {
		v.AbortValidationConfigMapField = k.String("abort.configMapField")
	}
}
