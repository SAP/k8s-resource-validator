# Review notes: `add-violation-details` (not for commit)

Scope: `pkg/validators/allowed_pods/allowed_pods.go` and its tests. Tests and `go vet` pass.

## 1. Behavior change hidden in a "details" branch

`resolveOwner` stops traversal on a UID mismatch. Before, owners were looked up by kind, name and namespace.

- A pod whose parent has a stale UID and whose grandparent is allowlisted used to pass. It is now a violation.
- The direct parent's UID is not checked for the allowlist decision itself. `matchesAllowlist(allowlist, owner)` runs before `resolution.resolved` is looked at. On a mismatch the synthetic owner still matches the allowlist by name.
- The behavior is inconsistent. A UID mismatch on the pod's owner reference is ignored when that owner is itself allowlisted, but blocks the path when the allowlisted resource is an ancestor of that owner.
  - Example, Pod → ReplicaSet → Deployment, with a stale UID on the pod's reference to the ReplicaSet:
  - ReplicaSet allowlisted: the pod is allowed.
  - Deployment allowlisted: the pod is a violation.
- Please call this out in the PR description and add a dedicated test.

## 2. Proposed semantics for owner links

Allowlist entries have no UID. UIDs are only compared at runtime between an `ownerReference` and the collected resources.

Each owner link is in one of three states:

| State | Meaning | Allowlist match on this owner | Continue traversal? |
|---|---|---|---|
| Verified | Owner collected and UID matches (or the reference has no UID and the name matches) | yes | yes |
| Contradicted | UID mismatch, or owner in a different namespace | no (same as "not in allowlist") | no |
| Unverifiable | Owner cannot be checked, for example its kind was not collected | see open question | no |

- A contradicted link is treated exactly like "not in allowlist". It is a normal violation.
- An unverifiable link is also a violation, but it must be reported separately, because the validator cannot prove the pod is not allowed.
- Open question: today an unverifiable owner is allowed by name. Allowing it contradicts "unverifiable is a violation". Decide which one wins. If the unverifiable owner is allowed, the pod is not reported at all.
- Any path wins: if any owner path reaches an allowlisted resource through trusted links, the pod is allowed.
- If no path is allowed, report all reasons for the pod. Order them as contradicted, unverifiable, then plain root. Do not let one reason hide another.
- "Any path" is documented only loosely in `docs/DETAILS.md` ("Any of the Pod's direct owners ... is in the allowlist"). It is not documented that every link must be verified. If that rule is added, DETAILS.md needs updating.

## 3. Unverifiable reasons cannot be precise today

`fetchResourcesOfKind` in `pkg/validation/connect.go` logs list errors and returns `nil`. The validator only sees the resulting resource list.

- It cannot tell why an owner is missing: kind not in `additionalResourceTypes`, RBAC denied, CRD not installed, or the owner was deleted.
- To report precise reasons, the fetch layer has to record per-kind results, for example `kind -> ok | forbidden | not found | not configured`, and pass them to validators.
- This changes the `Validator` interface or its inputs, so it is probably a separate change.
- Until then, the message can only say "owner not found in collected resources. Check `additionalResourceTypes` and RBAC". That wording is accurate but not specific.

## 4. Output format

- Everything is packed into `Violation.Message` as `;`-separated text. The keys are inconsistent: `root=unknown` versus `roots=[...]`, `issue=...`, and sentences such as "some container images could not be read".
- Proposal: add structured fields to `common.Violation`, for example:
  - `Details map[string]any`
  - a `Verifiable bool` or `Reason` category that separates "verifiably not allowed" from "could not be verified"
  - roots, issues, images and service account as individual entries
- This also fits `docs/TODO.md` (structured log format), because `LogViolations` could emit the fields as real key/value pairs.
- Images are logged for every violation. That is noisy for pods with many containers. Check that image references are acceptable to log.

## 5. Smaller points

- `checkAllowlist` calls `common.GetOwnerReferences` again for an owner that `resolveOwner` already found. The commit message says the redundant lookup was removed. Each level scans all resources twice.
- If `GetOwnerReferences` fails for the top-level item, the result is empty and the message says only `root=unknown`, with no reason.
- Issues are not de-duplicated, although roots are. Diamond-shaped owner graphs can repeat issues.
- Cyclic owner references recurse forever. This was already true before the branch, but a visited set would be cheap.
- Owner references with an empty UID require the same namespace, so cluster-scoped owners without a UID are reported as not found. With a UID they resolve. This is inconsistent.

## 6. Allowlisted pods that are not found

- Allowlist entries with no matching pod are not reported today.
- Suggestion: report them at info level (`V(1)` or `V(2)`), not as violations. Use a stable message and key so they are easy to filter.
- The allowlist often intentionally covers workloads that are not always running (for example CronJobs and Jobs). Reporting them as violations would be noisy.
- An unused entry is information, not a failure. Do not include this in the current branch.
- Unfound entries of kinds that were never collected should be flagged with the same "unverifiable" wording as in section 3.

## 7. Scope

- The branch only changes the allowed-pods validator. The other validators still emit terse messages, and `common` gives them no shared way to add details.
- The owner-link states and reasons are specific to allowed pods. The structured fields in section 4 are the part that is useful to every validator.
