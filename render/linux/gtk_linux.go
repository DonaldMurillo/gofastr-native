package linux

import (
	"fmt"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"
)

// GTK 4 through purego. Pointers to GTK objects are uintptr: they point
// into C memory the Go collector does not manage. String arguments are Go
// strings, which purego passes as temporary C strings; GTK copies every
// one it keeps. A nullable string is a *byte from cString.

// gtkLibrary is the GTK 4 shared library's soname. GLib, GObject and GIO
// are its dependencies, so their symbols resolve through the same handle.
const gtkLibrary = "libgtk-4.so.1"

// minimumMinor is the oldest GTK 4 minor version the window needs:
// gtk_list_view_scroll_to arrived in 4.12, GtkAlertDialog in 4.10.
const minimumMinor = 12

// GTK and GLib constants.
const (
	orientationHorizontal = 0
	orientationVertical   = 1
	alignStart            = 1
	alignCenter           = 3
	policyNever           = 2
	policyAutomatic       = 1
	ellipsizeEnd          = 3
	phaseCapture          = 1
	accessibleLabel       = 4 // GTK_ACCESSIBLE_PROPERTY_LABEL
	listScrollFocus       = 1 // GTK_LIST_SCROLL_FOCUS
	sourceRemove          = 0 // G_SOURCE_REMOVE
)

