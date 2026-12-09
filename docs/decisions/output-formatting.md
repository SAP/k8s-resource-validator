# Output Formatting

## Structured violation log format

**Current behavior:** `LogViolations` in [log.go](/home/i034929/repos/k8s-resource-validator/pkg/validation/log.go) passes two pre-formatted sentences as a key/value pair, so the output is hard to parse:

```
"msg"="info violations" "name: uog-58bdd74d5c-2jg9n; namespace: default, kind: Pod"="validator: built-in:readiness; message: readiness violation: resource not found"
```

**Proposed behavior:** pass real key/value pairs, in the same shape for info-level and error-level violations:

```
"level"=1 "msg"="violation" "component"="k8s-resource-validator" "severity"="info" "verbosity"=1 "kind"="Pod" "name"="uog-58bdd74d5c-2jg9n" "namespace"="default" "validator"="built-in:readiness" "details"="readiness violation: resource not found"
```

Field decisions:

* `msg` - short constant: `violation` for violations, `system` for system lines. logr requires a message and sinks always print it, so it carries no other meaning.
* `details` - the free-text description (replaces `message`). On system lines, the free text moves from `msg` to `details`.
* `severity` - `info` or `error`. Replaces the "info violations" / "error violations" `msg` values.
* `verbosity` - the violation's `Level` (0 is the most severe). Emitted explicitly on all violation lines, including errors, which the sink prints without a `level`.
* `component` - constant `k8s-resource-validator` on all lines that originate in this project, including system lines, so parsers can filter on it. It is deliberately not named `logger`: sinks such as funcr's JSON output always write their own `logger` key (the logger name), which would collide.
* The `k8s-resource-validator: ` name prefix is removed (consumers don't rely on it).
* `level` is printed by the sink (funcr) on info lines and mirrors `verbosity`. It cannot be suppressed by the library.
* `kind`, `name`, `namespace` are separate fields wherever a message is about a specific resource, including exempt and "is ready" lines.

## Verbosity levels

Define what each level means and align the log calls with it:

| Level | Meaning |
| --- | --- |
| 0 | violations that are errors |
| 1 | violations that are warnings/info; system warnings |
| 2 | skipped checks that may hide violations (for example "is exempt"); system messages about misconfiguration or missing configuration files |
| 3 | checks that resulted in a valid state (for example "resource is ready", "pod is fresh"); system messages that things worked (for example a configuration file was read) |

Known changes: the "resource is ready" log in [readiness.go](/home/i034929/repos/k8s-resource-validator/pkg/validators/readiness/readiness.go) moves from 2 to 3, and so does the "there are N pods in the cluster" count in [connect.go](/home/i034929/repos/k8s-resource-validator/pkg/validation/connect.go), since it reports a normal state.

Note: `logging.verbosity` already appears in `hack/config.yaml`, but nothing reads it and the sample hardcodes `stdr.SetVerbosity(2)`. Wiring it up is part of this work.

Verbosity is configurable in the sample CLI, which currently hardcodes `stdr.SetVerbosity(2)`:

* Add `logging.verbosity` to `config.yaml`. The configuration must be loaded before the logger is created.
* Add a `--verbosity` command-line argument that overrides the configuration value.
* Library users set verbosity on their own logr sink.

## Output format

* Add `--output text|json` (same name as `kubectl get -o`) to the sample CLI. `text` (the current key=value output) is the default; `json` is optional (`funcr.NewJSON`).
* `--output json` means [JSON Lines](https://jsonlines.org/): one JSON object per line, not a JSON array. The output is a log stream written to stderr as events happen. A single array would need an opening `[` first and a closing `]` last, plus knowing which line is last for the commas, so an interrupted run (crash, panic, kill) would leave invalid JSON and nothing parseable, and lines could not be streamed. With JSON Lines every printed line is valid, and log tools ingest it directly. Callers get an array with `jq -s .` and can filter with `jq 'select(.msg=="violation")'`. A kubectl-style result document (for example `{"items": [...]}` on stdout) would be a separate output mode, and is not part of this decision.
* Add `ts` (timestamp) to the output through the sink (`LogTimestamp` for funcr). The sink owns this field.
* Library users choose the output format by choosing their logr sink. For the format of the violation lines themselves, add a variadic option to `LogViolations`, for example `LogViolations(ctx, violations, threshold, WithFormat(FormatStructured))`. The signature stays source-compatible.

**Compatibility plan:** this changes the log output, so dependent applications may break. Support both formats:

* Add a format option, with the old format as the default. The old format stays as is, except that the name prefix is removed.
* Log a deprecation warning when the old format is used.
* Allow the format to be set through the Go API (the `LogViolations` option above) when the project is used as a library, not only through configuration or the command line.

## Config file path in log messages

**Current behavior:** some log calls pass a file path as a lone argument with no key, so the output contains a dangling `"<path>"="<no-value>"` field:

```
"msg"="couldn't read allowlist file" "error"="open allowlist.yaml: no such file or directory" "allowlist.yaml"="<no-value>"
```

Affected calls:
* [allowed_pods.go](/home/i034929/repos/k8s-resource-validator/pkg/validators/allowed_pods/allowed_pods.go) (`couldn't read allowlist file`)
* [readiness.go](/home/i034929/repos/k8s-resource-validator/pkg/validators/readiness/readiness.go) (`couldn't find readinesslist file`)
* [validation.go](/home/i034929/repos/k8s-resource-validator/pkg/validation/validation.go) (`couldn't find additional resource types file`)

**Proposed behavior:** add a key to the path, for example `"path", allowlistFileFullPath`. Do not log the resolved configuration directory; the lookup order is documented in [DETAILS.md](/home/i034929/repos/k8s-resource-validator/docs/DETAILS.md).

**Decision:** a missing `allowlist.yaml` or `readinesslist.yaml` stays an error. The `level` field is not added to error logs, since they are already logged as errors.

This is a log output change, so it follows the compatibility plan above.
