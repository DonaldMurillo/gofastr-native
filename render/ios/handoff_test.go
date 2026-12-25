package ios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/handoff"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// TestSystemHandoffSwiftContracts checks that Swift takes what Go sends, builds the address the
// system app reads, and refuses the same requests as Go.
func TestSystemHandoffSwiftContracts(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	type sample struct {
		Request json.RawMessage `json:"request"`
		URL     string          `json:"url"`
	}
	var samples []sample
	add := func(request handoff.Request, url string) {
		t.Helper()
		if err := request.Validate(); (err == nil) != (url != "") {
			t.Fatalf("Go validation of %+v = %v, want an address %q", request, err, url)
		}
		encoded, err := json.Marshal(nativeui.ServiceRequest{ID: "handoff", Handoff: &request})
		if err != nil {
			t.Fatal(err)
		}
		samples = append(samples, sample{encoded, url})
	}
	add(handoff.Request{Operation: handoff.Dial, Number: "+12025550101"}, "tel:+12025550101")
	add(handoff.Request{Operation: handoff.Dial, Number: "911"}, "tel:911")
	add(handoff.Request{Operation: handoff.SMS}, "sms:")
	add(handoff.Request{Operation: handoff.SMS, Number: "5550101", Body: "Here & now?"}, "sms:5550101&body=Here%20%26%20now%3F")
	add(handoff.Request{Operation: handoff.Mail}, "mailto:")
	add(handoff.Request{Operation: handoff.Mail, Recipient: "demo+tag@example.invalid", Subject: "A & B", Body: "é=1#2"},
		"mailto:demo%2Btag@example.invalid?subject=A%20%26%20B&body=%C3%A9%3D1%232")
	add(handoff.Request{Operation: handoff.SMS, Body: "👩\u200d💻"}, "sms:&body=%F0%9F%91%A9%E2%80%8D%F0%9F%92%BB")
	for _, bad := range []handoff.Request{
		{Operation: handoff.Dial}, {Operation: handoff.Dial, Number: "*21*5550101#"}, {Operation: handoff.Dial, Number: "5550101", Body: "Hi"},
		{Operation: handoff.Dial, Number: "1234567890123456"}, {Operation: handoff.Dial, Number: "911\n"},
		{Operation: handoff.SMS, Number: "5550101&body=x"}, {Operation: handoff.SMS, Subject: "Hi"},
		{Operation: handoff.Mail, Recipient: "a@example.invalid?bcc=b@example.invalid"}, {Operation: handoff.Mail, Recipient: "a@example.invalid,b@example.invalid"},
		{Operation: handoff.Mail, Number: "5550101"}, {Operation: handoff.Mail, Body: "two\nlines"}, {Operation: handoff.SMS, Body: "\u0085"},
	} {
		add(bad, "")
	}
	directory := t.TempDir()
	fixture, err := json.Marshal(samples)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "handoff.json")
	if err := os.WriteFile(path, fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	compileRunChecks(t, directory, "handoff-checks", "import Foundation\n"+draftDTOs(t)+handoffChecks,
		"handoff checks do not compile", "composer or dialer handoff regression", swiftSources(t, directory, Sources, rendererSourceFiles...), []string{path})
}

func TestSystemHandoffWiring(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`"system-handoff/v1": handoffOperations.isEmpty ? "unavailable" : "available"`,
			"MobileSystemHandoffRequest.operations(canOpen: UIApplication.shared.canOpenURL)",
			"request.ar != nil || request.handoff != nil",
			"request.handoff?.perform(open: open, completion: settle)",
		},
		"GofastrNative.swift": {`operations["system-handoff/v1"] = GofastrServiceRunner.handoffOperations`},
	}, "%s is missing composer and dialer wiring")
}

const handoffChecks = `
@main
enum HandoffChecks {
    static func main() throws {
        struct Sample: Decodable { let request: MobileServiceRequest; let url: String }
        let samples = try JSONDecoder().decode([Sample].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        for sample in samples {
            let handoff = sample.request.handoff!
            if sample.url.isEmpty {
                do {
                    try sample.request.validate()
                    preconditionFailure("accepted \(handoff)")
                } catch MobileServiceFailure.invalid {}
                handoff.perform(open: { url, _ in preconditionFailure("opened \(url)") }, completion: { precondition($0.status == "failed") })
                continue
            }
            try sample.request.validate()
            for accepted in [false, true] {
                var finishOpen: ((Bool) -> Void)?
                var results: [String] = []
                handoff.perform(open: { url, callback in
                    precondition(url.absoluteString == sample.url, "\(url.absoluteString) is not \(sample.url)")
                    finishOpen = callback
                }, completion: { results.append($0.status) })
                precondition(results.isEmpty, "the handoff must wait for the system callback")
                finishOpen!(accepted)
                precondition(results == [accepted ? "completed" : "unsupported"])
            }
        }
        let commit = Data(#"{"id":"one","commit":true,"handoff":{"operation":"dial","number":"911"}}"#.utf8)
        do {
            try JSONDecoder().decode(MobileServiceRequest.self, from: commit).validate()
            preconditionFailure("a handoff saved an editor")
        } catch MobileServiceFailure.invalid {}
        precondition(MobileSystemHandoffRequest.operations { $0.scheme != "tel" } == ["mail", "sms"])
        precondition(MobileSystemHandoffRequest.operations { _ in false }.isEmpty)
    }
}
`
