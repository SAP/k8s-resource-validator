package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/SAP/k8s-resource-validator/pkg/validation"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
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

func TestCLICollectionErrors(t *testing.T) {
	if os.Getenv("K8S_VALIDATOR_CLI_TEST_PROCESS") == "1" {
		os.Args = []string{"k8s-resource-validator", "--output=json", "--report", os.Getenv("K8S_VALIDATOR_TEST_REPORT")}
		main()
		return
	}

	for _, tt := range []struct {
		name           string
		collectionFail bool
		violation      bool
		wantExit       int
	}{
		{"complete collection", false, false, exitOK},
		{"collection failure without violations", true, false, exitIncomplete},
		{"collection failure with violations", true, true, exitIncomplete},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.Contains(r.URL.Path, "/configmaps/"),
					tt.collectionFail && strings.HasSuffix(r.URL.Path, "/gatewayclasses"):
					w.WriteHeader(http.StatusNotFound)
					fmt.Fprint(w, `{"apiVersion":"v1","kind":"Status","status":"Failure","reason":"NotFound","code":404,"message":"the server could not find the requested resource"}`)
				case tt.violation && r.URL.Path == "/api/v1/pods":
					fmt.Fprintf(w, `{"apiVersion":"v1","kind":"PodList","items":[{"apiVersion":"v1","kind":"Pod","metadata":{"name":"test-pod","namespace":"default","creationTimestamp":%q},"spec":{"containers":[{"name":"container","image":"test"}]}}]}`, time.Now().UTC().Format(time.RFC3339))
				default:
					fmt.Fprint(w, `{"apiVersion":"v1","kind":"List","items":[]}`)
				}
			}))
			defer server.Close()

			dir := t.TempDir()
			files := map[string]string{
				"kubeconfig":                   fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: test\n  cluster:\n    server: %s\ncontexts:\n- name: test\n  context:\n    cluster: test\ncurrent-context: test\n", server.URL),
				"additionalResourceTypes.yaml": "- group: gateway.networking.k8s.io\n  version: v1\n  resource: gatewayclasses\n",
				"readinesslist.yaml":           "[]\n",
				"allowlist.yaml":               "[]\n",
			}
			if tt.collectionFail {
				files["readinesslist.yaml"] = "- name: default\n  kind: GatewayClass\n"
			}
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			reportPath := filepath.Join(dir, "report.html")
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLICollectionErrors$")
			cmd.Env = append(os.Environ(),
				"K8S_VALIDATOR_CLI_TEST_PROCESS=1",
				"K8S_VALIDATOR_TEST_REPORT="+reportPath,
				"CONFIG_DIR="+dir,
				"KUBECONFIG="+filepath.Join(dir, "kubeconfig"),
				"KUBERNETES_SERVICE_HOST=",
				"KUBERNETES_SERVICE_PORT=")
			output, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("CLI timed out: %v\n%s", ctx.Err(), output)
			}
			if err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Fatalf("could not run CLI: %v", err)
				}
			}
			if got := cmd.ProcessState.ExitCode(); got != tt.wantExit {
				t.Fatalf("CLI exit code = %d, want %d\n%s", got, tt.wantExit, output)
			}
			if tt.violation && !bytes.Contains(output, []byte(`"msg":"violation"`)) {
				t.Errorf("CLI did not log violations before exiting:\n%s", output)
			}
			report, err := os.ReadFile(reportPath)
			if err != nil {
				t.Fatalf("CLI did not write report: %v\n%s", err, output)
			}
			if tt.collectionFail && (!bytes.Contains(report, []byte("Validation incomplete:")) ||
				!bytes.Contains(report, []byte("failed to list gatewayclasses"))) {
				t.Error("report does not mark collection failure as incomplete")
			}
			if tt.collectionFail {
				for name, content := range map[string][]byte{"logs": output, "report": report} {
					if !bytes.Contains(content, []byte("kind was not collected, so readiness was NOT checked")) {
						t.Errorf("%s does not explain that readiness was skipped because collection was unavailable", name)
					}
					if bytes.Contains(content, []byte("kind is not declared")) {
						t.Errorf("%s incorrectly claims the configured resource kind was not declared", name)
					}
					if bytes.Contains(content, []byte("readiness violation: resource not found")) {
						t.Errorf("%s reports a missing resource despite its collection failing", name)
					}
				}
			}
			if tt.violation && !bytes.Contains(report, []byte("test-pod")) {
				t.Error("report does not contain the collected violation")
			}
		})
	}
}

