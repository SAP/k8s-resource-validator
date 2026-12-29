# Exit Codes

Status: implemented.

## Context

Originally, the CLI discarded the error returned by `Validate` and exited with 0 even when validation failed. Exit code `2` was only used for an invalid `--output` value.

A validator is typically used in scripts and CI, where the exit code is the main signal for violations and validation errors.

This applies to the CLI. Library users decide their own exit behavior. Both `Validate` and `ValidateDetailed` preserve the library's log-and-continue behavior for resource-list failures, including unavailable APIs. Returning these failures as errors would prevent existing consumers from processing the violations that were collected.

## Decision

| Exit code | Meaning |
| --- | --- |
| 0 | The validation ran completely and found no error-level violations. Info-level violations do not change the exit code. |
| 1 | The validation ran and found at least one error-level violation. This includes the case where only some resources have violations. |
| 2 | A resource type could not be collected, or a usage, configuration, setup, validator, logging or report-writing error occurred. |

If both conditions occur (error-level violations and an error listed above), the exit code is 2.

Resource-list failures are logged and skipped, not returned as validation errors by either library API. They remain available through `GetCollectionError()`. The CLI checks this separately, continues validating collected resources, logs violations and writes any requested report, then exits with code 2 if collection was incomplete. The report also marks validation as incomplete.

"Error-level" has the same meaning as in [output-formatting.md](output-formatting.md) and `LogViolations`: a violation with `Level <= thresholdLevelForErrors` is logged as an error, and the CLI passes `0`. The exit code follows that classification, so there is no separate threshold for exit codes.

## Rationale

* **Info-level violations exit 0.** They are warnings. Failing the run on them would make them indistinguishable from errors, and the severity split would be meaningless.
* **Error-level violations exit 1.** This is the conventional "the check ran and found problems" code of linters and similar tools, and it lets callers tell a real finding apart from a tooling problem.
* **Resource-list failures do not interrupt validation.** Clusters may lack configured APIs, and existing library consumers must still receive and process violations from other resources. The CLI signals incomplete collection with exit code 2 only after processing those violations.
* **Validation and execution errors exit 2.** Setup, configuration and validator errors must remain distinguishable from violations.
* **2 wins over 1.** Execution errors take priority over findings.

## Consequences

* The CLI combines the error returned by `ValidateDetailed` with `GetCollectionError()` for reporting and exit code 2, and counts error-level violations to decide on exit 1.
* The log output is unchanged. Failed list requests stay as system log lines.
* Documentation of the exit codes should be added to the user-facing docs when implemented.
