package android_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

// TestAndroidFieldErrorsJVM runs the class that puts the errors of a refused
// action at their fields, and the one that opens what hides them.
func TestAndroidFieldErrorsJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	class := javaSectionBetween(t, string(activity), "    static final class FieldErrors {", "    /** Which edit a composer shows,")
	file := writeJavaFile(t, t.TempDir(), "FieldErrorsFixture.java", `import java.util.*;

public class FieldErrorsFixture {
`+class+`
    static final class Row implements FieldErrors.Field {
        final String label;
        String error = "";
        int opened, revealed;
        Row(String label) { this.label = label; }
        public String label() { return label; }
        public void setError(String message) { error = message; }
        public void open() { opened++; }
        public void reveal() { revealed++; }
    }
    static final class Section implements FieldPanels.Panel {
        final List<Object> fields;
        boolean open;
        Section(Object... fields) { this.fields = Arrays.asList(fields); }
        public boolean holds(Object field) { return fields.contains(field); }
        public boolean isOpen() { return open; }
        public void toggle() { open = !open; }
    }
    static void check(boolean ok, String what) { if (!ok) throw new AssertionError(what); }

    public static void main(String[] args) {
        FieldErrors form = new FieldErrors();
        Row title = new Row("Title"), day = new Row("Reminder date"), amount = new Row("Amount");
        form.put("title", title);
        form.put("day", day);
        form.put("amount", amount);

        Map<String, String> errors = new LinkedHashMap<>();
        errors.put("amount", "Enter a number.");
        errors.put("owner", "Choose an owner.");
        errors.put("day", "Choose a date.");
        form.show("Check the form.", errors);
        check(title.error.isEmpty() && title.opened == 0 && title.revealed == 0, "a field without an error is left alone");
        check(day.error.equals("Choose a date.") && amount.error.equals("Enter a number."), "every refused field shows its error");
        check(day.opened == 1 && amount.opened == 1, "what hides a refused field opens");
        check(day.revealed == 1 && amount.revealed == 0, "the form scrolls to the first refused field in its own order");
        check(form.status().equals("Check the form.\nChoose an owner."), "the status has the error without a field: " + form.status());
        check(form.spoken().equals("Reminder date: Choose a date.\nAmount: Enter a number."), "the others are spoken by label: " + form.spoken());
        check(!(form.status() + form.spoken()).contains("owner:"), "no key is shown");

        form.clear("day");
        form.clear("missing");
        check(day.error.isEmpty() && amount.error.equals("Enter a number."), "changing a field clears its own error");

        form.show("Enter a number.", Map.of("amount", "Enter a number.", "owner", "Enter a number."));
        check(amount.error.equals("Enter a number.") && day.error.isEmpty(), "a new refusal replaces the last one");
        check(form.status().equals("Enter a number.") && form.spoken().isEmpty(), "the message is not repeated: " + form.status() + form.spoken());

        form.show("Try again.", Map.of());
        check(amount.error.isEmpty() && amount.revealed == 1 && form.spoken().isEmpty(), "a refusal without fields clears them");
        check(!form.isEmpty(), "the fields stay");
        form.clear();
        check(form.isEmpty(), "a locked screen forgets them");

        FieldPanels panels = new FieldPanels();
        Section details = new Section("labels", "estimate"), filters = new Section("team");
        panels.add(details);
        panels.add(filters);
        panels.open("title");
        check(!details.open && !filters.open, "a field outside opens nothing");
        panels.open("labels");
        check(details.open && !filters.open, "only what hides the field opens");
        panels.open("estimate");
        check(details.open, "a second error in it does not close it");
        panels.open("team");
        check(details.open && filters.open, "each panel opens");
        filters.open = false;
        panels.clear();
        panels.open("team");
        check(!filters.open, "a locked screen forgets its panels");
        System.out.println("PASS");
    }
}
`)
	if out, err := exec.Command(javac, file).CombinedOutput(); err != nil {
		t.Fatalf("javac failed: %v\n%s", err, out)
	}
	out, err := exec.Command(java, "-cp", filepath.Dir(file), "FieldErrorsFixture").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "PASS" {
		t.Fatalf("%v\n%s", err, out)
	}
}
