package nativeui

import (
	"context"
	"math"
	"reflect"
	"strconv"
	"testing"
)

var builderActionNames = []string{"save", "delete", "toggle", "tap", "hold", "drop", "search", "type", "volume", "range", "close", "inc"}

func builderActions() map[string]Handle {
	actions := map[string]Handle{}
	for _, name := range builderActionNames {
		actions[name] = func(context.Context, Request) (Result, error) { return Result{}, nil }
	}
	return actions
}

// builderStyledBase sets every nested pointer a modifier can touch.
func builderStyledBase() View {
	children := make([]View, 1, 4) // spare capacity: Append must not write into it
	children[0] = Text("child")
	base := Box(children...).
		Named("base").
		Bg("#101010").
		Border("#202020", 1, 8).
		Shadow("#000000", 4, 0.5, 0, 2).
		Padding(12).
		Opacity(0.9).
		Font(16, "medium", "#FFFFFF").
		TextShadow("#000000", 2, 0.4, 0, 1).
		OnTap("tap", TapParam("k", "v"), TapGuardEdges(1, 2, 3, 4)).
		OnHold("hold", HoldParam("h", "1")).
		Draggable("chip").
		DropTarget("drop", DropParam("d", "1")).
		Animate("pulse", 800, AnimInfinite()).
		Param("id", "1")
	return base
}

func TestViewBuilderBranchingNeverMutatesBase(t *testing.T) {
	base := builderStyledBase()
	snapshot := cloneView(base)

	a := base.
		Bg("#AA0000").
		BgLinear(90, Stop("#000000", 0), Stop("#FFFFFF", 1)).
		Border("#AA0000", 2, 4).
		Radius(20).
		Shadow("#AA0000", 8, 1, 1, 1).
		PaddingXY(4, 6).
		Opacity(0.2).
		Size(10, 10).
		Font(20, "bold", "#AA0000").
		FontSize(22).
		TextShadow("#AA0000", 3, 1, 1, 1).
		OnTap("tap", TapParam("k", "a")).
		OnHold("hold", HoldParam("h", "a")).
		Draggable("a-chip", DragPreview("A", "#AA0000")).
		DropTarget("drop", DropHighlight("#AA0000"), DropParam("d", "a")).
		Animate("spin", 100).
		Param("id", "a").
		Append(Text("a-only"))
	b := base.
		PaddingEdges(1, 2, 3, 4).
		ClipRounded(3).
		TextColor("#00AA00").
		OnTap("tap", TapFlash("#00AA00"), TapGuardEdges(5, 5, 5, 5)).
		Params(map[string]string{"id": "b"}).
		Append(Text("b-only"))

	if !reflect.DeepEqual(base, snapshot) {
		t.Fatalf("branching changed the base:\ngot:  %+v\nwant: %+v", base, snapshot)
	}
	for name, variant := range map[string]View{"a": a, "b": b} {
		if variant.Style == base.Style || variant.Style.Border == base.Style.Border ||
			variant.Style.Shadow == base.Style.Shadow || variant.Style.Padding == base.Style.Padding ||
			variant.Style.Background == base.Style.Background || variant.Style.Opacity == base.Style.Opacity {
			t.Fatalf("variant %s shares a style pointer with base", name)
		}
		if variant.Typography == base.Typography || variant.Typography.Shadow == base.Typography.Shadow {
			t.Fatalf("variant %s shares typography with base", name)
		}
		if variant.Gestures == base.Gestures || variant.Gestures.OnTap == base.Gestures.OnTap ||
			variant.Gestures.OnHold == base.Gestures.OnHold || variant.Gestures.Draggable == base.Gestures.Draggable ||
			variant.Gestures.DropTarget == base.Gestures.DropTarget {
			t.Fatalf("variant %s shares gestures with base", name)
		}
		if &variant.Children[0] == &base.Children[0] {
			t.Fatalf("variant %s shares the children backing array with base", name)
		}
	}
	if a.Animation == base.Animation {
		t.Fatal("Animate reused the base animation")
	}
	if got := a.Children[1].Text; got != "a-only" {
		t.Fatalf("a's appended child = %q", got)
	}
	if got := b.Children[1].Text; got != "b-only" {
		t.Fatalf("b's appended child = %q, Append wrote into a shared array", got)
	}

	// Writing through every nested pointer of a variant leaves the base alone.
	a.Style.Border.Radius = 99
	a.Style.Shadow.Radius = 99
	a.Style.Padding.Top = 99
	*a.Style.Opacity = 0
	a.Style.Background.Gradient.Stops[0].ColorHex = "#123456"
	a.Typography.Size = 99
	a.Typography.Shadow.Radius = 99
	a.Gestures.OnTap.Values["k"] = "mutated"
	a.Gestures.OnHold.Values["h"] = "mutated"
	a.Gestures.DropTarget.Values["d"] = "mutated"
	a.Gestures.Draggable.Payload = "mutated"
	a.Animation.DurationMs = 1
	a.Values["id"] = "mutated"
	a.Children[0].Text = "mutated"
	b.Gestures.OnTap.GuardInsets.Top = 99
	b.Values["id"] = "mutated"
	if !reflect.DeepEqual(base, snapshot) {
		t.Fatalf("writing through a variant changed the base:\ngot:  %+v\nwant: %+v", base, snapshot)
	}
}

