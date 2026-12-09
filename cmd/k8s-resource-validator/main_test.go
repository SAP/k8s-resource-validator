package main

import (
	"errors"
	"testing"

	"github.com/SAP/k8s-resource-validator/pkg/common"
)

func TestExitCode(t *testing.T) {
	errorViolation := common.Violation{Level: 0}
	infoViolation := common.Violation{Level: 1}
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
