package validation

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSanitizeAPIServerHost(t *testing.T) {
	provider := K8SProvider{nil, nil}
	if provider.Dynamic != nil || provider.ClientSet != nil {
		t.Fatal("legacy positional K8SProvider literal should preserve its original fields")
	}

	tests := []struct {
		name string
		url  string
		want string
	}{
		{
			name: "host and port only",
			url:  "https://user:secret@api.example.test:6443/base/path?token=secret",
			want: "api.example.test:6443",
		},
		{
			name: "host without port",
			url:  "https://api.example.test/base/path",
			want: "api.example.test",
		},
		{
			name: "IPv6 host and port",
			url:  "https://[2001:db8::1]:6443/base/path",
			want: "[2001:db8::1]:6443",
		},
		{
			name: "invalid URL",
			url:  "not a URL",
			want: "unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitizeAPIServerHost(tt.url); got != tt.want {
				t.Errorf("sanitizeAPIServerHost(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
	}
}

func TestKubeContextName(t *testing.T) {
	tests := []struct {
		name        string
		currentText string
		want        string
	}{
		{
			name: "configured context",
			currentText: `apiVersion: v1
kind: Config
current-context: staging
`,
			want: "staging",
		},
		{
			name: "missing context",
			currentText: `apiVersion: v1
kind: Config
`,
			want: "unknown",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config")
			if err := os.WriteFile(path, []byte(tt.currentText), 0o600); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			if got := kubeContextName(path); got != tt.want {
				t.Errorf("kubeContextName() = %q, want %q", got, tt.want)
			}
		})
	}
}
