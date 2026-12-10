package windows

import "github.com/DonaldMurillo/gofastr-native/nativeui"

const (
	pbmSetPos     = 0x0402 // WM_USER + 2
	pbmSetRange32 = 0x0406 // WM_USER + 6
)

func (w *window) updateProgress(p *pane, old, progress *nativeui.Progress) {
	if progress == nil {
		if old != nil {
			visible(p.progressLabel, false)
			visible(p.progressBar, false)
			w.access.clear(p.progressBar)
		}
		return
	}
	if old == nil || old.Label != progress.Label {
		setIfChanged(p.progressLabel, progress.Label)
		w.access.setName(p.progressBar, progress.Label)
	}
	if old == nil || old.Max != progress.Max {
		send(p.progressBar, pbmSetRange32, 0, uintptr(progress.Max))
	}
	if old == nil || old.Value != progress.Value || old.Max != progress.Max {
		send(p.progressBar, pbmSetPos, uintptr(progress.Value), 0)
	}
	if old == nil {
		visible(p.progressLabel, true)
		visible(p.progressBar, true)
	}
}

func (w *window) layoutProgress(p *pane, x, y, width int) int {
	if p.view.Progress == nil {
		return y
	}
	labelHeight, barHeight := w.lineHeight(w.fonts.body), w.px(12)
	move(p.progressLabel, x, y, width, labelHeight)
	y += labelHeight + w.px(tightEP)
	move(p.progressBar, x, y, width, barHeight)
	return y + barHeight + w.px(gapEP)
}
