//gofastr:test-reads cmd/gofastr-native/testdata/named_jobs_android.txt

package android

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/jobs"
)

func TestNamedJobsAcrossProcesses(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"javac", "java"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("missing %s", tool)
		}
	}
	dir := t.TempDir()
	// Use the same Android stand-ins as the generated host's scheduler tests.
	stubs, err := os.ReadFile("../../cmd/gofastr-native/testdata/named_jobs_android.txt")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir,
		"NamedBackgroundJobs.java", "BackgroundJobs.java", "BackendRuntime.java", "JSON.java",
		"testdata/JobRestartChecks.java"}
	for _, chunk := range strings.Split(string(stubs), "\n--- ")[1:] {
		name, body, _ := strings.Cut(chunk, "\n")
		path := filepath.Join(dir, strings.TrimSpace(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if out, err := exec.CommandContext(t.Context(), "javac", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile job restart checks: %v\n%s", err, out)
	}

	// Each JVM has new service, worker and runtime state. Only the simulated
	// scheduler snapshot and the adapter's own files cross the process boundary.
	files := t.TempDir()
	run := func(stage string) map[jobs.Name]jobs.State {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "java", "-ea", "-Dgofastr.test.filesDir="+files,
			"-cp", dir, "dev.gofastr.nativeui.JobRestartChecks", stage)
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
		var states map[jobs.Name]jobs.State
		if err := json.Unmarshal(out, &states); err != nil {
			t.Fatalf("%s: %v: %s", stage, err, out)
		}
		for _, name := range []jobs.Name{"sync", "upload", "cleanup", "temporary"} {
			request := jobs.Request{Operation: jobs.Status, Name: name}
			if err := request.Accept(states[name]); err != nil {
				t.Fatalf("%s: %s: %v: %s", stage, name, err, out)
			}
		}
		return states
	}

	before := run("interrupt")
	for _, name := range []jobs.Name{"upload", "cleanup", "temporary"} {
		state := before[name]
		if state.Phase != jobs.PhaseScheduled || state.Persisted != (name != "temporary") {
			t.Fatalf("unexpected initial schedule for %s: %+v", name, state)
		}
	}
	sync := before["sync"]
	if sync.Phase != jobs.PhaseRunning || !sync.Persisted || sync.AttemptCount != 1 || sync.LastRunAtMillis <= 0 ||
		sync.Progress == nil || *sync.Progress != (jobs.Progress{Completed: 2, Total: 5, Label: "Syncing"}) {
		t.Fatalf("missing running history: %+v", sync)
	}
	restarted := run("restart")
	sync.Phase = jobs.PhaseScheduled
	if !reflect.DeepEqual(restarted["sync"], sync) || !restarted["temporary"].Scheduled || restarted["temporary"].Persisted {
		t.Fatalf("restart lost progress or a pending schedule: %+v", restarted)
	}
	if restarted["upload"].Phase != jobs.PhaseScheduled || !restarted["upload"].Persisted ||
		restarted["cleanup"].Phase != jobs.PhaseCancelled {
		t.Fatalf("replacement or cancellation missing: %+v", restarted)
	}

	boot := run("boot")
	restarted["temporary"] = jobs.State{Name: "temporary", Phase: jobs.PhaseIdle}
	if !reflect.DeepEqual(boot, restarted) {
		t.Fatalf("unexpected states after simulated reboot: got %+v, want %+v", boot, restarted)
	}
	final := run("verify")
	sync, upload := final["sync"], final["upload"]
	if !sync.Persisted || sync.Phase != jobs.PhaseSucceeded || sync.AttemptCount != 3 ||
		sync.Progress == nil || sync.Progress.Completed != 4 || sync.LastRunAtMillis < boot["sync"].LastRunAtMillis {
		t.Fatalf("wrong periodic history: %+v", sync)
	}
	if upload.Scheduled || upload.Phase != jobs.PhaseSucceeded || upload.AttemptCount != 1 || upload.LastRunAtMillis <= 0 ||
		upload.Progress == nil || *upload.Progress != (jobs.Progress{Completed: 5, Total: 5, Label: "Done"}) ||
		!reflect.DeepEqual(final["cleanup"], boot["cleanup"]) {
		t.Fatalf("one-shot or cancelled job restored incorrectly: %+v", final)
	}
}