func TestGetCustomViolationsPreservesAggregatedDetails(t *testing.T) {
	firstResource := &unstructured.Unstructured{Object: map[string]interface{}{"kind": "Pod", "metadata": map[string]interface{}{"name": "proxy", "namespace": "system"}}}
	secondResource := firstResource.DeepCopy()
	violations := []common.DetailedViolation{
		{Violation: common.Violation{Message: "not in allowlist", Resource: firstResource, Level: common.VerbosityWarning, ValidatorName: "built-in:allowed-pods"}},
		{Violation: common.Violation{Message: "not ready", Resource: secondResource, Level: common.VerbosityWarning, ValidatorName: "built-in:readiness"}},
	}

	got := getCustomViolations(violations)
	if len(got) != 1 {
		t.Fatalf("getCustomViolations() returned %d violations, want 1", len(got))
	}
	if got[0].ValidatorName != "built-in:allowed-pods+built-in:readiness" {
		t.Errorf("aggregated validator = %q", got[0].ValidatorName)
	}
	if got[0].Message != "built-in:allowed-pods: not in allowlist\nbuilt-in:readiness: not ready" {
		t.Errorf("aggregated details = %q", got[0].Message)
	}
	if got[0].Level != common.VerbosityError {
		t.Errorf("aggregated level = %d, want error level", got[0].Level)
	}
}

func TestWriteHTMLReport(t *testing.T) {
	path := t.TempDir() + "/report.html"
	violations := []common.DetailedViolation{{
		Violation: common.Violation{
			Message:       "built-in:allowed-pods: not in allowlist\nbuilt-in:readiness: not ready",
			Resource:      &unstructured.Unstructured{Object: map[string]interface{}{"kind": "Pod", "metadata": map[string]interface{}{"name": "proxy", "namespace": "system"}}},
			Level:         common.VerbosityWarning,
			ValidatorName: "built-in:allowed-pods+built-in:readiness",
		},
	}, {
		Violation: common.Violation{
			Message:       "<script>alert('unsafe')</script>",
			Resource:      &unstructured.Unstructured{Object: map[string]interface{}{"kind": "Pod", "metadata": map[string]interface{}{"name": "proxy-2", "namespace": "system"}}},
			Level:         common.VerbosityError,
			ValidatorName: "built-in:freshness",
		},
	}}

	clusterInfo := validation.ClusterInfo{Context: "staging", APIServerHost: "api.example.test:6443"}
	if err := writeHTMLReport(path, violations, nil, nil, clusterInfo); err != nil {
		t.Fatalf("writeHTMLReport() error = %v", err)
	}
	output, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	report := string(output)
	headerLabels := []string{
		`<button type="button" class="sort-button">Severity</button>`,
		`<button type="button" class="sort-button">Namespace</button>`,
		`<button type="button" class="sort-button">Kind</button>`,
		`<button type="button" class="sort-button">Name</button>`,
		`<button type="button" class="sort-button">Details</button>`,
	}
	for _, want := range []string{
		"Status: <span",
		"Target cluster context <code>staging</code><br>Target API server <code>api.example.test:6443</code>",
		".cluster-info code { background: #f6f8fa;",
		"color: #0550ae;",
		"Violations found",
		"2 total violations: 1 error, 1 info-level violation.",
		"<li><span class=\"badge\">built-in:allowed-pods</span> not in allowlist</li><li><span class=\"badge\">built-in:readiness</span> not ready</li>",
		"<li><span class=\"badge\">built-in:freshness</span> &lt;script&gt;alert(&#39;unsafe&#39;)&lt;/script&gt;</li>",
		"&lt;script&gt;alert(&#39;unsafe&#39;)&lt;/script&gt;",
		"sortRows(0, 1)",
		`grid-template-columns: max-content 1em`,
		`white-space: nowrap`,
		`.sort-button::after { content: "↕";`,
		`th[aria-sort="ascending"] .sort-button::after { content: "↑";`,
	} {
		if !strings.Contains(report, want) {
			t.Errorf("HTML report does not contain %q", want)
		}
	}
	if strings.Contains(report, `>Validator</button>`) {
		t.Error("HTML report should not have a separate Validator column")
	}
	lastHeaderIndex := -1
	for _, label := range headerLabels {
		index := strings.Index(report, label)
		if index <= lastHeaderIndex {
			t.Errorf("HTML report columns are not in the expected order at %q", label)
			break
		}
		lastHeaderIndex = index
	}
	if strings.Contains(report, "Failed") {
		t.Error(`HTML report should use "Violations found" instead of "Failed"`)
	}
	if strings.Contains(report, "<script>alert") {
		t.Error("HTML report contains unescaped violation details")
	}
	if errorIndex, infoIndex := strings.Index(report, "<td>error</td>"), strings.Index(report, "<td>info</td>"); errorIndex < 0 || infoIndex < 0 || errorIndex > infoIndex {
		t.Error("HTML report should sort error-severity violations before info-severity violations")
	}

	placeholderPath := t.TempDir() + "/placeholder.html"
	if err := writeHTMLReport(placeholderPath, []common.DetailedViolation{{Violation: common.Violation{ValidatorName: "validator-x", Message: "aggregated violation"}}}, nil, nil, validation.ClusterInfo{}); err != nil {
		t.Fatalf("writeHTMLReport() with placeholder error = %v", err)
	}
	placeholderOutput, err := os.ReadFile(placeholderPath)
	if err != nil {
		t.Fatalf("ReadFile() placeholder report error = %v", err)
	}
	if strings.Contains(string(placeholderOutput), "aggregated violation") {
		t.Error("HTML report should omit the aggregated violation placeholder")
	}
	if !strings.Contains(string(placeholderOutput), "Target cluster context <code>unavailable</code><br>Target API server <code>unavailable</code>") {
		t.Error("HTML report should show unavailable cluster details when none are provided")
	}
}