func TestViewBuilderOptionsCopyCallerMaps(t *testing.T) {
	values := map[string]string{"k": "v"}
	stops := []ColorStop{Stop("#000000", 0), Stop("#FFFFFF", 1)}
	options := []ViewPickerOption{PickerOption("a", "A"), PickerOption("b", "B")}
	v := Box().
		Params(values).
		OnTap("tap", TapParams(values)).
		OnHold("hold", HoldParams(values)).
		DropTarget("drop", DropParams(values)).
		BgLinear(0, stops...)
	p := Picker(options, "a", "range")
	values["k"] = "changed"
	stops[0].ColorHex = "#FF0000"
	options[0].Label = "changed"
	for name, got := range map[string]string{
		"Params":     v.Values["k"],
		"TapParams":  v.Gestures.OnTap.Values["k"],
		"HoldParams": v.Gestures.OnHold.Values["k"],
		"DropParams": v.Gestures.DropTarget.Values["k"],
	} {
		if got != "v" {
			t.Errorf("%s kept a reference to the caller's map: %q", name, got)
		}
	}
	if v.Style.Background.Gradient.Stops[0].ColorHex != "#000000" {
		t.Error("BgLinear kept a reference to the caller's stops")
	}
	if p.Options[0].Label != "A" {
		t.Error("Picker kept a reference to the caller's options")
	}
}

