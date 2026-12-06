# TODO

## Structured violation log format

**Current behavior:** `LogViolations` in [log.go](/home/i034929/repos/k8s-resource-validator/pkg/validation/log.go) passes two pre-formatted sentences as a key/value pair, so the output is hard to parse:

```
"msg"="info violations" "name: uog-58bdd74d5c-2jg9n; namespace: default, kind: Pod"="validator: built-in:readiness; message: readiness violation: resource not found"
```

**Proposed behavior:** pass real key/value pairs:

```
"msg"="info violations" "kind"="Pod" "name"="uog-58bdd74d5c-2jg9n" "namespace"="default" "validator"="built-in:readiness" "message"="readiness violation: resource not found"
```

The same change applies to the error-level log call.

**Compatibility plan:** this changes the log output, so dependent applications may break. Support both formats:

* Add a format option, with the old format as the default.
* Log a deprecation warning when the old format is used.
* Allow the format to be set through the Go API when the project is used as a library, not only through configuration.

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