var (
	gtkGetMinorVersion func() uint32
	gtkGetMajorVersion func() uint32

	gApplicationIDIsValid func(id string) bool
	gtkApplicationNew     func(id *byte, flags uint32) uintptr
	gApplicationRun       func(app uintptr, argc int32, argv uintptr) int32
	gSignalConnectData    func(instance uintptr, signal string, handler, data, destroy uintptr, flags uint32) uint64
	gObjectUnref          func(object uintptr)
	gObjectRefSink        func(object uintptr) uintptr
	gIdleAdd              func(function, data uintptr) uint32
	gTimeoutAdd           func(interval uint32, function, data uintptr) uint32
	gSourceRemove         func(id uint32) bool
	gErrorFree            func(err uintptr)

	gSimpleActionNew        func(name string, parameterType uintptr) uintptr
	gSimpleActionSetEnabled func(action uintptr, enabled bool)
	gActionMapAddAction     func(actionMap, action uintptr)
	gVariantTypeNew         func(typeString string) uintptr
	gVariantTypeFree        func(variantType uintptr)
	gVariantNewString       func(value string) uintptr
	gVariantGetString       func(variant, length uintptr) string
	gMenuNew                func() uintptr
	gMenuItemNew            func(label string, detailedAction *byte) uintptr
	gMenuItemSetActionValue func(item uintptr, action string, target uintptr)
	gMenuAppendItem         func(menu, item uintptr)

	gtkApplicationWindowNew func(app uintptr) uintptr
	gtkWindowSetTitle       func(window uintptr, title string)
	gtkWindowSetDefaultSize func(window uintptr, width, height int32)
	gtkWindowSetTitlebar    func(window, titlebar uintptr)
	gtkWindowSetChild       func(window, child uintptr)
	gtkWindowPresent        func(window uintptr)
	gtkWindowDestroy        func(window uintptr)
	gtkWindowGetFocus       func(window uintptr) uintptr
	gtkWindowSetFocus       func(window, focus uintptr)

	gtkHeaderBarNew       func() uintptr
	gtkHeaderBarPackStart func(bar, child uintptr)
	gtkHeaderBarPackEnd   func(bar, child uintptr)

	gtkButtonNewFromIconName          func(icon string) uintptr
	gtkButtonNewWithLabel             func(label string) uintptr
	gtkActionableSetActionName        func(actionable uintptr, name string)
	gtkActionableSetActionTargetValue func(actionable, target uintptr)
	gtkMenuButtonNew                  func() uintptr
	gtkMenuButtonSetIconName          func(button uintptr, icon string)
	gtkMenuButtonSetMenuModel         func(button, model uintptr)
	gtkSpinnerNew                     func() uintptr
	gtkSpinnerSetSpinning             func(spinner uintptr, spinning bool)

	gtkBoxNew                  func(orientation int32, spacing int32) uintptr
	gtkBoxAppend               func(box, child uintptr)
	gtkBoxRemove               func(box, child uintptr)
	gtkSeparatorNew            func(orientation int32) uintptr
	gtkLabelNew                func(text string) uintptr
	gtkLabelSetText            func(label uintptr, text string)
	gtkLabelSetWrap            func(label uintptr, wrap bool)
	gtkLabelSetXalign          func(label uintptr, xalign float32)
	gtkLabelSetSelectable      func(label uintptr, selectable bool)
	gtkLabelSetEllipsize       func(label uintptr, mode int32)
	gtkScrolledWindowNew       func() uintptr
	gtkScrolledWindowSetChild  func(window, child uintptr)
	gtkScrolledWindowSetPolicy func(window uintptr, horizontal, vertical int32)

	gtkWidgetSetVisible         func(widget uintptr, visible bool)
	gtkWidgetSetSensitive       func(widget uintptr, sensitive bool)
	gtkWidgetSetHexpand         func(widget uintptr, expand bool)
	gtkWidgetSetVexpand         func(widget uintptr, expand bool)
	gtkWidgetSetHalign          func(widget uintptr, align int32)
	gtkWidgetSetValign          func(widget uintptr, align int32)
	gtkWidgetSetMarginTop       func(widget uintptr, margin int32)
	gtkWidgetSetMarginBottom    func(widget uintptr, margin int32)
	gtkWidgetSetMarginStart     func(widget uintptr, margin int32)
	gtkWidgetSetMarginEnd       func(widget uintptr, margin int32)
	gtkWidgetSetSizeRequest     func(widget uintptr, width, height int32)
	gtkWidgetSetTooltipText     func(widget uintptr, text string)
	gtkWidgetAddCSSClass        func(widget uintptr, class string)
	gtkWidgetGrabFocus          func(widget uintptr) bool
	gtkWidgetGetFirstChild      func(widget uintptr) uintptr
	gtkWidgetGetNextSibling     func(widget uintptr) uintptr
	gtkWidgetIsAncestor         func(widget, ancestor uintptr) bool
	gtkWidgetAddController      func(widget, controller uintptr)
	gtkAccessibleUpdateProperty func(accessible uintptr, property int32, value string, end int32)

	gtkStackNew                 func() uintptr
	gtkStackAddTitled           func(stack, child uintptr, name, title string) uintptr
	gtkStackRemove              func(stack, child uintptr)
	gtkStackSetVisibleChildName func(stack uintptr, name string)
	gtkStackGetVisibleChildName func(stack uintptr) string
	gtkStackSidebarNew          func() uintptr
	gtkStackSidebarSetStack     func(sidebar, stack uintptr)

	gtkStringListNew                  func(strings uintptr) uintptr
	gtkStringListAppend               func(list uintptr, value string)
	gtkNoSelectionNew                 func(model uintptr) uintptr
	gtkSignalListItemFactoryNew       func() uintptr
	gtkListViewNew                    func(model, factory uintptr) uintptr
	gtkListViewSetSingleClickActivate func(view uintptr, single bool)
	gtkListViewScrollTo               func(view uintptr, position uint32, flags uint32, scroll uintptr)
	gtkListItemGetPosition            func(item uintptr) uint32
	gtkListItemGetChild               func(item uintptr) uintptr
	gtkListItemSetChild               func(item, child uintptr)
	gtkListItemSetActivatable         func(item uintptr, activatable bool)

	gtkShortcutControllerNew              func() uintptr
	gtkShortcutControllerAddShortcut      func(controller, shortcut uintptr)
	gtkShortcutTriggerParseString         func(trigger string) uintptr
	gtkNamedActionNew                     func(name string) uintptr
	gtkShortcutNew                        func(trigger, action uintptr) uintptr
	gtkEventControllerSetPropagationPhase func(controller uintptr, phase int32)

	gtkAlertDialogNew              func(format string) uintptr
	gtkAlertDialogSetDetail        func(dialog uintptr, detail string)
	gtkAlertDialogSetButtons       func(dialog uintptr, labels uintptr)
	gtkAlertDialogSetCancelButton  func(dialog uintptr, button int32)
	gtkAlertDialogSetDefaultButton func(dialog uintptr, button int32)
	gtkAlertDialogChoose           func(dialog, parent, cancellable, callback, data uintptr)
	gtkAlertDialogChooseFinish     func(dialog, result, err uintptr) int32
)