func TestViewBuilderModifiersSetFields(t *testing.T) {
	v := Box().
		Gap(6).ColGap(3).AlignItems("center").JustifyContent("space-between").
		Blur("dark").Flex(2).Width(100).Height(50).MinSize(10, 20).MaxSize(300, 400).
		WidthFrac(0.5).HeightFrac(0.25).AspectRatio(1.5).Rotate(45).Scale(1.2).Offset(3, -4).
		SafeArea().ScrollIndicator(true).ClipToBounds().MultiTouch().
		FontWeight("bold").TextAlign("center").Tabular().Monospace().AdjustsToFit().Lines(2).
		SetDisabled(true).Tint("#123456").A11y("Label", "Hint", "box-id")
	s, ty := v.Style, v.Typography
	switch {
	case v.Spacing != 6, v.ColumnSpacing != 3, v.Align != "center", v.Justify != "space-between":
		t.Fatalf("layout fields: %+v", v)
	case s.Blur != "dark", s.Flex != 2, s.Width != 100, s.Height != 50, s.MinWidth != 10, s.MinHeight != 20,
		s.MaxWidth != 300, s.MaxHeight != 400, s.WidthFraction != 0.5, s.HeightFraction != 0.25,
		s.AspectRatio != 1.5, s.RotationDeg != 45, s.Scale != 1.2, s.OffsetX != 3, s.OffsetY != -4,
		!s.SafeArea, !s.ShowsIndicator, !s.ClipToBounds, !s.MultiTouch:
		t.Fatalf("style fields: %+v", *s)
	case ty.Weight != "bold", ty.Align != "center", !ty.Tabular, !ty.Monospace, !ty.AdjustsToFit:
		t.Fatalf("typography fields: %+v", *ty)
	case v.MaxLines != 2, !v.Disabled, v.TintHex != "#123456",
		v.AccessibilityLabel != "Label", v.AccessibilityHint != "Hint", v.AccessibilityID != "box-id":
		t.Fatalf("node fields: %+v", v)
	}
	if got := Box().Radius(8).Border("#FFFFFF", 1, 4).Style.Border; got.Radius != 4 || got.Width != 1 {
		t.Fatalf("Border should replace the border: %+v", *got)
	}
	if got := Box().Border("#FFFFFF", 1, 4).Radius(12).Style.Border; got.Radius != 12 || got.ColorHex != "#FFFFFF" {
		t.Fatalf("Radius should keep color and width: %+v", *got)
	}
	if got := Text("x").Font(20, "bold", "#FFFFFF").Font(0, "", "#000000").Typography; got.Size != 20 || got.Weight != "bold" || got.ColorHex != "#000000" {
		t.Fatalf("Font zero arguments should keep the old value: %+v", *got)
	}
	if got := Box().A11yLabel("L").A11yHint("H").A11yID("I").A11y("", "", ""); got.AccessibilityLabel != "L" || got.AccessibilityHint != "H" || got.AccessibilityID != "I" {
		t.Fatalf("A11y with empty arguments should keep values: %+v", got)
	}

	tap := Box().OnTap("tap", TapHaptic("light"), TapFlash("#FFFFFF33"), TapGuard(4)).Gestures.OnTap
	if tap.Haptic != "light" || tap.FlashHex != "#FFFFFF33" || tap.GuardInset != 4 {
		t.Fatalf("tap options: %+v", *tap)
	}
	hold := Box().OnHold("hold", HoldDelay(300), HoldRepeat(100), HoldDragCancel(12), HoldHaptic("rigid")).Gestures.OnHold
	if hold.DelayMs != 300 || hold.RepeatMs != 100 || hold.DragCancelPt != 12 || hold.Haptic != "rigid" {
		t.Fatalf("hold options: %+v", *hold)
	}
	drag := Box().Draggable("p", DragPreview("P", "#FF0000"), DragMultiTouchRemove(), DragSwirl(9),
		DragBanners("Added", "Removed"), DragExcludeTarget("self"), DragSnapshotSource(),
		DragHoldDelay(220), DragHandle("grip"), DragExtractFrom("bg-img")).Gestures.Draggable
	want := DragSource{Payload: "p", PreviewLabel: "P", PreviewTintHex: "#FF0000", MultiTouchRemove: true,
		SwirlMultiply: true, SwirlMax: 9, DropBanner: "Added", RemoveBanner: "Removed", ExcludeTargetID: "self", SnapshotSource: true, HoldDelayMs: 220, HandleID: "grip", ExtractFromID: "bg-img"}
	if *drag != want {
		t.Fatalf("drag options: %+v", *drag)
	}
	drop := Box().DropTarget("drop", DropHighlight("#00FF00"), DropBanner("Dropped")).Gestures.DropTarget
	if drop.HighlightTintHex != "#00FF00" || drop.Banner != "Dropped" {
		t.Fatalf("drop options: %+v", *drop)
	}
	anim := Box().Animate("spring", 400, AnimDelay(50), AnimDamping(0.7), AnimRepeat(3), AnimAutoReverse()).Animation
	if !reflect.DeepEqual(*anim, ViewAnimation{Kind: "spring", DurationMs: 400, DelayMs: 50, Damping: 0.7, RepeatCount: 3, AutoReverse: true}) {
		t.Fatalf("animation options: %+v", *anim)
	}
	// Adding one gesture keeps the others.
	both := Box().OnTap("tap").OnHold("hold")
	if both.Gestures.OnTap == nil || both.Gestures.OnHold == nil {
		t.Fatal("OnHold dropped the existing tap gesture")
	}
	// WithMotion composes with builder gestures.
	moved := Box().OnTap("tap").WithMotion(ViewMotion{Axis: "press"})
	if moved.Gestures.OnTap == nil || moved.Gestures.Motion == nil {
		t.Fatal("WithMotion dropped the builder's tap gesture")
	}
}

