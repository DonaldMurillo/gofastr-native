# Native runtime reliability notes

## 2026-11-05 - Draft acknowledgement is an action and leave barrier
- Scope: shared-editor, nativeui, persistence, restart.
- Trigger: failed pending checkpoints dispatched mutations; unknown `leave keep` escaped; failed discard cleanup erased the live buffer; stale completions emitted effects.
- Approach: acknowledge the full pending/current snapshot before dispatch, report `draft` errors without executing actions, and allow neither leave nor effects after persistence failure. A failed admission is a known unexecuted save, not an unknown business outcome.
- Cleanup: retain the live buffer until conditional discard succeeds; checkpoint completed clean state before cleanup, and ignore clean residue when opening against fresh repository data. Treat a failed conditional match as a conflict unless readback proves absence.
- Identity: checkpoint the canonical draft key before clearing the create key; preserve the old pending record on either failure. Check both semantic owners during interrupted migration, including discard/close.
- Evidence: `nativeui/runtime_reliability_test.go` uses external `CommandJSON` calls, actual file storage, lost acknowledgements, cleanup conflicts, active writes, and fresh runtime instances; `examples/notes/notesnative/reliability_test.go` covers actual `Stop`/`Start` and an `ENOTDIR` storage fault through the gomobile binding.
- Next time: run `go test -race ./nativeui ./behavior ./examples/notes/notesnative`, repeat with `GOWORK=off`, and keep protocol/process-lifecycle evidence distinct from abrupt process-kill or renderer/device acceptance.

## 2026-12-11 — Protected UIKit export settlement
- Scope: UIKit streamed export, privacy lock.
- Trigger: The provider could publish after the exporter locked and lose its terminal result.
- Approach: Arbitrate cancellation at the move boundary. Revoke the Go bridge before checking clean EOF and retain only the opaque IDs and status needed for settlement under a cap independent of screen slots. Reclaim settled receipts first at capacity. Give each Files picker its own serial worker. Order status-only commands after the Go lock so an old editor revision cannot reject them.
- Evidence: `TestStreamedFilePickerLifecycle/blocked-export` holds the move until the next import completes. `TestUIKitStreamExportSettlesWhenItsProtectedOwnerLocks` opens the lock screen at `MaxSessions=1`. `TestRevokedExportReserveReclaimsSettledReceiptFirst` exercises admission at receipt capacity.
- Next time: Exercise a second picker while publication is blocked, and open the lock screen at the live limit before settling the export.
- Status: active.
