# CLI

Status: partially implemented. The rename to `cmd/k8s-resource-validator/main.go` is done; the custom help text and the rejection of positional arguments are not.

## Context

The repository ships `cmd/sample.go`, described as a sample of how to use the library. It has grown into a functional application: it has configuration, `--output`, `--verbosity`, and (see [exit-codes.md](exit-codes.md)) meaningful exit codes. It is not distributed as a release artifact, because that would require building for multiple platforms and operating systems.

## Decisions

### Treat it as the CLI, not a sample

The project remains primarily a Go library, but the command is a supported CLI. Documentation, comments, and decision records call it "the CLI" instead of "the sample application".

### Follow the Go layout: `cmd/k8s-resource-validator/main.go`

Go convention is `cmd/<binary-name>/main.go`.

* The directory name is the default binary name, which already matches the `bin/k8s-resource-validator` output of the Makefile.
* Users can build it without release artifacts: `go install github.com/SAP/k8s-resource-validator/cmd/k8s-resource-validator@latest`.
* It is a regular package, so it can later have several files and tests, instead of being built as a single file (`go build ./cmd/sample.go`).

References to update when renaming: the header comment in the file, the Makefile, `.github/workflows/go.yml`, `.vscode/launch.json`, and the wording in [DETAILS.md](../DETAILS.md) and [exit-codes.md](exit-codes.md).

### Print a short help

Go's `flag` package already prints a generated usage on `--help` and on invalid arguments, with exit code 2 for invalid arguments and 0 for `--help`. This is consistent with [exit-codes.md](exit-codes.md). The generated text is minimal, so set a custom `flag.Usage` that shows:

* a one-line description and the usage line;
* the flags;
* the `CONFIG_DIR` environment variable;
* the exit codes.

Unexpected positional arguments also print the usage and exit with 2. Today they are silently ignored.

## Consequences

* Implementation is split into two steps: first the exit codes ([exit-codes.md](exit-codes.md)), then the rename and the help output.
* The CLI is part of the project's public surface from now on, so changes to its flags and exit codes are treated as user-visible changes.