// loadGTK opens GTK 4 and binds every function the window calls. It
// reports a missing library or symbol instead of panicking.
func loadGTK() error {
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return fmt.Errorf("GTK 4 is needed (%s, from a package such as libgtk-4-1 or gtk4): %w", gtkLibrary, err)
	}
	symbols := []struct {
		fn   any
		name string
	}{
		{&gtkGetMinorVersion, "gtk_get_minor_version"},
		{&gtkGetMajorVersion, "gtk_get_major_version"},
		{&gApplicationIDIsValid, "g_application_id_is_valid"},
		{&gtkApplicationNew, "gtk_application_new"},
		{&gApplicationRun, "g_application_run"},
		{&gSignalConnectData, "g_signal_connect_data"},
		{&gObjectUnref, "g_object_unref"},
		{&gObjectRefSink, "g_object_ref_sink"},
		{&gIdleAdd, "g_idle_add"},
		{&gTimeoutAdd, "g_timeout_add"},
		{&gSourceRemove, "g_source_remove"},
		{&gErrorFree, "g_error_free"},
		{&gSimpleActionNew, "g_simple_action_new"},
		{&gSimpleActionSetEnabled, "g_simple_action_set_enabled"},
		{&gActionMapAddAction, "g_action_map_add_action"},
		{&gVariantTypeNew, "g_variant_type_new"},
		{&gVariantTypeFree, "g_variant_type_free"},
		{&gVariantNewString, "g_variant_new_string"},
		{&gVariantGetString, "g_variant_get_string"},
		{&gMenuNew, "g_menu_new"},
		{&gMenuItemNew, "g_menu_item_new"},
		{&gMenuItemSetActionValue, "g_menu_item_set_action_and_target_value"},
		{&gMenuAppendItem, "g_menu_append_item"},
		{&gtkApplicationWindowNew, "gtk_application_window_new"},
		{&gtkWindowSetTitle, "gtk_window_set_title"},
		{&gtkWindowSetDefaultSize, "gtk_window_set_default_size"},
		{&gtkWindowSetTitlebar, "gtk_window_set_titlebar"},
		{&gtkWindowSetChild, "gtk_window_set_child"},
		{&gtkWindowPresent, "gtk_window_present"},
		{&gtkWindowDestroy, "gtk_window_destroy"},
		{&gtkWindowGetFocus, "gtk_window_get_focus"},
		{&gtkWindowSetFocus, "gtk_window_set_focus"},
		{&gtkHeaderBarNew, "gtk_header_bar_new"},
		{&gtkHeaderBarPackStart, "gtk_header_bar_pack_start"},
		{&gtkHeaderBarPackEnd, "gtk_header_bar_pack_end"},
		{&gtkButtonNewFromIconName, "gtk_button_new_from_icon_name"},
		{&gtkButtonNewWithLabel, "gtk_button_new_with_label"},
		{&gtkActionableSetActionName, "gtk_actionable_set_action_name"},
		{&gtkActionableSetActionTargetValue, "gtk_actionable_set_action_target_value"},
		{&gtkMenuButtonNew, "gtk_menu_button_new"},
		{&gtkMenuButtonSetIconName, "gtk_menu_button_set_icon_name"},
		{&gtkMenuButtonSetMenuModel, "gtk_menu_button_set_menu_model"},
		{&gtkSpinnerNew, "gtk_spinner_new"},
		{&gtkSpinnerSetSpinning, "gtk_spinner_set_spinning"},
		{&gtkBoxNew, "gtk_box_new"},
		{&gtkBoxAppend, "gtk_box_append"},
		{&gtkBoxRemove, "gtk_box_remove"},
		{&gtkSeparatorNew, "gtk_separator_new"},
		{&gtkLabelNew, "gtk_label_new"},
		{&gtkLabelSetText, "gtk_label_set_text"},
		{&gtkLabelSetWrap, "gtk_label_set_wrap"},
		{&gtkLabelSetXalign, "gtk_label_set_xalign"},
		{&gtkLabelSetSelectable, "gtk_label_set_selectable"},
		{&gtkLabelSetEllipsize, "gtk_label_set_ellipsize"},
		{&gtkScrolledWindowNew, "gtk_scrolled_window_new"},
		{&gtkScrolledWindowSetChild, "gtk_scrolled_window_set_child"},
		{&gtkScrolledWindowSetPolicy, "gtk_scrolled_window_set_policy"},
		{&gtkWidgetSetVisible, "gtk_widget_set_visible"},
		{&gtkWidgetSetSensitive, "gtk_widget_set_sensitive"},
		{&gtkWidgetSetHexpand, "gtk_widget_set_hexpand"},
		{&gtkWidgetSetVexpand, "gtk_widget_set_vexpand"},
		{&gtkWidgetSetHalign, "gtk_widget_set_halign"},
		{&gtkWidgetSetValign, "gtk_widget_set_valign"},
		{&gtkWidgetSetMarginTop, "gtk_widget_set_margin_top"},
		{&gtkWidgetSetMarginBottom, "gtk_widget_set_margin_bottom"},
		{&gtkWidgetSetMarginStart, "gtk_widget_set_margin_start"},
		{&gtkWidgetSetMarginEnd, "gtk_widget_set_margin_end"},
		{&gtkWidgetSetSizeRequest, "gtk_widget_set_size_request"},
		{&gtkWidgetSetTooltipText, "gtk_widget_set_tooltip_text"},
		{&gtkWidgetAddCSSClass, "gtk_widget_add_css_class"},
		{&gtkWidgetGrabFocus, "gtk_widget_grab_focus"},
		{&gtkWidgetGetFirstChild, "gtk_widget_get_first_child"},
		{&gtkWidgetGetNextSibling, "gtk_widget_get_next_sibling"},
		{&gtkWidgetIsAncestor, "gtk_widget_is_ancestor"},
		{&gtkWidgetAddController, "gtk_widget_add_controller"},
		{&gtkAccessibleUpdateProperty, "gtk_accessible_update_property"},
		{&gtkStackNew, "gtk_stack_new"},
		{&gtkStackAddTitled, "gtk_stack_add_titled"},
		{&gtkStackRemove, "gtk_stack_remove"},
		{&gtkStackSetVisibleChildName, "gtk_stack_set_visible_child_name"},
		{&gtkStackGetVisibleChildName, "gtk_stack_get_visible_child_name"},
		{&gtkStackSidebarNew, "gtk_stack_sidebar_new"},
		{&gtkStackSidebarSetStack, "gtk_stack_sidebar_set_stack"},
		{&gtkStringListNew, "gtk_string_list_new"},
		{&gtkStringListAppend, "gtk_string_list_append"},
		{&gtkNoSelectionNew, "gtk_no_selection_new"},
		{&gtkSignalListItemFactoryNew, "gtk_signal_list_item_factory_new"},
		{&gtkListViewNew, "gtk_list_view_new"},
		{&gtkListViewSetSingleClickActivate, "gtk_list_view_set_single_click_activate"},
		{&gtkListViewScrollTo, "gtk_list_view_scroll_to"},
		{&gtkListItemGetPosition, "gtk_list_item_get_position"},
		{&gtkListItemGetChild, "gtk_list_item_get_child"},
		{&gtkListItemSetChild, "gtk_list_item_set_child"},
		{&gtkListItemSetActivatable, "gtk_list_item_set_activatable"},
		{&gtkShortcutControllerNew, "gtk_shortcut_controller_new"},
		{&gtkShortcutControllerAddShortcut, "gtk_shortcut_controller_add_shortcut"},
		{&gtkShortcutTriggerParseString, "gtk_shortcut_trigger_parse_string"},
		{&gtkNamedActionNew, "gtk_named_action_new"},
		{&gtkShortcutNew, "gtk_shortcut_new"},
		{&gtkEventControllerSetPropagationPhase, "gtk_event_controller_set_propagation_phase"},
		{&gtkAlertDialogNew, "gtk_alert_dialog_new"},
		{&gtkAlertDialogSetDetail, "gtk_alert_dialog_set_detail"},
		{&gtkAlertDialogSetButtons, "gtk_alert_dialog_set_buttons"},
		{&gtkAlertDialogSetCancelButton, "gtk_alert_dialog_set_cancel_button"},
		{&gtkAlertDialogSetDefaultButton, "gtk_alert_dialog_set_default_button"},
		{&gtkAlertDialogChoose, "gtk_alert_dialog_choose"},
		{&gtkAlertDialogChooseFinish, "gtk_alert_dialog_choose_finish"},
	}
	// Check the version before binding the newer functions, so an old
	// GTK gets a clear message rather than a missing symbol.
	for _, symbol := range symbols[:2] {
		if err := bind(lib, symbol.fn, symbol.name); err != nil {
			return err
		}
	}
	if major, minor := gtkGetMajorVersion(), gtkGetMinorVersion(); major != 4 || minor < minimumMinor {
		return fmt.Errorf("GTK 4.%d or newer is needed; this system has %d.%d", minimumMinor, major, minor)
	}
	for _, symbol := range symbols[2:] {
		if err := bind(lib, symbol.fn, symbol.name); err != nil {
			return err
		}
	}
	return nil
}

