# Kubernetes Resource Validator
Detailed Documentation

## Overview
The Kubernetes Resource Validator checks whether Kubernetes resources are valid. The definition of "valid" resources depends on which `validator` implementations are loaded.

This library includes a number of [built-in validators](#built-in-validators). In addition, consumers of this library can provide their own [custom validators](#custom-validators).

Invalid resources are flagged as `violation`s, that are written to a [log](#logging). Consumers of this library can inject any of a number of standard logging implementations.

The Kubernetes Resource Validator can run either [in-cluster](#running-in-kubernetes) or [out-of-cluster](#running-out-of-cluster), such as from a CI environment.

## Motivation
Although alternative tools exist that validate Kubernetes resources, we had a specific need that those tools couldn't satisfy: we needed to recursively search through resource [owner reference](https://kubernetes.io/docs/concepts/overview/working-with-objects/owners-dependents/#owner-references-in-object-specifications) trees, in order to validate our Kubernetes resources.

The alternatives we evaluated allow defining custom policies declaratively. However, the declarative approach proved restrictive for our purposes, so we opted for a pluggable imperative approach.

## Security Note
This library is not designed to prevent malicious activity, and it does not authenticate the resources it checks. In particular:
* Any setting that is read from the cluster or from the configuration directory is trusted. Anyone who can change the configuration, or stop the validator, can change its behavior.
* [Exempt resources](#exempt-resources) are identified by resource labels (optionally restricted to namespaces), which can be set by whoever creates or updates the resource. Exemptions are not an authorization decision.

Protecting against malicious actors requires securing access to the cluster API and to the validator's configuration, using mechanisms such as [RBAC](https://kubernetes.io/docs/reference/access-authn-authz/rbac/).

## Built-In Validators
This repo contains implementations for several built-in validators:

### Allowed Pods
The [allowed pods validator](../pkg/validators/allowed_pods/) ensures that all running `Pod`s match at least one of the following conditions:
* The `Pod` exists in a predefined configurable `allowlist`
* Any of the `Pod`'s direct owners (see [`ownerReferences`](https://kubernetes.io/docs/concepts/overview/working-with-objects/owners-dependents/)) is in the `allowlist`
* Any of the `Pod`'s owners' owners (recursively) is in the `allowlist`
* The `Pod` is exempt from validation (see the [Exemptions](#exempt-resources) section)

Read more about the [`allowlist`](#allowlist-format) format.

An owner reference is only followed if it resolves to a collected resource with the same kind, name, namespace and UID. The `controller` flag is not required, because it is self-asserted and conveys no trust. Note that anyone who can create a `Pod` can reference a real, allowlisted owner by its UID; the validator does not verify that the owner actually manages the `Pod`.

Pod violations (from any validator) include the pod's container `images`, `initImages` and `serviceAccount`. Allowed pods violations also include `roots`: the top-most owners of the pod (for example, the `Deployment` above a `ReplicaSet`), or the pod itself if it has no owner.

### Readiness
The [readiness validator](../pkg/validators/readiness/) verifies that resources listed in a predefined `readinesslist` are ready.

A resource is "ready" if its:
* `status.conditions` field has an entry with `type: Ready` and `status: "True"` fields
* `status.ready` field is `true`

See more about `conditions` [here](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties).

Note that this validator does *not* directly probe for [pod readiness](https://kubernetes.io/docs/tasks/configure-pod-container/configure-liveness-readiness-startup-probes/), but rather checks the `status` field.

Read more about the [`readinesslist`](#readinesslist-format) format.

### Freshness
The [freshness validator](../pkg/validators/freshness/) issues violations if the age of any resource is above a certain value (time elapsed since `creationTimestamp`). The age is [configurable](#configuration):
```yaml
freshness:
  thresholdInHours: 672

# CLI logging verbosity (0 is most severe)
logging:
  verbosity: 1
```

### Privileged Pods
The [privileged pods validator](../pkg/validators/privileged_pods/) issues violations if any pods are running as privileged pods. A pod is considered privileged if any of its init, regular, or ephemeral containers has one of the following settings in its `securityContext`:
* `procMount` is `Unmasked`
* `allowPrivilegeEscalation` is `true`
* `privileged` is `true`
* `capabilities.add` includes any of the following: `SYS_ADMIN`, `NET_ADMIN`, `SYS_PTRACE`, `SYS_MODULE`, `DAC_OVERRIDE`, `DAC_READ_SEARCH`, `SYS_RAWIO`, `SETUID`, `SETGID`, `SYS_TIME`, `SYS_BOOT`

Pods that are exempt or listed in the `allowlist` are skipped.

## Custom Validators
You can create your own validation logic by implementing the [`Validator`](../pkg/common/types.go) interface.

## Exempt Resources
Certain resources can be exempt from validation, for example resources that are managed by a platform such as Gardener or Kyma.

Exemption is disabled by default. To enable it, list one or more rules in `exemptions.yaml`. Each rule has a unique `name` and these fields:
* `labels` - labels (name and value) that the resource must all have.
* `namespaces` - namespaces in which the resource must be.
* `validators` - the validators from which matching resources are exempt, for example `built-in:freshness`. If omitted, the rule applies to all validators.

At least one of `labels` and `namespaces` is required. A resource is exempt from a validator if it matches all the selectors of any rule that applies to that validator. For example:

```yaml
- name: gardener
  labels:
    resources.gardener.cloud/managed-by: gardener
  namespaces: [kube-system, garden]
  validators: ["built-in:allowed-pods", "built-in:freshness"]
- name: kyma
  labels:
    kyma-project.io/managed-by: declarative-v2
  namespaces: [kyma-system]
```

The file is parsed strictly: unknown fields, duplicate rule names, and rules without selectors cause an error. A rule that refers to a validator that is not being run is logged, since this usually indicates a typo.

Exemptions are a guard against administrator mistakes, not a security control. Anyone who can create or update a resource can add labels to it, so restrict rules with `namespaces`, and use RBAC or admission control to restrict who can set the labels in those namespaces. Each exemption is logged, including the name of the rule that exempted the resource.

The deprecated `exempt.labelName` and `exempt.labelValue` fields of `config.yaml` define a single rule that applies to all validators in all namespaces. They are used only if `exemptions.yaml` does not exist, and a deprecation warning is logged.

Note that the validator you run must support this feature for the resource to actually be exempt from validation. The allowed pods, freshness, and privileged pods validators support exemptions. The readiness validator does not.

## Aborting Validations
Occasionally, the target Kubernetes cluster might yield inconsistent validation results. For example, running pods might not the allowlist during deployment of resources to the cluster.

In this case, you can abort the validation by setting a `ConfigMap` to contain a value, indicating to the Kubernetes Resource Validator to abort the validation.

This `ConfigMap` can be specified in the Kubernetes Resource Validator's configuration:
```yaml
abort:
  configMapNamespace: "default"
  configMapName: "resource-validation-abort"
  configMapField: "deploying"
```

Set the value of the `configMapField` to `"true"` to abort the validation. In all other cases (e.g. the `ConfigMap` is not found) the validation will execute normally.

## Logging
Kubernetes Resource Validator uses the [`logr`](https://github.com/go-logr/logr) library as its logging interface.

The actual logging implementation is set by users of this library. See the `logr` documentation for a partial [list of supported logging implementations](https://github.com/go-logr/logr#implementations-non-exhaustive).

**Note** that the `logr` instance should be placed on the `ctx` parameter of the `validation.NewValidation()` function. For example:

```go
logger := stdr.New(stdlog.New(os.Stderr, "", stdlog.LstdFlags))
ctx = logr.NewContext(ctx, logger)
validationInstance, err := validation.NewValidation(ctx)
```

## Configuration
Each configuration file is looked up separately, in the first of the following locations that applies:
1. The directory set in the `CONFIG_DIR` environment variable, if it is set.
2. `/config/`, if the file exists there.
3. The current working directory.

The configuration directory may contain the following files:
* `config.yaml` - used for general app configuration, such as `abort` settings. It may also include values for specific validators.
* `exemptions.yaml` - used to define [exemption rules](#exempt-resources).
* `additionalResourceTypes.yaml` - used to determine which resource kinds to include in validations.
* `allowlist.yaml` - used by the built-in allowed pods validator.
* `readinesslist.yaml` - used by the built-in readiness validator.

An example `config.yaml`, based on [hack/config.yaml](../hack/config.yaml):

```yaml
# abort all validations if the value of a specific field of a specific ConfigMap is set to "true"
# this is useful in case the state of cluster resources is in transition (e.g. during deployment)
abort:
  configMapNamespace: "default"
  configMapName: "resource-validation-abort"
  configMapField: "deploying"

# resource age, above which, it is defined as stale
freshness:
  thresholdInHours: 672
```

## Resource Kinds
The Kubernetes Resource Validator validates these built-in Kubernetes [workload](https://kubernetes.io/docs/concepts/workloads/) resources:
* `Pod`
* `Deployment`
* `ReplicaSet`
* `StatefulSet`
* `ReplicationController`
* `DaemonSet`
* `Job`
* `CronJob`

In order to support additional resources, you can specify which resources the Kubernetes Resource Validator should handle: Place an `additionalResourceTypes.yaml` file in the configuration directory (see [Configuration](#configuration)).

A resource kind that appears in `readinesslist.yaml` must also be declared in `additionalResourceTypes.yaml` (unless it is a built-in kind). If an additional kind was not collected, its readiness is not checked and a warning is logged asking you to check resource collection errors and `additionalResourceTypes.yaml`. This can happen when the type is not configured or its LIST request failed; the warning does not imply that the configuration entry is missing.

If you are running in-cluster, you should separately grant the pod running the Kubernetes Resource Validator permissions to read/list these additional resource types (see [RBAC](https://kubernetes.io/docs/reference/access-authn-authz/rbac/)).

## Using as a Go Dependency
This project can be consumed as a `go` module dependency. Requires the Go version declared in [`go.mod`](../go.mod).

Both `Validate` and `ValidateDetailed` log resource-list failures and continue validating resources that were collected. For example, an unavailable GatewayClass API does not cause either method to return an error or prevent other violations from being returned. Setup, configuration, abort-check and validator errors are still returned. A nil error does not guarantee that every resource type was collected; use `GetCollectionError()` after validation to inspect collection failures separately, or monitor the system error logs. The CLI checks this separately and exits with code 2 after logging violations and writing any requested report.

Add it to your application:
```sh
go get github.com/SAP/k8s-resource-validator@latest
```

Then import the packages you need, for example:
```go
package main

import (
	"context"
	"os"
	stdlog "log"

	"github.com/go-logr/logr"
	"github.com/go-logr/stdr"
	"github.com/spf13/afero"

	"github.com/SAP/k8s-resource-validator/pkg/common"
	"github.com/SAP/k8s-resource-validator/pkg/validation"
	"github.com/SAP/k8s-resource-validator/pkg/validators/freshness"
	"github.com/SAP/k8s-resource-validator/pkg/validators/readiness"
)

func main() {
	ctx := context.Background()
	ctx = logr.NewContext(ctx, stdr.New(stdlog.New(os.Stderr, "", stdlog.LstdFlags)))
	ctx = context.WithValue(ctx, common.FileSystemContextKey, afero.NewOsFs())

	validationInstance, err := validation.NewValidation(ctx)
	if err != nil {
		panic(err)
	}

	var validators []common.Validator

	readinessValidator, err := readiness.NewReadinessValidator(ctx, "/config/", false)
	if err == nil {
		validators = append(validators, readinessValidator)
	}

	freshnessValidator, err := freshness.NewFreshnessValidator(ctx, 24*28)
	if err == nil {
		validators = append(validators, freshnessValidator)
	}

	violations, err := validationInstance.Validate(validators)
	if err != nil {
		stdlog.Println(err)
	}

	if err := validation.LogViolations(ctx, violations, 0); err != nil {
		stdlog.Println(err)
	}
}
```

The packages intended for consumers are:
* [`pkg/validation`](../pkg/validation/) - creates the validation, fetches resources and logs violations
* [`pkg/validators/...`](../pkg/validators/) - built-in validators (see [Built-In Validators](#built-in-validators))
* [`pkg/common`](../pkg/common/) - the `Validator` interface and shared types, for implementing [custom validators](#custom-validators)

The `ctx` passed to the constructors must contain a `logr.Logger` (see [Logging](#logging)) and an `afero.Fs` under `common.FileSystemContextKey`.

The [sample CLI](../cmd/k8s-resource-validator/) demonstrates this usage.

## Running the Application
This repo is a `go` library that is meant to be imported by other `go` applications.

As a convenience, this repo includes a sample CLI that can be compiled and executed as a standalone application for development and evaluation purposes.

### Running in Kubernetes
If you would like to run your resource validator from within a Kubernetes cluster, you must follow these steps:
* Create a `go` application that uses this library. This application:
  * Must define which validators to run
  * Could include custom validators
  * Could include custom post-validation logic
  * Could choose a specific logger implementation
* Create a `Dockerfile` that copies that application.
* Build the `Dockerfile` into an image.
* Push that image to an image registry.
* Create Kubernetes resources that grant access to your application to list and view other Kubernetes resources (e.g. `ClusterRole`, `ClusterRoleBinding` and `ServiceAccount`).
* Create configuration Kubernetes resources (e.g. `Secret`s and/or `ConfigMap`s).
* Create a workload Kubernetes resource (e.g. a `CronJob` or a `Job`) that:
    * References the above image
    * References the above `ServiceAccount`
    * Would mount the configuration as files into the running container
* Deploy the above Kubernetes resources to a cluster (you can deploy them directly, or use [`Helm`](https://helm.sh/), [`Kustomize`](https://kustomize.io/) or similar tools to help you with this).

### Running Out-of-Cluster
By default, the Kubernetes Resource Validator assumes it is running inside a Kubernetes cluster.

However, if you wish to run the Kubernetes Resource Validator from a CI environment, for development purposes, or for any other reason from outside the cluster, follow these steps:
* Set the value of the `KUBECONFIG` environment variable to point to the location of your cluster's `kubeconfig` file.
  
  If the above fails, the Kubernetes Resource Validator will attempt to connect to a cluster based on the `config` file in your homedir's `.kube` directory.
* Set the value of the `CONFIG_DIR` environment variable to the directory where your configuration files reside (`config.yaml`, `allowlist.yaml`, `readinesslist.yaml`, etc.). For example, with the files in `/home/config`:
  ```sh
  CONFIG_DIR=/home/config ./bin/k8s-resource-validator
  ```

The CLI supports `--output text|json` (or `-o text|json`) to select its log format. Text is the default; JSON output is one object per line and is written to standard error. The `--verbosity` option overrides `logging.verbosity` from `config.yaml`:
```sh
./bin/k8s-resource-validator --output json --verbosity 1
```

See [CLI.md](CLI.md) for all flags, the output format, verbosity levels, and exit codes.

## Building this Project
```sh
make build
```

## Testing
Run tests locally:
```sh
make test
```

View test coverage locally:
```sh
go tool cover -html=cover.out
```

## Addendum
### Allowlist format
The `allowlist.yaml` file looks like this:
```yaml
- name: validator
  namespace: default
  kind: Job
- name: coredns
  namespace: kube-system
  kind: Deployment
```

### Readinesslist format
The `readinesslist.yaml` file looks like this:
```yaml
- name: a-must-be-ready-namespaced-resource-name
  namespace: some-namespace
  kind: Policy
- name: a-must-be-ready-cluster-wide-resource-name
  kind: ClusterPolicy
```
