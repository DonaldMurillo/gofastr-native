package nativeui

import (
	"maps"
	"slices"
)

func float64PtrEqual(a, b *float64) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func intPtrEqual(a, b *int) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func gradientEqual(a, b *Gradient) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Kind == b.Kind && a.AngleDeg == b.AngleDeg && slices.Equal(a.Stops, b.Stops)
}

func fillEqual(a, b *Fill) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.SolidHex == b.SolidHex && gradientEqual(a.Gradient, b.Gradient)
}

func borderStyleEqual(a, b *BorderStyle) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.ColorHex == b.ColorHex && a.Width == b.Width && a.Radius == b.Radius && gradientEqual(a.Gradient, b.Gradient)
}

func shadowStyleEqual(a, b *ShadowStyle) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func edgeInsetsEqual(a, b *EdgeInsets) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func viewStyleEqual(a, b *ViewStyle) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Blur == b.Blur &&
		a.Flex == b.Flex &&
		a.Width == b.Width &&
		a.Height == b.Height &&
		a.MinWidth == b.MinWidth &&
		a.MinHeight == b.MinHeight &&
		a.MaxWidth == b.MaxWidth &&
		a.MaxHeight == b.MaxHeight &&
		a.RotationDeg == b.RotationDeg &&
		a.Scale == b.Scale &&
		a.OffsetX == b.OffsetX &&
		a.OffsetY == b.OffsetY &&
		a.SafeArea == b.SafeArea &&
		a.ShowsIndicator == b.ShowsIndicator &&
		a.ClipToBounds == b.ClipToBounds &&
		a.MultiTouch == b.MultiTouch &&
		a.AspectRatio == b.AspectRatio &&
		a.WidthFraction == b.WidthFraction &&
		a.HeightFraction == b.HeightFraction &&
		a.ClipShape == b.ClipShape &&
		float64PtrEqual(a.Opacity, b.Opacity) &&
		fillEqual(a.Background, b.Background) &&
		borderStyleEqual(a.Border, b.Border) &&
		shadowStyleEqual(a.Shadow, b.Shadow) &&
		edgeInsetsEqual(a.Padding, b.Padding)
}

func textStyleEqual(a, b *TextStyle) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Size == b.Size &&
		a.Weight == b.Weight &&
		a.ColorHex == b.ColorHex &&
		a.Align == b.Align &&
		a.Tabular == b.Tabular &&
		a.Monospace == b.Monospace &&
		a.AdjustsToFit == b.AdjustsToFit &&
		shadowStyleEqual(a.Shadow, b.Shadow)
}

func localMutationEqual(a, b *LocalMutation) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Key == b.Key &&
		a.Op == b.Op &&
		a.Bool == b.Bool &&
		a.Number == b.Number &&
		a.String == b.String &&
		slices.Equal(a.Cycle, b.Cycle)
}

func localConditionEqual(a, b *LocalCondition) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func localStateEqual(a, b map[string]LocalStateVar) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok {
			return false
		}
		if av.Type != bv.Type ||
			av.Bool != bv.Bool ||
			av.Number != bv.Number ||
			av.String != bv.String ||
			av.Reconcile != bv.Reconcile ||
			!float64PtrEqual(av.Min, bv.Min) ||
			!float64PtrEqual(av.Max, bv.Max) {
			return false
		}
	}
	return true
}

func viewBindingsEqual(a, b *ViewBindings) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.TextTemplate == b.TextTemplate &&
		a.CheckedKey == b.CheckedKey &&
		a.SelectedKey == b.SelectedKey &&
		a.OpenKey == b.OpenKey &&
		localConditionEqual(a.Visible, b.Visible) &&
		localConditionEqual(a.ActiveWhen, b.ActiveWhen) &&
		viewStyleEqual(a.ActiveStyle, b.ActiveStyle) &&
		textStyleEqual(a.ActiveTypography, b.ActiveTypography)
}

func viewActionEqual(a, b *ViewAction) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Action == b.Action &&
		a.Haptic == b.Haptic &&
		a.GuardInset == b.GuardInset &&
		a.FlashHex == b.FlashHex &&
		maps.Equal(a.Values, b.Values) &&
		edgeInsetsEqual(a.GuardInsets, b.GuardInsets) &&
		localMutationEqual(a.LocalMutation, b.LocalMutation)
}

func multiTapActionEqual(a, b *MultiTapAction) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Action == b.Action &&
		a.Touches == b.Touches &&
		a.Haptic == b.Haptic &&
		a.FlashHex == b.FlashHex &&
		a.AccessibilityLabel == b.AccessibilityLabel &&
		maps.Equal(a.Values, b.Values) &&
		localMutationEqual(a.LocalMutation, b.LocalMutation)
}