func bind(lib uintptr, fn any, name string) error {
	address, err := purego.Dlsym(lib, name)
	if err != nil {
		return fmt.Errorf("GTK 4 lacks %s: %w", name, err)
	}
	purego.RegisterFunc(fn, address)
	return nil
}

// cString returns s as a NUL-terminated C string in Go memory, for an
// argument GTK reads during the call, or nil for "".
func cString(s string) *byte {
	if s == "" {
		return nil
	}
	b := append([]byte(s), 0)
	return &b[0]
}

// cStrings is a NULL-terminated array of C strings for an argument GTK
// copies during the call. Keep the returned slices alive until then.
func cStrings(values []string) (array []*byte, first uintptr) {
	array = make([]*byte, 0, len(values)+1)
	for _, value := range values {
		b := append([]byte(value), 0)
		array = append(array, &b[0])
	}
	array = append(array, nil)
	return array, uintptr(unsafe.Pointer(&array[0]))
}

// alertText escapes s for gtk_alert_dialog_new, whose message is a printf
// format.
func alertText(s string) string { return strings.ReplaceAll(s, "%", "%%") }

// connect connects handler to signal on instance with data.
func connect(instance uintptr, signal string, handler, data uintptr) {
	gSignalConnectData(instance, signal, handler, data, 0, 0)
}
