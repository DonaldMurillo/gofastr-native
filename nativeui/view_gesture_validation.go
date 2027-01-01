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
		if err := validateGestureTap(g.OnTap, actions); err != nil {
			return err
		}
	}
	if g.OnMultiTap != nil {
		if err := validateGestureMultiTap(g.OnMultiTap, actions); err != nil {
			return err
		}
	}
	if g.OnHold != nil {
		if err := validateGestureHold(g.OnHold, actions); err != nil {
			return err
		}
	}
	if g.OnSwipe != nil {
		if err := validateGestureSwipe(g.OnSwipe, actions); err != nil {
			return err
		}
	}
	if g.OnScrub != nil {
		if err := validateGestureScrub(g.OnScrub, actions); err != nil {
			return err
		}
	}
	if g.OnDraw != nil {
		if err := validateGestureDraw(g.OnDraw, actions); err != nil {
			return err
		}
	}
	if g.Draggable != nil {
		if err := validateGestureDraggable(g.Draggable); err != nil {
			return err
		}
	}
	if g.DropTarget != nil {
		if err := validateGestureDropTarget(g.DropTarget, actions); err != nil {
			return err
		}
	}
	if g.Motion != nil {
		return validateViewMotion(*g.Motion, actions)
	}
	return nil
}

func validateGestureTap(tap *ViewAction, actions map[string]Handle) error {
	if (tap.Action != "" || tap.LocalMutation == nil) && (!behavior.SafeToken(tap.Action) || actions[tap.Action] == nil) {
		return fmt.Errorf("nativeui: undeclared onTap action %q", tap.Action)
	}
	if err := validateActionValues(tap.Values); err != nil {
		return err
	}
	if err := validateHapticToken(tap.Haptic); err != nil {
		return err
	}
	if !validNonNeg(tap.GuardInset, 128) {
		return errors.New("nativeui: invalid onTap guardInset")
	}
	if gi := tap.GuardInsets; gi != nil {
		if !validNonNeg(gi.Top, 128) || !validNonNeg(gi.Leading, 128) ||
			!validNonNeg(gi.Bottom, 128) || !validNonNeg(gi.Trailing, 128) {
			return errors.New("nativeui: invalid onTap guardInsets")
		}
	}
	if tap.FlashHex != "" && !validHexColor(tap.FlashHex) {
		return fmt.Errorf("nativeui: invalid onTap flashHex %q", tap.FlashHex)
	}
	return nil
}

func validateGestureMultiTap(mt *MultiTapAction, actions map[string]Handle) error {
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
	return nil
}

func validateGestureHold(hold *HoldAction, actions map[string]Handle) error {
	if (hold.Action != "" || hold.LocalMutation == nil) && (!behavior.SafeToken(hold.Action) || actions[hold.Action] == nil) {
		return fmt.Errorf("nativeui: undeclared onHold action %q", hold.Action)
	}
	if err := validateActionValues(hold.Values); err != nil {
		return err
	}
	if err := validateHapticToken(hold.Haptic); err != nil {
		return err
	}
	if hold.DelayMs < 0 || hold.DelayMs > 5000 || hold.RepeatMs < 0 || hold.RepeatMs > 5000 {
		return errors.New("nativeui: invalid onHold timing")
	}
	if !validNonNeg(hold.DragCancelPt, 256) {
		return errors.New("nativeui: invalid onHold dragCancelPt")
	}
	return nil
}

func validateGestureSwipe(sw *SwipeAction, actions map[string]Handle) error {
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
	return nil
}

