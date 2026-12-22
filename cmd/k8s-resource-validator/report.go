package main

import (
	"bytes"
	"fmt"
	"html/template"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/SAP/k8s-resource-validator/pkg/validation"
)

type htmlReport struct {
	GeneratedAt     string
	ClusterInfo     validation.ClusterInfo
	Status          string
	StatusClass     string
	Violations      []htmlViolation
	ErrorCount      int
	InfoCount       int
	ValidationError string
}

type htmlViolation struct {
	Severity  string
	Kind      string
	Name      string
	Namespace string
	Checks    []htmlCheck
	Facts     []htmlItem // describe the resource itself
}

type htmlCheck struct {
	Validator string
	Details   string
	Extras    []htmlItem // details specific to this validator
}

// htmlItem is a list entry. It is collapsed behind its text if it has a snippet or is marked collapsed.
type htmlItem struct {
	Label     string // shown as a badge before the text
	Text      string
	Snippet   string // shown as a preformatted block when expanded
	Collapsed bool
}

func htmlItems(detail common.Detail) []htmlItem {
	if !detail.Inline {
		var list strings.Builder
		for _, value := range detail.Values {
			list.WriteString("- " + value + "\n")
		}
		return []htmlItem{{Text: fmt.Sprintf("%s (%d)", detail.Key, len(detail.Values)), Snippet: list.String(), Collapsed: true}}
	}
	items := make([]htmlItem, 0, len(detail.Values))
	for _, value := range detail.Values {
		items = append(items, htmlItem{Label: detail.Key, Text: value})
	}
	return items
}

