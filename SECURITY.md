# Reporting a security issue

Use [private vulnerability reporting](https://github.com/DonaldMurillo/gofastr-native/security/advisories/new)
when available. Otherwise ask a maintainer for a private channel without
sharing details publicly. Include the module version, platform, steps to
reproduce, expected behavior and impact. Remove credentials, user data,
signing files and private application code.

## Local verification

Install the same scanner as CI and run from the repository root.

```sh
GOWORK=off go install golang.org/x/vuln/cmd/govulncheck@v1.7.0
make security
```

This verifies downloaded modules, runs the repository's credential and
signing-file checks and scans reachable Go vulnerabilities in each module
for the current host. Linux CI cannot check platform-only dependencies for
other operating systems. Run the same command on the affected platform
before shipping a platform-specific fix. Rotate any exposed credentials
immediately, even if a commit has been reverted.
