# Contributing to GoFastr Native

Start with the [architecture guide](ARCHITECTURE.md) for package boundaries
and the [test setup](README.md#run-the-tests) for platform prerequisites.
Use the Go version in [go.mod](go.mod) with `GOWORK=off` so a local workspace
cannot hide a dependency on unreleased code.

1. Reproduce the issue in the closest existing test suite. For a new
   capability, cover the unavailable path and the renderer negotiation.
2. Run the changed packages directly and use `make test` for the affected
   packages. Declare file inputs outside the import graph as described in
   [Test a change](ARCHITECTURE.md#test-a-change).
3. Run `make lint` and `make quality`. Install the pinned tools from
   [Verification](.github/workflows/verification.yml). Run `make security`
   with the govulncheck version in [CI](.github/workflows/ci.yml) when
   reviewing module changes.
4. In the pull request, explain the observable change, tests run, platform
   and limitations. Keep signing material and personal data out of fixtures
   and logs. Report vulnerabilities using [SECURITY.md](SECURITY.md).

## Choose the relevant checks

| Change | Command | What to look for |
| --- | --- | --- |
| Runtime or concurrency | `make test-race` | Concurrent callbacks and state access |
| Renderer or extension | `make coverage` | Linux coverage for each audited package |
| Test selection | `make test-reads-audit` | Test inputs missed by affected selection |
| View updates | `make mutate` | Each omitted field update must fail the targeted test |
| Runtime or terminal performance | `make bench-smoke` | One iteration per benchmark, with no timing threshold |
| Parsers and view patches | `make fuzz FUZZTIME=30s` | Save minimized failures as regression cases |
| Compatibility | `make upgrade-fixtures` | Historical starter tests pass against this checkout |
| Cross-module work | `make test-all` | Root and nested modules plus WebView JavaScript |

Upgrade checks need the `v0.16.0` and `v0.17.0` tags. Fetch them with
`git fetch origin tag v0.16.0 tag v0.17.0` in a shallow clone. These checks
rebuild historical source against the local library. Data migrations and
upgrades of installed applications require separate acceptance tests.

## Platform evidence

[Mobile acceptance](.github/workflows/mobile.yml) runs weekly and on manual
dispatch. The Android job builds Notes on a disposable hosted Linux runner
with KVM and exercises the emulator through ADB. The iOS job runs scanner
UI tests on an installed iPhone simulator. Use the
[device guide](docs/running-on-devices.md) for hardware checks. Record
builds, simulated behavior, hardware results and accessibility checks
separately in the [status notes](docs/design/status.md). Mark missing
evidence **NOT RUN**.