const htmlReportTemplate = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Kubernetes Resource Validator report</title>
  <style>
    body { font: 16px system-ui, sans-serif; margin: 2rem auto; max-width: 1200px; padding: 0 1rem; color: #24292f; }
    h1 { margin-bottom: 0.25rem; }
    .generated { color: #57606a; margin-top: 0; }
    .status { display: inline-block; border-radius: 0.4rem; font-weight: 600; padding: 0.25rem 0.6rem; }
    .pass { background: #dafbe1; color: #116329; }
    .warning { background: #fff8c5; color: #7d4e00; }
    .fail { background: #ffebe9; color: #cf222e; }
    .validation-error { background: #ffebe9; border-left: 4px solid #cf222e; padding: 0.75rem; }
    table { border-collapse: collapse; margin-top: 1rem; width: 100%; }
    th, td { border: 1px solid #d0d7de; padding: 0.6rem; text-align: left; vertical-align: top; }
    th { background: #f6f8fa; }
    .cluster-info code { background: #f6f8fa; border-radius: 0.25rem; color: #0550ae; overflow-wrap: anywhere; padding: 0.1em 0.3em; }
    ul { margin: 0; padding-left: 1.25rem; }
    .sort-button { align-items: center; background: none; border: 0; color: inherit; cursor: pointer; display: inline-grid; font: inherit; font-weight: 700; grid-template-columns: max-content 1em; column-gap: 0.35em; padding: 0; text-align: left; white-space: nowrap; }
    .sort-button::after { content: "↕"; color: #57606a; display: block; font-size: 0.8em; text-align: center; width: 1em; }
    th[aria-sort="ascending"] .sort-button::after { content: "↑"; }
    th[aria-sort="descending"] .sort-button::after { content: "↓"; }
    .sort-button:hover { text-decoration: underline; }
    .sort-button:focus-visible { outline: 2px solid #0969da; outline-offset: 2px; }
    .details { white-space: pre-wrap; }
    .details ul { list-style: none; margin: 0; padding: 0; }
    .details li { margin: 0.35rem 0; }
    .details ul ul { border-left: 2px solid #d0d7de; margin-left: 0.4rem; padding-left: 0.9rem; }
    .badge { background: #eaeef2; border-radius: 999px; font-size: 0.85em; font-weight: 600; padding: 0.1em 0.6em; }
    td { overflow-wrap: anywhere; }
    summary { cursor: pointer; list-style: none; }
    summary::-webkit-details-marker { display: none; }
    summary::before { border-bottom: 2px solid #57606a; border-right: 2px solid #57606a; content: ""; display: inline-block; height: 0.4em; margin-right: 0.7em; transform: translateY(-0.1em) rotate(-45deg); transition: transform 0.15s; width: 0.4em; }
    details[open] > summary::before { transform: translateY(-0.2em) rotate(45deg); }
    code { background: #f6f8fa; border-radius: 0.25rem; padding: 0.1em 0.3em; }
    pre { background: #f6f8fa; border-radius: 0.25rem; margin: 0.25rem 0; padding: 0.5rem; }
  </style>
</head>
<body>
  <h1>Kubernetes Resource Validator</h1>
  <p class="generated">Generated {{.GeneratedAt}}</p>
  <p class="cluster-info">Target cluster context <code>{{.ClusterInfo.Context}}</code><br>Target API server <code>{{.ClusterInfo.APIServerHost}}</code></p>
  <p>Status: <span class="status {{.StatusClass}}">{{.Status}}</span></p>
  <p>{{len .Violations}} total violations: {{.ErrorCount}} error{{if ne .ErrorCount 1}}s{{end}}, {{.InfoCount}} info-level violation{{if ne .InfoCount 1}}s{{end}}.</p>
  {{if .ValidationError}}<p class="validation-error">Validation incomplete: {{.ValidationError}}</p>{{end}}
  {{if .Violations}}
  <table id="violations">
    <thead>
      <tr>
        <th scope="col" aria-sort="ascending"><button type="button" class="sort-button">Severity</button></th>
        <th scope="col" aria-sort="none"><button type="button" class="sort-button">Namespace</button></th>
        <th scope="col" aria-sort="none"><button type="button" class="sort-button">Kind</button></th>
        <th scope="col" aria-sort="none"><button type="button" class="sort-button">Name</button></th>
        <th scope="col" aria-sort="none"><button type="button" class="sort-button">Details</button></th>
      </tr>
    </thead>
    <tbody>
      {{range .Violations}}
      <tr>
        <td>{{.Severity}}</td>
        <td>{{.Namespace}}</td>
        <td>{{.Kind}}</td>
        <td>{{.Name}}</td>
        <td class="details"><ul>{{range .Checks}}<li><span class="badge">{{.Validator}}</span>{{if .Details}} {{.Details}}{{end}}{{if .Extras}}<ul>{{template "items" .Extras}}</ul>{{end}}</li>{{end}}{{template "items" .Facts}}</ul></td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{else}}<p>No violations found.</p>{{end}}
  <script>
    const reportTable = document.getElementById("violations");
    if (reportTable) {
      const headers = Array.from(reportTable.tHead.rows[0].cells);
      // Size the columns to their content on load and on resize, then freeze them so that
      // expanding or collapsing a details section doesn't shift the layout.
      let resizeTimer;
      function lockColumnWidths() {
        reportTable.style.tableLayout = "";
        headers.forEach(header => { header.style.width = ""; });
        const widths = headers.map(header => header.getBoundingClientRect().width);
        headers.forEach((header, i) => { header.style.width = widths[i] + "px"; });
        reportTable.style.tableLayout = "fixed";
      }
      lockColumnWidths();
      window.addEventListener("resize", () => {
        clearTimeout(resizeTimer);
        resizeTimer = setTimeout(lockColumnWidths, 100);
      });
      function sortRows(column, direction) {
        const rows = Array.from(reportTable.tBodies[0].rows);
        rows.sort((left, right) => {
          const a = left.cells[column].textContent.trim();
          const b = right.cells[column].textContent.trim();
          return a.localeCompare(b, undefined, { numeric: true, sensitivity: "base" }) * direction;
        });
        rows.forEach(row => reportTable.tBodies[0].appendChild(row));
      }
      headers.forEach((header, index) => {
        header.querySelector("button").addEventListener("click", () => {
          const direction = header.getAttribute("aria-sort") === "ascending" ? -1 : 1;
          headers.forEach(cell => cell.setAttribute("aria-sort", "none"));
          header.setAttribute("aria-sort", direction === 1 ? "ascending" : "descending");
          sortRows(index, direction);
        });
      });
      sortRows(0, 1);
    }
  </script>
</body>
</html>
{{define "items"}}{{range .}}{{if or .Collapsed .Snippet}}<li><details><summary>{{if .Label}}<span class="badge">{{.Label}}</span> {{end}}{{code .Text}}</summary><pre>{{.Snippet}}</pre></details></li>{{else}}<li>{{if .Label}}<span class="badge">{{.Label}}</span> {{end}}{{code .Text}}</li>{{end}}{{end}}{{end}}
`

func writeHTMLReport(path string, violations []common.Violation, validationErr error, clusterInfo validation.ClusterInfo) error {
	if clusterInfo.Context == "" {
		clusterInfo.Context = "unavailable"
	}
	if clusterInfo.APIServerHost == "" {
		clusterInfo.APIServerHost = "unavailable"
	}
	report := htmlReport{
		GeneratedAt: time.Now().Format(time.RFC3339),
		ClusterInfo: clusterInfo,
		Violations:  make([]htmlViolation, 0, len(violations)),
	}
	for _, violation := range violations {
		entry := htmlViolation{
			Severity: "info",
			Kind:     "unknown",
			Name:     "unknown",
			Checks:   htmlChecks(violation.ValidatorName, violation.Message),
		}
		for _, detail := range violation.Details {
			if detail.Key == common.DetailRoots {
				continue // shown as an allowlist suggestion instead
			}
			if detail.Validator == "" {
				entry.Facts = append(entry.Facts, htmlItems(detail)...)
				continue
			}
			for i := range entry.Checks {
				if entry.Checks[i].Validator == detail.Validator {
					entry.Checks[i].Extras = append(entry.Checks[i].Extras, htmlItems(detail)...)
				}
			}
		}
		for _, suggestion := range violation.Suggestions {
			for i := range entry.Checks {
				if entry.Checks[i].Validator == suggestion.Validator {
					entry.Checks[i].Extras = append(entry.Checks[i].Extras, htmlItem{Text: "💡 " + suggestion.Intro, Snippet: suggestion.Snippet})
				}
			}
		}
		if violation.Level <= errorThresholdLevel {
			entry.Severity = "error"
			report.ErrorCount++
		} else {
			report.InfoCount++
		}
		if violation.Resource != nil {
			entry.Kind = violation.Resource.GetKind()
			entry.Name = violation.Resource.GetName()
			entry.Namespace = violation.Resource.GetNamespace()
		}
		report.Violations = append(report.Violations, entry)
	}

	switch {
	case validationErr != nil:
		report.Status = "Incomplete"
		report.StatusClass = "warning"
		report.ValidationError = validationErr.Error()
	case len(report.Violations) > 0:
		report.Status = "Violations found"
		report.StatusClass = "warning"
		if report.ErrorCount > 0 {
			report.StatusClass = "fail"
		}
	default:
		report.Status = "Passed"
		report.StatusClass = "pass"
	}

	sort.SliceStable(report.Violations, func(i, j int) bool {
		return report.Violations[i].Severity < report.Violations[j].Severity
	})

	tmpl, err := template.New("report").Funcs(template.FuncMap{"code": codeHTML}).Parse(htmlReportTemplate)
	if err != nil {
		return fmt.Errorf("parse HTML report template: %w", err)
	}
	var output bytes.Buffer
	if err := tmpl.Execute(&output, report); err != nil {
		return fmt.Errorf("render HTML report: %w", err)
	}
	if err := os.WriteFile(path, output.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write HTML report %q: %w", path, err)
	}
	return nil
}

func htmlChecks(validatorNames, message string) []htmlCheck {
	validators := strings.Split(validatorNames, "+")
	messages := []string{message}
	if len(validators) > 1 {
		messages = strings.SplitN(message, "\n", len(validators))
	}

	checks := make([]htmlCheck, 0, len(validators))
	for i, validator := range validators {
		details := ""
		if message != "aggregated violation" && i < len(messages) {
			details = messages[i]
			if len(validators) > 1 {
				details = strings.TrimPrefix(details, validator+": ")
			}
		}
		checks = append(checks, htmlCheck{Validator: validator, Details: details})
	}
	return checks
}

// codeHTML escapes text and renders `backtick` spans as <code>.
func codeHTML(text string) template.HTML {
	parts := strings.Split(text, "`")
	if len(parts)%2 == 0 {
		return template.HTML(template.HTMLEscapeString(text)) // unbalanced backticks
	}
	var out strings.Builder
	for i, part := range parts {
		if i%2 == 1 {
			out.WriteString("<code>" + template.HTMLEscapeString(part) + "</code>")
		} else {
			out.WriteString(template.HTMLEscapeString(part))
		}
	}
	return template.HTML(out.String())
}