func validateGestureScrub(sc *ScrubAction, actions map[string]Handle) error {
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
	if err := validateScrubRange(sc); err != nil {
		return err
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
	return nil
}

func validateGestureDraw(dr *DrawAction, actions map[string]Handle) error {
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
	return nil
}

func validateGestureDraggable(drag *DragSource) error {
	if strings.TrimSpace(drag.Payload) == "" || len(drag.Payload) > 256 {
		return errors.New("nativeui: draggable requires a bounded non-empty payload")
	}
	if drag.SwirlMax < 0 || drag.SwirlMax > 99 {
		return errors.New("nativeui: invalid draggable swirlMax")
	}
	if drag.PreviewTintHex != "" && !validHexColor(drag.PreviewTintHex) {
		return fmt.Errorf("nativeui: invalid draggable previewTintHex %q", drag.PreviewTintHex)
	}
	if drag.DropBanner != "" && !uitext.Plain(drag.DropBanner, 64) {
		return errors.New("nativeui: invalid draggable dropBanner")
	}
	if drag.RemoveBanner != "" && !uitext.Plain(drag.RemoveBanner, 64) {
		return errors.New("nativeui: invalid draggable removeBanner")
	}
	if drag.ExcludeTargetID != "" && !behavior.SafeToken(drag.ExcludeTargetID) {
		return errors.New("nativeui: invalid draggable excludeTargetId")
	}
	if drag.HoldDelayMs != 0 && (drag.HoldDelayMs < 50 || drag.HoldDelayMs > 3000) {
		return errors.New("nativeui: invalid draggable holdDelayMs")
	}
	if drag.HandleID != "" && !behavior.SafeToken(drag.HandleID) {
		return errors.New("nativeui: invalid draggable handleId")
	}
	if drag.ExtractFromID != "" && !behavior.SafeToken(drag.ExtractFromID) {
		return errors.New("nativeui: invalid draggable extractFromId")
	}
	for _, field := range [...]struct{ name, label string }{{"moveLabel", drag.MoveLabel}, {"cancelLabel", drag.CancelLabel}} {
		name, label := field.name, field.label
		if label != "" && (strings.TrimSpace(label) == "" || !uitext.Plain(label, 120)) {
			return fmt.Errorf("nativeui: invalid draggable %s", name)
		}
	}
	if drag.MoveHint != "" && !uitext.Plain(drag.MoveHint, 256) {
		return errors.New("nativeui: invalid draggable moveHint")
	}
	return nil
}

func validateGestureDropTarget(drop *DropZone, actions map[string]Handle) error {
	if !behavior.SafeToken(drop.Action) || actions[drop.Action] == nil {
		return fmt.Errorf("nativeui: undeclared dropTarget action %q", drop.Action)
	}
	if err := validateActionValues(drop.Values); err != nil {
		return err
	}
	if drop.HighlightTintHex != "" && !validHexColor(drop.HighlightTintHex) {
		return fmt.Errorf("nativeui: invalid dropTarget highlightTintHex %q", drop.HighlightTintHex)
	}
	if drop.Positions != nil {
		return validateDropPositions(drop.Positions, drop.Values)
	}
	return nil
}

func validateDropPositions(p *DropPositions, values map[string]string) error {
	if p.ContainerID != "" && !behavior.SafeToken(p.ContainerID) {
		return errors.New("nativeui: invalid dropTarget positions containerId")
	}
	if p.Axis != "" && p.Axis != "vertical" && p.Axis != "horizontal" {
		return fmt.Errorf("nativeui: invalid dropTarget positions axis %q", p.Axis)
	}
	if p.IndicatorHex != "" && !validHexColor(p.IndicatorHex) {
		return fmt.Errorf("nativeui: invalid dropTarget positions indicatorHex %q", p.IndicatorHex)
	}
	for _, field := range [...]struct{ name, label string }{{"beforeLabel", p.BeforeLabel}, {"afterLabel", p.AfterLabel}} {
		name, label := field.name, field.label
		if label != "" && (strings.TrimSpace(label) == "" || !uitext.Plain(label, 120)) {
			return fmt.Errorf("nativeui: invalid dropTarget positions %s", name)
		}
	}
	for _, key := range []string{DropBeforeKey, DropAfterKey} {
		if _, taken := values[key]; taken {
			return fmt.Errorf("nativeui: dropTarget values cannot set %q beside positions", key)
		}
	}
	return nil
}

func validateScrubRange(sc *ScrubAction) error {
	const maxScrubValue = 1_000_000_000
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
	return nil
}
