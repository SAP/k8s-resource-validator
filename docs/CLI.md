# CLI

This project is primarily a `go` library (see [DETAILS.md](DETAILS.md)). The repo also includes a CLI, in [cmd/k8s-resource-validator](../cmd/k8s-resource-validator), that runs the built-in validators against a cluster.

Build it with `make build` (the binary is written to `bin/`), or install it with:

```sh
go install github.com/SAP/k8s-resource-validator/cmd/k8s-resource-validator@latest
```

## Connecting to a cluster

See [Running Out-of-Cluster](DETAILS.md#running-out-of-cluster). In short, set `KUBECONFIG` (or use `~/.kube/config`) and set `CONFIG_DIR` to the directory with the configuration files (otherwise `/config/` and then the current directory are tried):

```sh
CONFIG_DIR=/home/config ./bin/k8s-resource-validator
```

## Flags

| Flag | Default | Meaning |
| --- | --- | --- |
| `--output text\|json`, `-o` | `text` | Log format; see [Output format](#output-format). |
| `--report [PATH]`, `-r [PATH]` | | Write an HTML report to `PATH`. Without a `PATH`, writes `validator-<yyyymmdd-hhmmss>.html` to the current directory. |
| `--verbosity 0-3` | 2 | Log verbosity; overrides `logging.verbosity` in `config.yaml`. See [Verbosity levels](#verbosity-levels). |
| `--help`, `-h` | | Print the usage and exit with 0. |

## Output format

Log output, including violations, is written to stderr. `--report PATH` additionally writes an HTML report to the specified file, without changing the log output.

* `text` is key=value output.
* `json` is [JSON Lines](https://jsonlines.org/): one JSON object per line, not a JSON array. Every line that was printed is valid even if the process is interrupted, and the output can be streamed.

To get a JSON array of all lines, or only the violations:

```sh
k8s-resource-validator --output json 2>&1 | jq -s .
k8s-resource-validator -o json 2>&1 | jq 'select(.msg=="violation")'
```

See [output-formatting.md](decisions/output-formatting.md) for the fields.

To write a browsable report of the validation results:

```sh
k8s-resource-validator --report report.html
k8s-resource-validator -o json -r report.html
k8s-resource-validator -r   # writes validator-<yyyymmdd-hhmmss>.html in the current directory
```

![HTML report](report.png)

The HTML report is rendered from the collected structured violations. It is independent of the selected log format and includes the validation status and violations in a sortable table, initially ordered by severity. Each Details entry shows the validator in brackets followed by its message. Sortable column headers show arrows indicating the current sort direction.

The top of the report links to the violations table and to a separate system messages table. The latter lists the validator's own messages, such as configuration problems and skipped or exempt resources, with the same severity levels as the [verbosity levels](#verbosity-levels). Which messages are included follows `--verbosity` (or `logging.verbosity`), so use `--verbosity 3` for the most complete report.

The report and logs identify the target cluster using the kubeconfig context and sanitized API server host (hostname and optional port only). In-cluster configuration is labeled `in-cluster`; unavailable metadata is shown as `unavailable`.

## Verbosity levels

| Level | Shows |
| --- | --- |
| 0 | Errors: error-level violations and system errors. |
| 1 | Plus warnings: info-level violations and system warnings. |
| 2 | Plus skipped resources (for example exempt or allowlisted). |
| 3 | Plus valid resources and informational counts. |

## Exit codes

| Exit code | Meaning |
| --- | --- |
| 0 | The validation ran completely and found no error-level violations. Info-level violations do not change the exit code. |
| 1 | The validation ran and found at least one error-level violation. |
| 2 | A resource type could not be collected, or a usage, configuration, setup, validator, logging or report-writing error occurred. This takes precedence over 1. |

Resource-list failures are logged and skipped during collection. The CLI continues validating collected resources, logs violations and writes any requested report, then exits with code 2 if any resource-list request failed. The report marks validation as incomplete.

See [exit-codes.md](decisions/exit-codes.md) for the rationale.
