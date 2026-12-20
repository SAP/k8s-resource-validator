package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SAP/k8s-resource-validator/pkg/common"
)

func TestNewLoggerOutputFormats(t *testing.T) {
	tests := []struct {
		name      string
		format    string
		wantJSON  bool
		wantError bool
	}{
		{name: "text", format: "text"},
		{name: "json", format: "json", wantJSON: true},
		{name: "unsupported", format: "xml", wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			logger, err := newLogger(tt.format, common.VerbositySkipped, &output)
			if (err != nil) != tt.wantError {
				t.Fatalf("newLogger() error = %v, wantError %v", err, tt.wantError)
			}
			if err != nil {
				return
			}

			logger.Info("sample", "key", "value")
			line := strings.TrimSpace(output.String())
			if tt.wantJSON {
				var record map[string]interface{}
				if err := json.Unmarshal([]byte(line), &record); err != nil {
					t.Fatalf("JSON output is invalid: %v", err)
				}
				if record["msg"] != "sample" || record["key"] != "value" {
					t.Errorf("JSON output = %v, want sample message and key field", record)
				}
				if _, ok := record["ts"]; !ok {
					t.Errorf("JSON output has no timestamp: %v", record)
				}
				return
			}

			if !strings.Contains(line, "sample") || !strings.Contains(line, `"key"="value"`) {
				t.Errorf("text output = %q, want sample message and key field", line)
			}
		})
	}
}

func TestExitCode(t *testing.T) {
	errorViolation := common.Violation{Level: common.VerbosityError}
	infoViolation := common.Violation{Level: common.VerbosityWarning}
	someErr := errors.New("failed to list pods")

	tests := []struct {
		name        string
		validateErr error
		violations  []common.Violation
		want        int
	}{
		{"no violations", nil, nil, exitOK},
		{"info violations only", nil, []common.Violation{infoViolation}, exitOK},
		{"error violation", nil, []common.Violation{infoViolation, errorViolation}, exitViolations},
		{"incomplete check", someErr, nil, exitIncomplete},
		{"incomplete check wins over violations", someErr, []common.Violation{errorViolation}, exitIncomplete},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exitCode(tt.validateErr, nil, tt.violations); got != tt.want {
				t.Errorf("exitCode() = %d, want %d", got, tt.want)
			}
		})
	}
}
