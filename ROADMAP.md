# Engineering roadmap

See the [status notes](docs/design/status.md) for platform evidence and
the [changelog](CHANGELOG.md) for released behavior. These priorities guide
future contributions without committing to release dates.

- **Renderer consistency.** Extend the [shared screen checks](render/internal/renderertest/contract.go)
  when adapters gain a control. Cover unavailable operations, focus and
  draft recovery. Keep OS integration tests alongside each adapter.
- **Smaller changes.** Extract build orchestration from the CLI one platform
  at a time. Preserve command output, artifact layout and error handling in
  tests. Reduce the [complexity baseline](scripts/gocognit-baseline.txt)
  as these paths change.
- **Regression detection.** Expand coverage floors after repeated Linux
  measurements. Add a historical starter at each compatibility boundary.
  Compare repeated benchmark samples on equivalent hosts before setting
  performance limits.
- **Device confidence.** Track repeatability of the scheduled emulator and
  simulator runs. Verify permissions, media, assistive technologies and
  interruption recovery on physical devices before claiming support.

The [contributor guide](CONTRIBUTING.md) lists checks for each area.
