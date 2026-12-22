# Exit Codes

Status: implemented.

## Context

The CLI exits with 0 even when it could not validate anything. For example, when the cluster is unreachable, each failed list request is logged (`"msg"="system" ... "details"="failed to list resource"`), but the process still exits with 0. The error returned by `Validate` is discarded in [main.go](../../cmd/k8s-resource-validator/main.go), and the only explicit `os.Exit` is `2` for an invalid `--output` value.

A validator is typically used in scripts and CI, where the exit code is the main signal. It must not report success when checks were skipped.

This applies to the CLI. Library users decide their own exit behavior, but the library already returns the information needed: the error from `Validate` and the violations with their levels.

## Decision

| Exit code | Meaning |
| --- | --- |
| 0 | The validation ran completely and found no error-level violations. Info-level violations do not change the exit code. |
| 1 | The validation ran and found at least one error-level violation. This includes the case where only some resources have violations. |
| 2 | The validation could not run completely: the cluster is unreachable, listing a resource type failed (even if others succeeded), or there is a usage or configuration error (for example an unsupported `--output` value). |

If both conditions occur (error-level violations and an incomplete check), the exit code is 2.

"Error-level" has the same meaning as in [output-formatting.md](output-formatting.md) and `LogViolations`: a violation with `Level <= thresholdLevelForErrors` is logged as an error, and the CLI passes `0`. The exit code follows that classification, so there is no separate threshold for exit codes.

## Rationale

* **Info-level violations exit 0.** They are warnings. Failing the run on them would make them indistinguishable from errors, and the severity split would be meaningless.
* **Error-level violations exit 1.** This is the conventional "the check ran and found problems" code of linters and similar tools, and it lets callers tell a real finding apart from a tooling problem.
* **Incomplete checks exit 2, even if partial.** A run that skipped some checks may hide violations. Exit 0 would be a false negative. It must also differ from 1, so callers can tell "found problems" from "couldn't check", and retry or investigate in the second case. Exit 2 is already used for usage errors, so all "could not run properly" cases share one code.
* **2 wins over 1.** If the result is incomplete, a caller cannot trust that the reported violations are the full set. Reporting the incompleteness takes priority.

## Consequences

* The CLI must stop discarding the error returned by `Validate` and map it to exit 2, and count error-level violations to decide on exit 1.
* The log output is unchanged. Failed list requests stay as system log lines.
* Documentation of the exit codes should be added to the user-facing docs when implemented.
