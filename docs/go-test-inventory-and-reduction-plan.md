# Go test inventory and reduction plan

## Baseline

Measured at `origin/main` commit `a7c38a33a7e7eee537ba5f859ebec5d1d84a3984` (the issue's pinned revision):

- **7,341 lines** across **24 tracked `*_test.go` files**.
- Reduction target: **2,936 lines or fewer**, a reduction of at least 60%.
- The count is physical Go test-file lines, including fixtures and helpers colocated in those files. The tracked Go tree has no separate test-helper-only files; test fixtures/helpers are defined in the counted test files. Production `.go` files are excluded.
- Group totals below sum to the stated baseline. Proposed ceilings are planning budgets, not measured post-change counts; later tasks must recount the full tree, including any helpers moved or added.

| Package group | Baseline lines | Proposed retained ceiling | Planned reduction |
| --- | ---: | ---: | ---: |
| `conversations` | 939 | 470 | 469 |
| `dashboard` | 1,560 | 450 | 1,110 |
| `executor` | 891 | 350 | 541 |
| `fileexplorer` | 2,078 | 650 | 1,428 |
| `internal/sessions` + `internal/web` | 1,216 | 650 | 566 |
| `tasks` | 657 | 350 | 307 |
| **Total** | **7,341** | **2,920** | **4,421** |

The proposed ceilings leave 16 lines of headroom under the 2,936-line cap. They are allocation targets, not a claim that any test has already been removed.

## File-level inventory

Counts are the baseline physical line counts at the pinned commit.

| Package | File | Lines | Disposition |
| --- | --- | ---: | --- |
| conversations | `loop_test.go` | 638 | **Retain and consolidate** around start/continue/completion, session reuse, meaningful retry/cancellation, and completion-marker behavior. Remove secondary request/token bookkeeping where it is not needed to prove those paths. |
| conversations | `responses_test.go` | 138 | **Trim** to a routed successful request and request-context behavior; remove redundant response-shape/error-detail variations if they do not protect a core workflow. |
| conversations | `rate_limiter_test.go` | 103 | **Candidate to remove** as low-level limiter timing/concurrency coverage outside the requested PoC safety net. Keep only if an identified main workflow depends on a distinct limiter guarantee. |
| conversations | `constants_test.go` | 60 | **Remove** literal-constant lookup assertions; retain no test whose only purpose is to mirror constant values. |
| dashboard | `dashboard_test.go` | 1,515 | **Heavily trim**. Retain one meaningful start/process path, saved-session reopen/resume, and confirmed deletion of only the selected session/history. Remove page-data/status permutations, field-copy/default checks, route boilerplate, asset/presentation/layout checks, and exhaustive subdirectory-control rendering where the workflow tests already cover the behavior. |
| dashboard | `main_test.go` | 45 | **Candidate to remove** if the landing-handler assertion is only route/default wiring and is already exercised by the retained dashboard workflow. |
| executor | `executor_test.go` | 350 | **Trim** repeated session-summary snapshots; retain a compact check that meaningful run lifecycle outcomes are reported. |
| executor | `lifecycle_test.go` | 117 | **Retain and consolidate** provider initialization failure and exactly-once successful task reporting where they establish execution lifecycle behavior. |
| executor | `config_test.go` | 351 | **Heavily trim** repeated literal/default/field-copy and validation permutations. Retain the subdirectory scope/path-boundary case and a small valid/invalid configuration check needed by the workflow. |
| executor | `constants_test.go` | 73 | **Review and reduce** to the meaningful SQLite schema/index-preservation behavior, if needed; drop any assertions that merely restate constant values. |
| fileexplorer | `server_test.go` | 752 | **Retain a compact safety set** for traversal/symlink escape, safe file serving, and destructive mutations/confirmation affecting only the intended paths. Remove duplicated route/error/rendering details. |
| fileexplorer | `store_test.go` | 274 | **Retain selectively** for indexed-tree synchronization and symlink/boundary behavior; consolidate duplicate sync/list cases. |
| fileexplorer | `web_test.go` | 947 | **Heavily trim**. Keep HTML escaping and only a small preview/download workflow if it protects meaningful file handling. Remove fine-grained CSS/layout, hover/touch, styling/assets, and exhaustive presentation/preference combinations. |
| fileexplorer | `ui_state_test.go` | 105 | **Mostly remove or consolidate** minor preference-state permutations; preserve an allowlist/escaping assertion only if it is not already covered by the retained HTML-escaping/boundary test. |
| internal/sessions | `store_test.go` | 1,193 | **Retain selectively** save/reopen, resumable pending work, recovery of interrupted work, progress scoping, and deletion limited to the selected session/account. Keep migration-related tests undecided until the compatibility question below is answered; do not delete them automatically. Trim UUID-format, default-value, and redundant record-field checks. |
| internal/web | `gin_test.go` | 23 | **Retain** the compact security-header check unless the wrapper is removed independently. |
| tasks | `files_test.go` | 81 | **Retain** rooted-file read and traversal/absolute-path rejection as filesystem-boundary coverage; consolidate overlapping invalid-path cases. |
| tasks | `file_provider_test.go` | 92 | **Retain** the pending-work persistence-before-selection behavior; remove duplicate setup assertions. |
| tasks | `work_queue_test.go` | 39 | **Retain or absorb** sorted seeded/new work behavior into the provider workflow if doing so makes the suite shorter and clearer. |
| tasks | `index_test.go` | 104 | **Trim** to one stable index/read-only boundary check; remove redundant schema and missing-database variations if not required by a retained workflow. |
| tasks | `refresh_test.go` | 160 | **Trim** to successful refresh plus meaningful non-2xx/cancellation behavior; remove repetitive transport/status variants. |
| tasks | `subdirectories_test.go` | 87 | **Trim** to the manifest-derived scope/boundary behavior used by the dashboard start path; drop empty/default permutations. |
| tasks | `instructions_test.go` | 48 | **Candidate to remove or fold** into the execution workflow; separate file-content/missing-file checks are lower priority than the requested safety net. |
| tasks | `constants_test.go` | 46 | **Remove** literal-constant assertions; keep no test whose only purpose is checking constant lookup values. |

## Pruning order

1. **Issue #470 — low-signal deletion:** remove constant-only tests, fine-grained presentation/style/asset assertions, redundant page-data/default/field-copy checks, and minor preference permutations. Remove their now-unused test helpers. Preserve the explicitly retained workflow and safety cases above.
2. **Issue #470 — consolidate remaining workflow coverage:** collapse duplicate cases in conversation retries, dashboard start/resume/delete, file operations, and task-provider/index behavior. Keep focused filesystem-boundary and HTML-escaping checks.
3. **Issue #471 — simplify retained tests:** migrate retained ordinary Go tests to `github.com/go-openapi/testify/v2/assert` and `/require` where it improves clarity; do not use the rewrite as a reason to preserve low-value assertions.
4. **Issue #472 — verify:** recount all test code/helpers against the pinned baseline and the 2,936-line cap, then run `gofmt`, `go vet ./...`, and `go test ./...`; report the intentional coverage gaps and their risks.

## Database compatibility decision

**Unresolved.** Issue #469/#468 and the repository documentation do not state whether already-created proof-of-concept session databases must be upgrade-compatible. `internal/sessions/README.md` describes additive schema initialization and preservation of existing rows, but that describes current behavior, not the required compatibility contract. Until the product owner decides, leave production migration behavior unchanged and treat migration tests as **undecided candidates**, not automatic deletions. The inventory reduction budget includes room for retaining these tests; ask for the compatibility decision before pruning them.

## Safety-net and coverage risks

The retained set should continue to exercise the main execution/continuation path, meaningful retry/cancellation, save/reopen/resume, targeted destructive operations, filesystem-root boundaries, and HTML escaping. Deliberately removed presentation permutations, literal/default checks, and lower-level component cases will no longer catch regressions in those details. Test deletion is not evidence that the removed behaviors work, and this work makes no production behavior change.