func TestViewBuilderConditionalComposition(t *testing.T) {
	if got := When(false, Text("x")); got.Kind != "" {
		t.Fatalf("When(false) = %+v", got)
	}
	if got := When(true, Text("x")); got.Text != "x" {
		t.Fatalf("When(true) = %+v", got)
	}
	if got := If(true, Text("yes"), Text("no")); got.Text != "yes" {
		t.Fatalf("If(true) = %+v", got)
	}
	if got := If(false, Text("yes"), Text("no")); got.Text != "no" {
		t.Fatalf("If(false) = %+v", got)
	}
	if got := CompactViews(View{}, When(false, Text("a"))); got != nil {
		t.Fatalf("CompactViews of empties = %+v", got)
	}
	if got := CompactViews(Text("a"), View{}, Text("b")); len(got) != 2 || got[1].Text != "b" {
		t.Fatalf("CompactViews = %+v", got)
	}
	items := []string{"a", "skip", "c"}
	mapped := MapViews(items, func(i int, s string) View {
		return When(s != "skip", Text(strconv.Itoa(i)+s))
	})
	if len(mapped) != 2 || mapped[0].Text != "0a" || mapped[1].Text != "2c" {
		t.Fatalf("MapViews = %+v", mapped)
	}
	if got := MapViews([]int(nil), func(int, int) View { return Text("x") }); got != nil {
		t.Fatalf("MapViews(nil) = %+v", got)
	}

	hidden := View{}
	containers := map[string]View{
		"vstack":     VStackCompact(4, hidden, Text("a"), hidden),
		"hstack":     HStackCompact(4, hidden, Text("a")),
		"zstack":     ZStackCompact(Text("a"), hidden),
		"box":        BoxCompact(hidden, Text("a")),
		"grid":       GridCompact(2, 4, hidden, Text("a")),
		"adaptive":   AdaptiveGridCompact(80, 4, Text("a"), hidden),
		"scroll":     ScrollCompact("vertical", hidden, Text("a")),
		"sheet":      Sheet(true, "close", hidden, Text("a")),
		"center":     CenterModal(true, "close", Text("a"), hidden),
		"popover":    Popover(true, "close", hidden, Text("a")),
		"fullscreen": FullScreenOverlay(true, "close", Text("a"), hidden),
		"append":     Box().Append(hidden, Text("a"), hidden),
	}
	for name, v := range containers {
		if len(v.Children) != 1 || v.Children[0].Text != "a" {
			t.Errorf("%s children = %+v", name, v.Children)
		}
		if err := validateViewTree(v, builderActions(), nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if empty := VStackCompact(4, hidden, hidden); empty.Children != nil {
		t.Fatalf("all-empty stack children = %+v", empty.Children)
	}
	if err := validateViewTree(VStackCompact(4, hidden), builderActions(), nil); err != nil {
		t.Fatalf("empty compact stack: %v", err)
	}
	styles := map[string]string{"sheet": "sheet", "center": "center", "popover": "popover", "fullscreen": "fullscreen"}
	for name, style := range styles {
		if got := containers[name].OverlayStyle; got != style {
			t.Errorf("%s overlayStyle = %q", name, got)
		}
	}
}

type builderTask struct {
	ID    string
	Title string
	Done  bool
}

// builderScreen is a screen written only with the builder and tokens.
func builderScreen(tk DesignTokens, query string, volume float64, tasks []builderTask, sheetOpen bool) View {
	header := HStackCompact(tk.SpaceSM,
		tk.Title("Tasks"),
		Spacer(1),
		tk.Badge(strconv.Itoa(len(tasks))+" open", tk.Accent),
		IconButton(IconInfo, "About", "tap"),
	).AlignItems("center")

	rows := MapViews(tasks, func(i int, task builderTask) View {
		return tk.Card(
			HStackCompact(tk.SpaceSM,
				tk.Body(task.Title).Flex(1).Lines(2),
				When(task.Done, tk.Badge("Done", tk.Success)),
				Switch("Done", task.Done, "toggle").Param("id", task.ID),
			).AlignItems("center"),
		).Named("task-"+task.ID).
			OnHold("hold", HoldDelay(400), HoldParam("id", task.ID)).
			Draggable(task.ID, DragPreview(task.Title, tk.Accent)).
			Animate("spring", 300, AnimDamping(0.8))
	})

	return VStackCompact(tk.SpaceLG,
		header,
		tk.TextInput(query, "Search tasks", "search").OnChange("type").WithKeyboard("search").LimitLength(80),
		If(len(rows) == 0, tk.Muted("Nothing to do."), VStackCompact(tk.SpaceSM, rows...)),
		AdaptiveGridCompact(120, tk.SpaceSM,
			tk.Card(tk.Caption("Volume"), Slider(volume, 0, 1, "volume").Stepped(0.1).WithLabel("Volume")),
			tk.Card(tk.Caption("Range"), Picker([]ViewPickerOption{PickerOption("day", "Day"), PickerOption("week", "Week")}, "week", "range").WithLabel("Range")),
			tk.Card(ImageView("asset:hero.png").AspectRatio(1.5).ClipRounded(tk.RadiusMD).PlaceholderColor(tk.Surface).A11yLabel("Hero")),
		).ColGap(tk.SpaceMD),
		Box(tk.Caption("Drop here to delete")).
			Padding(tk.SpaceLG).
			Border(tk.Danger, 1, tk.RadiusLG).
			DropTarget("drop", DropHighlight(tk.Danger+"33"), DropBanner("Deleted")),
		tk.Divider(),
		HStackCompact(tk.SpaceSM,
			tk.SecondaryButton("Delete all", "delete").Flex(1),
			tk.PrimaryButton("Save", "save").Flex(1),
		),
		Box(Text("+").FontSize(tk.SizeHeadline).TextColor(tk.AccentInk)).
			Size(44, 44).Bg(tk.Accent).ClipCircle().
			OnTap("inc", TapFlash("#FFFFFF33"), TapGuard(2)).A11yLabel("Add task"),
		tk.Sheet(sheetOpen, "close",
			tk.Headline("Delete every task?"),
			tk.Body("This cannot be undone."),
			tk.DangerButton("Delete", "delete"),
			tk.SecondaryButton("Cancel", "close"),
		),
	).Padding(tk.SpaceLG).SafeArea().Named("root")
}

func builderSampleTasks() []builderTask {
	return []builderTask{{ID: "a", Title: "Write the report"}, {ID: "b", Title: "Water the plants", Done: true}}
}

func TestViewBuilderScreensRenderWithBothTokenSets(t *testing.T) {
	for name, tk := range map[string]DesignTokens{"dark": DarkTokens(), "light": LightTokens()} {
		t.Run(name, func(t *testing.T) {
			theme := tk.ScreenTheme(true)
			if err := validateScreenTheme(*theme); err != nil {
				t.Fatalf("theme: %v", err)
			}
			if theme.Appearance != name || !theme.FullBleed || theme.Background.SolidHex != tk.Canvas {
				t.Fatalf("theme = %+v", *theme)
			}
			for _, tasks := range [][]builderTask{builderSampleTasks(), nil} {
				root := builderScreen(tk, "rep", 0.5, tasks, true)
				var saved bool
				actions := builderActions()
				actions["save"] = func(context.Context, Request) (Result, error) { saved = true; return Result{}, nil }
				app, err := New("/tasks", Route{
					Path: "/tasks",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Tasks", View: &root, Theme: theme}, nil
					},
					Actions: actions,
				})
				if err != nil {
					t.Fatal(err)
				}
				screen, err := app.Render(t.Context(), "/tasks", nil)
				if err != nil {
					t.Fatalf("render: %v", err)
				}
				if screen.View == nil || screen.Theme == nil {
					t.Fatal("render dropped the view or theme")
				}
				if _, err := app.Dispatch(t.Context(), "/tasks", "save", nil); err != nil || !saved {
					t.Fatalf("dispatch save: saved=%v err=%v", saved, err)
				}
			}
		})
	}
}

func TestViewBuilderScreenDiffRoundTrips(t *testing.T) {
	tk := DarkTokens()
	prev := builderScreen(tk, "", 0.2, builderSampleTasks(), false)
	tasks := builderSampleTasks()
	tasks[0].Done = true
	tasks = append(tasks, builderTask{ID: "c", Title: "Call the bank"})
	next := builderScreen(tk, "ba", 0.6, tasks, true)

	patch, changed := DiffView(&prev, &next)
	if !changed || patch == nil {
		t.Fatalf("expected a patch, got changed=%v patch=%v", changed, patch)
	}
	applied, err := ApplyViewPatch(&prev, patch)
	if err != nil {
		t.Fatalf("ApplyViewPatch: %v", err)
	}
	if !reflect.DeepEqual(*applied, next) {
		t.Fatalf("patched tree differs:\ngot:  %+v\nwant: %+v", *applied, next)
	}
	if again, changed := DiffView(&next, applied); changed || again != nil {
		t.Fatalf("patched tree still differs: %+v", again)
	}
	if err := validateViewTree(*applied, builderActions(), nil); err != nil {
		t.Fatalf("patched tree invalid: %v", err)
	}
}

func TestViewBuilderLeafConstructorsValidate(t *testing.T) {
	root := VStack(8,
		Text("Hello"),
		Button("Save", "save").WithIcon(IconCompose),
		Button("Details", "").Navigate("/tasks"),
		IconButton(IconShare, "Share", "tap"),
		Badge("New"),
		Switch("Wi-Fi", true, "toggle"),
		Divider(""),
		ImageView("asset:logo.png").Size(40, 40),
		TextInput("", "search").WithPlaceholder("Email").WithLabel("Email").WithKeyboard("email").AsSecure(),
		TextInput("line one", "save").AsMultiline().LimitLength(200),
		Slider(5, 0, 10, "volume").Stepped(1).WithLabel("Level"),
		Picker([]ViewPickerOption{PickerOption("a", "A"), PickerOption("b", "B")}, "a", "range").AsMenu(),
		GridCompact(3, 8, Text("1"), Text("2"), Text("3")),
		ImageView("asset:cover.png").ContentFit("cover").Tint("#FFFFFF"),
		CenterModal(true, "close", Text("Dialog")).Backdrop("#00000080"),
		Popover(false, "", Text("Tip")).DismissWith("close"),
	)
	if root.Children[7].ContentMode != "contain" {
		t.Fatalf("ImageView content mode = %q", root.Children[7].ContentMode)
	}
	if root.Children[2].Destination != "/tasks" {
		t.Fatal("Navigate did not set the destination")
	}
	app, err := New("/home",
		Route{
			Path: "/home",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Home", View: &root}, nil
			},
			Actions: builderActions(),
		},
		Route{Path: "/tasks", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Tasks"}, nil }},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Render(t.Context(), "/home", nil); err != nil {
		t.Fatalf("render: %v", err)
	}
}

func TestViewBuilderValidationStillCatchesMistakes(t *testing.T) {
	tests := map[string]View{
		"icon button without label": IconButton(IconInfo, "", "tap"),
		"undeclared tap":            Box().OnTap("missing"),
		"bad hex":                   Box().Bg("red"),
		"bad clip opacity":          Box().Opacity(2),
		"action and destination":    Button("Go", "save").Navigate("/tasks"),
	}
	for name, v := range tests {
		if err := validateViewTree(v, builderActions(), nil); err == nil {
			t.Errorf("%s: validation passed", name)
		}
	}
}

func relativeLuminance(hex string) float64 {
	channel := func(s string) float64 {
		n, _ := strconv.ParseUint(s, 16, 8)
		c := float64(n) / 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(hex[1:3]) + 0.7152*channel(hex[3:5]) + 0.0722*channel(hex[5:7])
}

func contrastRatio(a, b string) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestDesignTokensMeetContrast(t *testing.T) {
	for name, tk := range map[string]DesignTokens{"dark": DarkTokens(), "light": LightTokens()} {
		for _, bg := range []string{tk.Canvas, tk.Surface, tk.SurfaceElevated} {
			for _, fg := range []string{tk.TextPrimary, tk.TextSecondary, tk.TextMuted, tk.Success, tk.Warning, tk.Danger, tk.Accent} {
				if r := contrastRatio(fg, bg); r < 4.5 {
					t.Errorf("%s: %s on %s contrast %.2f < 4.5", name, fg, bg, r)
				}
			}
		}
		for _, fill := range []string{tk.Accent, tk.Danger} {
			if r := contrastRatio(tk.AccentInk, fill); r < 4.5 {
				t.Errorf("%s: ink on %s contrast %.2f < 4.5", name, fill, r)
			}
		}
		if r := contrastRatio(tk.Border, tk.Canvas); r < 1.2 {
			t.Errorf("%s: border barely visible on canvas (%.2f)", name, r)
		}
		for _, hex := range []string{tk.Canvas, tk.Surface, tk.SurfaceElevated, tk.Border, tk.TextPrimary,
			tk.TextSecondary, tk.TextMuted, tk.Accent, tk.AccentInk, tk.Success, tk.Warning, tk.Danger} {
			if !validHexColor(hex) || len(hex) != 7 {
				t.Errorf("%s: token %q is not #RRGGBB", name, hex)
			}
		}
	}
}

func TestViewBuilderLocalStateAndSequence(t *testing.T) {
	cycle := []string{"a", "b"}
	onCompleteVals := map[string]string{"source": "seq"}
	stepOpacity := 0.85
	stepMutation := LocalMutation{Key: "mode", Op: "cycle", Cycle: cycle}
	steps := []ViewAnimationStep{
		{Kind: "ease-out", DurationMs: 120, Scale: 1.08, Opacity: &stepOpacity, OnComplete: &stepMutation},
		{Kind: "spring", DurationMs: 160, Scale: 1.0},
	}

	tapMut := LocalMutation{Key: "open", Op: "toggle"}
	holdMut := LocalMutation{Key: "count", Op: "decrement", Number: 1}
	dismissMut := LocalMutation{Key: "open", Op: "set", Bool: false}
	seqDoneMut := LocalMutation{Key: "mode", Op: "cycle", Cycle: cycle}
	activeCond := LocalCondition{Key: "open", Op: "eq", Bool: true}
	activeStyle := ViewStyle{Background: Solid("#2563EB")}

	base := VStack(8,
		Text("Idle").WithID("counter-label").WithBindings(ViewBindings{
			TextTemplate: "Count: {{count}}",
			ActiveWhen:   &activeCond,
			ActiveStyle:  &activeStyle,
		}),
		Button("Increment", "").WithID("inc-btn").WithLocalMutation(LocalMutation{
			Key:    "count",
			Op:     "increment",
			Number: 1,
		}),
		Box(Text("Tap")).WithID("tap-box").
			OnTap("", TapLocal(tapMut)).
			OnHold("", HoldDelay(300), HoldLocal(holdMut)),
		CenterModal(false, "", Text("Modal")).WithID("local-modal").
			WithBindings(ViewBindings{OpenKey: "open"}).
			WithDismissLocalMutation(dismissMut),
		Box(Text("Pulse")).WithID("seq-box").AnimateSequence(
			steps,
			AnimTriggerKey("count"),
			AnimOnComplete(seqDoneMut),
			AnimOnCompleteAction("save", onCompleteVals),
		),
	).WithLocalState("count", LocalNumber(0)).
		WithLocalState("open", LocalBool(false)).
		WithLocalState("mode", LocalString("a"))

	// Mutate every caller-owned input to verify copy-on-write isolation.
	cycle[0] = "mutated"
	onCompleteVals["source"] = "mutated"
	stepOpacity = 0.1
	stepMutation.Key = "mutated"
	steps[0].Scale = 2.5
	activeCond.Key = "mutated"
	activeStyle.Background = Solid("#000000")

	if err := validateViewTree(base, builderActions(), nil); err != nil {
		t.Fatalf("builder local-state + sequence tree invalid: %v", err)
	}

	// Assert every field set by each helper so no-op mutants fail loudly.
	label := base.Children[0]
	if label.Bindings == nil || label.Bindings.ActiveWhen == nil || label.Bindings.ActiveWhen.Key != "open" {
		t.Fatalf("WithBindings lost or shared ActiveWhen: %+v", label.Bindings)
	}
	if label.Bindings.ActiveStyle == nil || label.Bindings.ActiveStyle.Background.SolidHex != "#2563EB" {
		t.Fatalf("WithBindings lost or shared ActiveStyle: %+v", label.Bindings)
	}

	tapBox := base.Children[2]
	if tapBox.Gestures == nil || tapBox.Gestures.OnTap == nil || !reflect.DeepEqual(tapBox.Gestures.OnTap.LocalMutation, &tapMut) {
		t.Fatalf("TapLocal = %+v, want %+v", tapBox.Gestures, tapMut)
	}
	if tapBox.Gestures.OnHold == nil || !reflect.DeepEqual(tapBox.Gestures.OnHold.LocalMutation, &holdMut) {
		t.Fatalf("HoldLocal = %+v, want %+v", tapBox.Gestures, holdMut)
	}

	modal := base.Children[3]
	if !reflect.DeepEqual(modal.DismissLocalMutation, &dismissMut) {
		t.Fatalf("WithDismissLocalMutation = %+v, want %+v", modal.DismissLocalMutation, dismissMut)
	}

	seqBox := base.Children[4]
	anim := seqBox.Animation
	if anim == nil || anim.Kind != "sequence" {
		t.Fatalf("AnimateSequence animation = %+v, want Kind=sequence", anim)
	}
	if len(anim.Sequence) != 2 || anim.Sequence[0].Scale != 1.08 {
		t.Fatalf("AnimateSequence steps = %+v, want cloned scale 1.08", anim.Sequence)
	}
	if anim.Sequence[0].Opacity == nil || *anim.Sequence[0].Opacity != 0.85 {
		t.Fatalf("AnimateSequence step opacity shared caller pointer: %+v", anim.Sequence[0].Opacity)
	}
	if anim.Sequence[0].OnComplete == nil || anim.Sequence[0].OnComplete.Key != "mode" || anim.Sequence[0].OnComplete.Cycle[0] != "a" {
		t.Fatalf("AnimateSequence step OnComplete shared caller input: %+v", anim.Sequence[0].OnComplete)
	}
	if anim.TriggerKey != "count" {
		t.Fatalf("AnimTriggerKey = %q, want %q", anim.TriggerKey, "count")
	}
	if anim.OnComplete == nil || anim.OnComplete.Key != "mode" || anim.OnComplete.Op != "cycle" || len(anim.OnComplete.Cycle) != 2 || anim.OnComplete.Cycle[0] != "a" {
		t.Fatalf("AnimOnComplete = %+v, want cloned cycle [a b]", anim.OnComplete)
	}
	if anim.OnCompleteAction != "save" || anim.OnCompleteValues["source"] != "seq" {
		t.Fatalf("AnimOnCompleteAction = %q %v, want save map[source:seq]", anim.OnCompleteAction, anim.OnCompleteValues)
	}
}

func TestAnimateSequenceIsolatesCustomOption(t *testing.T) {
	opacity := 0.85
	cycle := []string{"a", "b"}
	steps := []ViewAnimationStep{{
		Kind: "ease-out", DurationMs: 120, Scale: 1.08, Opacity: &opacity,
		OnComplete: &LocalMutation{Key: "mode", Op: "cycle", Cycle: cycle},
	}}
	values := map[string]string{"source": "option"}
	var configured *ViewAnimation
	view := Box(Text("Pulse")).AnimateSequence(steps, func(animation *ViewAnimation) {
		configured = animation
		animation.Sequence[0].Scale = 1.25
		*animation.Sequence[0].Opacity = 0.5
		animation.Sequence[0].OnComplete.Cycle[0] = "c"
		animation.OnCompleteValues = values
	})
	if steps[0].Scale != 1.08 || opacity != 0.85 || cycle[0] != "a" {
		t.Fatalf("custom option changed caller steps: scale=%v opacity=%v cycle=%v", steps[0].Scale, opacity, cycle)
	}

	configured.Sequence[0].Scale = 2
	*configured.Sequence[0].Opacity = 1
	configured.Sequence[0].OnComplete.Cycle[0] = "d"
	values["source"] = "changed"
	got := view.Animation.Sequence[0]
	if got.Scale != 1.25 || *got.Opacity != 0.5 || got.OnComplete.Cycle[0] != "c" {
		t.Fatalf("sequence changed after the option returned: scale=%v opacity=%v cycle=%v", got.Scale, *got.Opacity, got.OnComplete.Cycle)
	}
	if got := view.Animation.OnCompleteValues["source"]; got != "option" {
		t.Fatalf("completion value = %q, want option", got)
	}
}
