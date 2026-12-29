package nativeui

import (
	"errors"
	"fmt"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

func validateViewGestures(g ViewGestures, actions map[string]Handle) error {
	if g.OnTap != nil {
		if (g.OnTap.Action != "" || g.OnTap.LocalMutation == nil) && (!behavior.SafeToken(g.OnTap.Action) || actions[g.OnTap.Action] == nil) {
			return fmt.Errorf("nativeui: undeclared onTap action %q", g.OnTap.Action)
		}
		if err := validateActionValues(g.OnTap.Values); err != nil {
			return err
		}
		if err := validateHapticToken(g.OnTap.Haptic); err != nil {
			return err
		}
		if !validNonNeg(g.OnTap.GuardInset, 128) {
			return errors.New("nativeui: invalid onTap guardInset")
		}
		if gi := g.OnTap.GuardInsets; gi != nil {
			if !validNonNeg(gi.Top, 128) || !validNonNeg(gi.Leading, 128) ||
				!validNonNeg(gi.Bottom, 128) || !validNonNeg(gi.Trailing, 128) {
				return errors.New("nativeui: invalid onTap guardInsets")
			}
		}
		if g.OnTap.FlashHex != "" && !validHexColor(g.OnTap.FlashHex) {
			return fmt.Errorf("nativeui: invalid onTap flashHex %q", g.OnTap.FlashHex)
		}
	}
	if g.OnMultiTap != nil {
		mt := g.OnMultiTap
		if (mt.Action != "" || mt.LocalMutation == nil) && (!behavior.SafeToken(mt.Action) || actions[mt.Action] == nil) {
			return fmt.Errorf("nativeui: undeclared onMultiTap action %q", mt.Action)
		}
		if err := validateActionValues(mt.Values); err != nil {
			return err
		}
		if mt.Touches != 0 && (mt.Touches < 2 || mt.Touches > 4) {
			return errors.New("nativeui: invalid onMultiTap touches")
		}
		if err := validateHapticToken(mt.Haptic); err != nil {
			return err
		}
		if mt.FlashHex != "" && !validHexColor(mt.FlashHex) {
			return fmt.Errorf("nativeui: invalid onMultiTap flash color %q", mt.FlashHex)
		}
		if len(mt.AccessibilityLabel) > 120 {
			return errors.New("nativeui: onMultiTap accessibilityLabel too long")
		}
	}
	if g.OnHold != nil {
		if (g.OnHold.Action != "" || g.OnHold.LocalMutation == nil) && (!behavior.SafeToken(g.OnHold.Action) || actions[g.OnHold.Action] == nil) {
			return fmt.Errorf("nativeui: undeclared onHold action %q", g.OnHold.Action)
		}
		if err := validateActionValues(g.OnHold.Values); err != nil {
			return err
		}
		if err := validateHapticToken(g.OnHold.Haptic); err != nil {
			return err
		}
		if g.OnHold.DelayMs < 0 || g.OnHold.DelayMs > 5000 || g.OnHold.RepeatMs < 0 || g.OnHold.RepeatMs > 5000 {
			return errors.New("nativeui: invalid onHold timing")
		}
		if !validNonNeg(g.OnHold.DragCancelPt, 256) {
			return errors.New("nativeui: invalid onHold dragCancelPt")
		}
	}
	if g.OnSwipe != nil {
		sw := g.OnSwipe
		if (sw.Action != "" || sw.LocalMutation == nil) && (!behavior.SafeToken(sw.Action) || actions[sw.Action] == nil) {
			return fmt.Errorf("nativeui: undeclared onSwipe action %q", sw.Action)
		}
		if err := validateActionValues(sw.Values); err != nil {
			return err
		}
		switch sw.Direction {
		case "", "any", "up", "down", "left", "right", "horizontal", "vertical":
		default:
			return fmt.Errorf("nativeui: invalid onSwipe direction %q", sw.Direction)
		}
		if sw.Touches < 0 || sw.Touches > 4 {
			return errors.New("nativeui: invalid onSwipe touches")
		}
		if err := validateHapticToken(sw.Haptic); err != nil {
			return err
		}
	}
	if g.OnScrub != nil {
		const maxScrubValue = 1_000_000_000
		sc := g.OnScrub
		if !behavior.SafeToken(sc.Action) || actions[sc.Action] == nil {
			return fmt.Errorf("nativeui: undeclared onScrub action %q", sc.Action)
		}
		if err := validateActionValues(sc.Values); err != nil {
			return err
		}
		if sc.TapHoldAction != "" {
			if !behavior.SafeToken(sc.TapHoldAction) || actions[sc.TapHoldAction] == nil {
				return fmt.Errorf("nativeui: undeclared onScrub tapHoldAction %q", sc.TapHoldAction)
			}
		}
		if err := validateActionValues(sc.TapHoldValues); err != nil {
			return err
		}
		if sc.InitialValue < -maxScrubValue || sc.InitialValue > maxScrubValue {
			return errors.New("nativeui: onScrub initialValue out of ±1e9 range")
		}
		if sc.MinValue != nil && (*sc.MinValue < -maxScrubValue || *sc.MinValue > maxScrubValue) {
			return errors.New("nativeui: onScrub minValue out of ±1e9 range")
		}
		if sc.MaxValue != nil && (*sc.MaxValue < -maxScrubValue || *sc.MaxValue > maxScrubValue) {
			return errors.New("nativeui: onScrub maxValue out of ±1e9 range")
		}
		if sc.MinValue != nil && sc.MaxValue != nil && *sc.MinValue > *sc.MaxValue {
			return errors.New("nativeui: invalid onScrub minValue/maxValue range")
		}
		if sc.MinValue != nil && sc.InitialValue < *sc.MinValue {
			return errors.New("nativeui: onScrub initialValue below minValue")
		}
		if sc.MaxValue != nil && sc.InitialValue > *sc.MaxValue {
			return errors.New("nativeui: onScrub initialValue above maxValue")
		}
		if sc.DelayMs < 0 || sc.DelayMs > 5000 {
			return errors.New("nativeui: invalid onScrub delayMs")
		}
		if sc.Step < 0 || sc.Step > 10000 || sc.FastStep < 0 || sc.FastStep > 100000 {
			return errors.New("nativeui: invalid onScrub step")
		}
		if !validUnit(sc.CenterFraction) {
			return errors.New("nativeui: invalid onScrub centerFraction")
		}
		if sc.AccentHex != "" && !validHexColor(sc.AccentHex) {
			return fmt.Errorf("nativeui: invalid onScrub accentHex %q", sc.AccentHex)
		}
		if sc.Label != "" && !uitext.Plain(sc.Label, 64) {
			return errors.New("nativeui: invalid onScrub label")
		}
		if err := validateHapticToken(sc.Haptic); err != nil {
			return err
		}
	}
	if g.OnDraw != nil {
		dr := g.OnDraw
		if !behavior.SafeToken(dr.Action) || actions[dr.Action] == nil {
			return fmt.Errorf("nativeui: undeclared onDraw action %q", dr.Action)
		}
		if err := validateActionValues(dr.Values); err != nil {
			return err
		}
		if dr.StrokeColorHex != "" && !validHexColor(dr.StrokeColorHex) {
			return fmt.Errorf("nativeui: invalid onDraw strokeColorHex %q", dr.StrokeColorHex)
		}
		if dr.GlowColorHex != "" && !validHexColor(dr.GlowColorHex) {
			return fmt.Errorf("nativeui: invalid onDraw glowColorHex %q", dr.GlowColorHex)
		}
		if !validNonNeg(dr.StrokeWidth, 40) {
			return errors.New("nativeui: invalid onDraw strokeWidth")
		}
		if dr.CommitDelayMs < 0 || dr.CommitDelayMs > 3000 {
			return errors.New("nativeui: invalid onDraw commitDelayMs")
		}
		if dr.MinTouches < 0 || dr.MinTouches > 5 {
			return errors.New("nativeui: invalid onDraw minTouches")
		}
		if err := validateHapticToken(dr.Haptic); err != nil {
			return err
		}
	}
	if g.Draggable != nil {
		if strings.TrimSpace(g.Draggable.Payload) == "" || len(g.Draggable.Payload) > 256 {
			return errors.New("nativeui: draggable requires a bounded non-empty payload")
		}
		if g.Draggable.SwirlMax < 0 || g.Draggable.SwirlMax > 99 {
			return errors.New("nativeui: invalid draggable swirlMax")
		}
		if g.Draggable.PreviewTintHex != "" && !validHexColor(g.Draggable.PreviewTintHex) {
			return fmt.Errorf("nativeui: invalid draggable previewTintHex %q", g.Draggable.PreviewTintHex)
		}
		if g.Draggable.DropBanner != "" && !uitext.Plain(g.Draggable.DropBanner, 64) {
			return errors.New("nativeui: invalid draggable dropBanner")
		}
		if g.Draggable.RemoveBanner != "" && !uitext.Plain(g.Draggable.RemoveBanner, 64) {
			return errors.New("nativeui: invalid draggable removeBanner")
		}
		if g.Draggable.ExcludeTargetID != "" && !behavior.SafeToken(g.Draggable.ExcludeTargetID) {
			return errors.New("nativeui: invalid draggable excludeTargetId")
		}
		if g.Draggable.HoldDelayMs != 0 && (g.Draggable.HoldDelayMs < 50 || g.Draggable.HoldDelayMs > 3000) {
			return errors.New("nativeui: invalid draggable holdDelayMs")
		}
		if g.Draggable.ExtractFromID != "" && !behavior.SafeToken(g.Draggable.ExtractFromID) {
			return errors.New("nativeui: invalid draggable extractFromId")
		}
		for name, label := range map[string]string{"moveLabel": g.Draggable.MoveLabel, "cancelLabel": g.Draggable.CancelLabel} {
			if label != "" && (strings.TrimSpace(label) == "" || !uitext.Plain(label, 120)) {
				return fmt.Errorf("nativeui: invalid draggable %s", name)
			}
		}
		if g.Draggable.MoveHint != "" && !uitext.Plain(g.Draggable.MoveHint, 256) {
			return errors.New("nativeui: invalid draggable moveHint")
		}
	}
	if g.DropTarget != nil {
		if !behavior.SafeToken(g.DropTarget.Action) || actions[g.DropTarget.Action] == nil {
			return fmt.Errorf("nativeui: undeclared dropTarget action %q", g.DropTarget.Action)
		}
		if err := validateActionValues(g.DropTarget.Values); err != nil {
			return err
		}
		if g.DropTarget.HighlightTintHex != "" && !validHexColor(g.DropTarget.HighlightTintHex) {
			return fmt.Errorf("nativeui: invalid dropTarget highlightTintHex %q", g.DropTarget.HighlightTintHex)
		}
		if p := g.DropTarget.Positions; p != nil {
			if p.ContainerID != "" && !behavior.SafeToken(p.ContainerID) {
				return errors.New("nativeui: invalid dropTarget positions containerId")
			}
			if p.Axis != "" && p.Axis != "vertical" && p.Axis != "horizontal" {
				return fmt.Errorf("nativeui: invalid dropTarget positions axis %q", p.Axis)
			}
			if p.IndicatorHex != "" && !validHexColor(p.IndicatorHex) {
				return fmt.Errorf("nativeui: invalid dropTarget positions indicatorHex %q", p.IndicatorHex)
			}
			for name, label := range map[string]string{"beforeLabel": p.BeforeLabel, "afterLabel": p.AfterLabel} {
				if label != "" && (strings.TrimSpace(label) == "" || !uitext.Plain(label, 120)) {
					return fmt.Errorf("nativeui: invalid dropTarget positions %s", name)
				}
			}
			for _, key := range []string{DropBeforeKey, DropAfterKey} {
				if _, taken := g.DropTarget.Values[key]; taken {
					return fmt.Errorf("nativeui: dropTarget values cannot set %q beside positions", key)
				}
			}
		}
	}
	if g.Motion != nil {
		if err := validateViewMotion(*g.Motion, actions); err != nil {
			return err
		}
	}
	return nil
}