func TestWriteHTMLReportDetailsAndSuggestions(t *testing.T) {
	pod := unstructured.Unstructured{}
	pod.SetKind("Pod")
	pod.SetName("p")
	violation := common.DetailedViolation{
		Violation: common.Violation{
			Resource:      &pod,
			ValidatorName: "built-in:allowed-pods",
			Message:       "NOT found in allowlist",
		},
		Details: []common.Detail{
			{Key: common.DetailImages, Values: []string{"img:1"}},
			{Key: common.DetailServiceAccount, Values: []string{"sa"}, Inline: true},
			{Key: common.DetailRoots, Values: []string{"Deployment ns/d"}, Validator: "built-in:allowed-pods"},
		},
		Suggestions: []common.Suggestion{{Validator: "built-in:allowed-pods", Intro: "Add `this`:", Snippet: "- kind: Deployment\n"}},
	}
	path := t.TempDir() + "/report.html"
	if err := writeHTMLReport(path, []common.DetailedViolation{violation}, nil, nil, validation.ClusterInfo{}); err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(path)
	for _, want := range []string{
		"<details><summary>images (1)</summary><pre>- img:1\n</pre></details>",
		"<span class=\"badge\">serviceAccount</span> sa",
		"<details><summary>💡 Add <code>this</code>:</summary><pre>- kind: Deployment\n</pre></details>",
	} {
		if !strings.Contains(string(content), want) {
			t.Errorf("report is missing %q", want)
		}
	}
	if strings.Contains(string(content), "Deployment ns/d") {
		t.Error("roots detail should be replaced by the allowlist suggestion")
	}
}

func TestWithDefaultReportPath(t *testing.T) {
	now := time.Date(2026, 12, 22, 13, 56, 55, 0, time.UTC)
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"bare at end", []string{"-r"}, []string{"-r=validator-20261222-135655.html"}},
		{"bare before flag", []string{"--report", "-o", "json"}, []string{"--report=validator-20261222-135655.html", "-o", "json"}},
		{"with value", []string{"-r", "out.html", "-o", "json"}, []string{"-r", "out.html", "-o", "json"}},
		{"with equals", []string{"-r=out.html"}, []string{"-r=out.html"}},
		{"after separator", []string{"--", "-r"}, []string{"--", "-r"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := withDefaultReportPath(tt.args, now); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSystemMessagesAreCollectedAndReported(t *testing.T) {
	var output bytes.Buffer
	logger, err := newLogger("text", common.VerbositySkipped, &output)
	if err != nil {
		t.Fatal(err)
	}
	logger, collector := collectSystemMessages(logger)

	common.LogSystem(logger, common.VerbositySkipped, "is exempt", common.ResourceFields("Pod", "p1", "ns1")...)
	common.LogSystem(logger, common.VerbosityValid, "too verbose")
	common.LogSystemError(logger, errors.New("boom"), "something failed", "path", "/x")
	logger.Info("target cluster", "component", common.ComponentName)

	messages := collector.all()
	if len(messages) != 2 {
		t.Fatalf("collected %d messages, want 2: %+v", len(messages), messages)
	}
	if messages[0].Kind != "Pod" || messages[0].Name != "p1" || messages[0].Namespace != "ns1" || messages[0].Details != "is exempt" {
		t.Errorf("unexpected first message %+v", messages[0])
	}
	if messages[1].Level != common.VerbosityError || messages[1].Details != "something failed: boom path=/x" {
		t.Errorf("unexpected second message %+v", messages[1])
	}
	if !strings.Contains(output.String(), "is exempt") {
		t.Errorf("logging through the wrapper must still reach the sink, got %q", output.String())
	}

	path := filepath.Join(t.TempDir(), "report.html")
	if err := writeHTMLReport(path, nil, messages, nil, validation.ClusterInfo{}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="#violations-heading"`, `href="#system-messages-heading"`, `id="system-messages"`, "is exempt", "something failed: boom path=/x"} {
		if !strings.Contains(string(content), want) {
			t.Errorf("report does not contain %q", want)
		}
	}
}