func holdActionEqual(a, b *HoldAction) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Action == b.Action &&
		a.DelayMs == b.DelayMs &&
		a.RepeatMs == b.RepeatMs &&
		a.DragCancelPt == b.DragCancelPt &&
		a.Haptic == b.Haptic &&
		maps.Equal(a.Values, b.Values) &&
		localMutationEqual(a.LocalMutation, b.LocalMutation)
}

func swipeActionEqual(a, b *SwipeAction) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Action == b.Action &&
		a.Direction == b.Direction &&
		a.Touches == b.Touches &&
		a.Haptic == b.Haptic &&
		maps.Equal(a.Values, b.Values) &&
		localMutationEqual(a.LocalMutation, b.LocalMutation)
}

func scrubActionEqual(a, b *ScrubAction) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Action == b.Action &&
		a.TapHoldAction == b.TapHoldAction &&
		a.InitialValue == b.InitialValue &&
		a.DelayMs == b.DelayMs &&
		a.Step == b.Step &&
		a.FastStep == b.FastStep &&
		a.CenterFraction == b.CenterFraction &&
		a.InstantDrag == b.InstantDrag &&
		a.AccentHex == b.AccentHex &&
		a.Label == b.Label &&
		a.Haptic == b.Haptic &&
		intPtrEqual(a.MinValue, b.MinValue) &&
		intPtrEqual(a.MaxValue, b.MaxValue) &&
		maps.Equal(a.Values, b.Values) &&
		maps.Equal(a.TapHoldValues, b.TapHoldValues)
}

func drawActionEqual(a, b *DrawAction) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Action == b.Action &&
		a.StrokeColorHex == b.StrokeColorHex &&
		a.GlowColorHex == b.GlowColorHex &&
		a.StrokeWidth == b.StrokeWidth &&
		a.CommitDelayMs == b.CommitDelayMs &&
		a.MinTouches == b.MinTouches &&
		a.Haptic == b.Haptic &&
		maps.Equal(a.Values, b.Values)
}

func dragSourceEqual(a, b *DragSource) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func dropPositionsEqual(a, b *DropPositions) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func dropZoneEqual(a, b *DropZone) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Action == b.Action &&
		a.HighlightTintHex == b.HighlightTintHex &&
		a.Banner == b.Banner &&
		maps.Equal(a.Values, b.Values) &&
		dropPositionsEqual(a.Positions, b.Positions)
}

func viewMotionEqual(a, b *ViewMotion) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Axis == b.Axis &&
		a.MinX == b.MinX &&
		a.MaxX == b.MaxX &&
		a.MinY == b.MinY &&
		a.MaxY == b.MaxY &&
		a.RubberBand == b.RubberBand &&
		a.InitialSnapID == b.InitialSnapID &&
		a.SpringDamping == b.SpringDamping &&
		a.SpringDurationMs == b.SpringDurationMs &&
		slices.Equal(a.SnapPoints, b.SnapPoints) &&
		slices.Equal(a.Bindings, b.Bindings) &&
		viewActionEqual(a.OnSnap, b.OnSnap)
}

func viewGesturesEqual(a, b *ViewGestures) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return viewActionEqual(a.OnTap, b.OnTap) &&
		multiTapActionEqual(a.OnMultiTap, b.OnMultiTap) &&
		holdActionEqual(a.OnHold, b.OnHold) &&
		swipeActionEqual(a.OnSwipe, b.OnSwipe) &&
		scrubActionEqual(a.OnScrub, b.OnScrub) &&
		drawActionEqual(a.OnDraw, b.OnDraw) &&
		dragSourceEqual(a.Draggable, b.Draggable) &&
		dropZoneEqual(a.DropTarget, b.DropTarget) &&
		viewMotionEqual(a.Motion, b.Motion)
}

func viewAnimationEqual(a, b *ViewAnimation) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.Kind != b.Kind ||
		a.DurationMs != b.DurationMs ||
		a.DelayMs != b.DelayMs ||
		a.Damping != b.Damping ||
		a.RepeatCount != b.RepeatCount ||
		a.AutoReverse != b.AutoReverse ||
		a.OnCompleteAction != b.OnCompleteAction ||
		a.TriggerKey != b.TriggerKey ||
		len(a.Sequence) != len(b.Sequence) ||
		!localMutationEqual(a.OnComplete, b.OnComplete) ||
		!maps.Equal(a.OnCompleteValues, b.OnCompleteValues) {
		return false
	}
	for i := range a.Sequence {
		as, bs := &a.Sequence[i], &b.Sequence[i]
		if as.Kind != bs.Kind ||
			as.DurationMs != bs.DurationMs ||
			as.DelayMs != bs.DelayMs ||
			as.Damping != bs.Damping ||
			as.Scale != bs.Scale ||
			as.RotationDeg != bs.RotationDeg ||
			as.OffsetX != bs.OffsetX ||
			as.OffsetY != bs.OffsetY ||
			!float64PtrEqual(as.Opacity, bs.Opacity) ||
			!localMutationEqual(as.OnComplete, bs.OnComplete) {
			return false
		}
	}
	return true
}
