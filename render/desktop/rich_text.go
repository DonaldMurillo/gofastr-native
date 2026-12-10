package desktop

import "github.com/DonaldMurillo/gofastr-native/nativeui"

type textRun struct{ start, end int }

func richTextArea(key, label string, rich nativeui.RichText) Node {
	node := TextArea(key, Field{Placeholder: label, Value: rich.PlainText(), ReadOnly: true})
	at := 0
	for _, span := range rich {
		end := at + len(span.Text)
		if span.Bold {
			if last := len(node.bold) - 1; last >= 0 && node.bold[last].end == at {
				node.bold[last].end = end
			} else {
				node.bold = append(node.bold, textRun{start: at, end: end})
			}
		}
		at = end
	}
	return node
}

// textParts splits a line or part of a line into runs for both measurement
// and painting. Offsets are byte boundaries in the read-only buffer.
func textParts(value string, bold []textRun, start, end int, visit func(string, bool)) {
	for _, run := range bold {
		if run.end <= start {
			continue
		}
		if run.start >= end {
			break
		}
		if start < run.start {
			visit(value[start:run.start], false)
		}
		from, to := max(start, run.start), min(end, run.end)
		visit(value[from:to], true)
		start = to
	}
	if start < end {
		visit(value[start:end], false)
	}
}
