# gofastr-native

Instructions for coding agents working in this repository. Directories with
their own `AGENTS.md` (`render/ios`, `render/android`, `extension/media`,
`extension/photos`) add rules for that code.

## Before you commit

- Run `GOWORK=off go test ./internal/repocheck`. It also runs inside
  `go test ./...`. Fix every finding; add `repocheck:allow` to a line only
  when the match is a deliberate fixture or placeholder.
- Use `GOWORK=off` for any check you report as passing. The local `go.work`
  may point at a gofastr checkout that a fresh clone does not have.
- Run `gofmt -l .` in each module you touched (`.`, `tui`, `examples/chordharp`).
- If a test reads files outside its package's Go import closure (or runs a
  generated scaffold against another package), add a
  `//gofastr:test-reads <repo-relative-path>` comment in a `*_test.go` file of
  that package so `cmd/affected` selects it on pull requests.
- Append new tests to an existing same-package `*_test.go` suite and reuse
  package helpers or table-driven cases instead of spawning drive-by test
  files; `internal/repocheck` enforces a 350-file repository test cap,
  per-package file caps (build-tagged `//go:build` and OS/arch-suffixed
  platform test files are exempt), small-sibling limits, whole-repo and
  per-folder test-to-production line ratio ceilings, and a 1% test-comment
  ratio ceiling. When a new feature legitimately needs more room, update the
  relevant ceiling in `internal/repocheck/testsprawl.go` in the same change
  with a brief rationale in the commit or PR description.

## Writing docs, notes and comments

Everything committed here is public and read by people who were not there
when you made the change.

- No paths from your machine. Write `GOCACHE="$(mktemp -d)"`, not the
  directory one run produced. Write `/path/to/gofastr`, not your checkout.
- Evidence is what was checked and what it showed. A `/tmp` screenshot or log
  is not evidence anyone else can open: describe it, or commit it under
  `testdata/`.
- Name no editor, agent or harness (the tool you are running in included).
  Write "the UI automation tool could not attach", not the product name.
- No chat phrasing: "this continuation", "this session", "the user asked".
  State the fact.
- Say NOT RUN for checks that did not run. Do not promote a build, a launch
  screenshot or a simulator run to a hardware or accessibility pass.
- Capabilities marked `VerifyRealDevice` (`real-device-required`) in
  `nativeui.CapabilityMatrix()` remain `Pending real-device check` until
  verified on physical hardware; unit tests and simulator/emulator runs cannot
  sign them off.
- Keep `docs/design/status.md` true when you change what works.

## Dependencies and assets

- New Go dependencies must be MIT, BSD, Apache-2.0 or ISC.
  `go run ./internal/release check -skip-tests vX.Y.Z` lists every
  dependency's license.
- New images, fonts, sounds or data files from elsewhere: confirm the license
  allows redistribution, keep their notice, and credit their path in the
  README's License section. repocheck fails on an uncredited copyright notice.
- Never commit keystores, provisioning profiles, `.env` files or `go.work`.

## Pull requests

- When starting work on a GitHub issue, apply the `codex-managed` label to
  enroll its discussion in follow-up.
- Apply the same label to the pull request and link the issue in the PR body.
  Use `Fixes #number` for a complete fix and a regular issue link for partial
  work. The label enrolls a PR from any branch. A `codex/` branch in this
  repository also enrolls the PR automatically.
- Merge only with `ready-to-merge` on, no blocking label, and a review of the
  latest commit that has nothing left to fix, including points in the review's
  body. Run `./scripts/pr-review-findings.sh <number> --gate` and reply to
  every thread and resolve it first. A pre-tool hook (`scripts/merge-gate.sh`)
  refuses the merge until the labels allow it, every thread is resolved, and no
  reviewer has an active `CHANGES_REQUESTED` review. The labels:
  - `agent-working` (blocks): the author sets it on opening the PR and before
    each round of changes.
  - `ready-to-merge`: when finished, the author takes `agent-working` off and
    sets this. A push makes it stale: take it off and add it again once the
    new commits are reviewed. The merger never sets it on a PR another agent is still
    writing. On a PR with no author at work, such as Dependabot's, the reviewer
    sets it after reviewing.
  - `changes-needed` (blocks): the reviewer found something to fix. The author
    removes it once every point is handled.
  - `needs-owner` (blocks): waiting for the repository owner's decision. It
    comes off only after they answer.
  - `review-follow-up`: an issue for a review point the owner agreed to
    postpone. Every postponed point has one.
- If the owner tells you in the conversation to merge anyway, quote them:
  `MERGE_PERMISSION='<their words>' gh pr merge <number>`.
- Follow linked issue comments, PR comments and reviews, and checks on the
  current head. Act on relevant feedback and failing CI without waiting for
  another request. Resume using GitHub's current state after an interruption.
  The GoFastr workspace's `Follow GoFastr Native PRs` scheduled task follows
  each enrolled PR through merge. Report a PR closed before merge and resume
  if it reopens or has a linked replacement.

## Releases

Follow [RELEASING.md](RELEASING.md). Do not tag or push tags unless asked.
