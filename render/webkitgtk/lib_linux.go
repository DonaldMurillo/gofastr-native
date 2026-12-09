package webkitgtk

import (
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
)

// GTK 4, GLib, WebKitGTK 6.0, JavaScriptCore and libsoup 3 through
// purego. Pointers to their objects are uintptr: they point into C memory
// the Go collector does not manage. String arguments are Go strings,
// which purego passes as temporary C strings; the libraries copy every one
// they keep. A nullable string is a *byte from cString.

// gtkLibrary is GTK 4's soname. GLib, GObject and GIO are its
// dependencies, so their symbols resolve through the same handle; JSC and
// libsoup resolve through WebKitGTK's.
const gtkLibrary = "libgtk-4.so.1"

// minimumGTKMinor is the oldest GTK 4 minor version the window needs:
// GtkUriLauncher and GtkAlertDialog arrived in 4.10.
const minimumGTKMinor = 10

// GLib, GTK and WebKit constants.
const (
	gTypeBoolean            = 5 << 2 // G_TYPE_BOOLEAN
	phaseCapture            = 1      // GTK_PHASE_CAPTURE
	orientationHorizontal   = 0
	accessibleLabel         = 4 // GTK_ACCESSIBLE_PROPERTY_LABEL
	soupHeadersResponse     = 1 // SOUP_MESSAGE_HEADERS_RESPONSE
	policyNavigationAction  = 0 // WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION
	policyNewWindowAction   = 1 // WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION
	navigationLinkClicked   = 0 // WEBKIT_NAVIGATION_TYPE_LINK_CLICKED
	busSession              = 2 // G_BUS_TYPE_SESSION
	dbusCallFlagsNone       = 0
	dbusSignalFlagsNone     = 0
	portalTimeoutMillis     = 1000
	sourceRemove            = 0 // G_SOURCE_REMOVE
	webProcessCrashed       = 0 // WEBKIT_WEB_PROCESS_CRASHED
	loadFinished            = 3 // WEBKIT_LOAD_FINISHED
	injectTopFrame          = 1 // WEBKIT_USER_CONTENT_INJECT_TOP_FRAME
	injectAtDocumentStart   = 0 // WEBKIT_USER_SCRIPT_INJECT_AT_DOCUMENT_START
	webProcessExceededLimit = 1 // WEBKIT_WEB_PROCESS_EXCEEDED_MEMORY_LIMIT
)

var (
	gtkGetMajorVersion func() uint32
	gtkGetMinorVersion func() uint32

	// GLib, GObject and GIO.
	gApplicationIDIsValid      func(id string) bool
	gtkApplicationNew          func(id *byte, flags uint32) uintptr
	gApplicationRun            func(app uintptr, argc int32, argv uintptr) int32
	gApplicationHold           func(app uintptr)
	gApplicationRelease        func(app uintptr)
	gSignalConnectData         func(instance uintptr, signal string, handler, data, destroy uintptr, flags uint32) uint64
	gObjectRef                 func(object uintptr) uintptr
	gObjectUnref               func(object uintptr)
	gObjectNewWithProperties   func(gtype uintptr, n uint32, names uintptr, values *gValue) uintptr
	gObjectSetProperty         func(object uintptr, name string, value *gValue)
	gValueInit                 func(value *gValue, gtype uintptr) *gValue
	gValueSetObject            func(value *gValue, object uintptr)
	gValueSetBoolean           func(value *gValue, b bool)
	gValueUnset                func(value *gValue)
	gIdleAdd                   func(function, data uintptr) uint32
	gFree                      func(memory unsafe.Pointer)
	gErrorFree                 func(err uintptr)
	gBytesNew                  func(data unsafe.Pointer, size uintptr) uintptr
	gBytesUnref                func(bytes uintptr)
	gMemoryInputStreamFromData func(bytes uintptr) uintptr
	gUnixInputStreamNew        func(fd int32, closeFD bool) uintptr
	gInputStreamRead           func(stream uintptr, buffer unsafe.Pointer, count uintptr, cancellable, err uintptr) int
	gSimpleActionNew           func(name string, parameterType uintptr) uintptr
	gSimpleActionSetEnabled    func(action uintptr, enabled bool)
	gActionMapAddAction        func(actionMap, action uintptr)
	gBusGetSync                func(busType int32, cancellable, err uintptr) uintptr
	gDBusConnectionCallSync    func(conn uintptr, name, path, iface, method string, params, replyType uintptr, flags uint32, timeout int32, cancellable, err uintptr) uintptr
	gDBusConnectionSubscribe   func(conn uintptr, sender, iface, member, path, arg0 *byte, flags uint32, callback, data, free uintptr) uint32
	gVariantNewString          func(s string) uintptr
	gVariantNewTuple           func(children unsafe.Pointer, n uintptr) uintptr
	gVariantGetChildValue      func(v uintptr, index uintptr) uintptr
	gVariantGetVariant         func(v uintptr) uintptr
	gVariantGetTypeString      func(v uintptr) string
	gVariantGetUint32          func(v uintptr) uint32
	gVariantGetString          func(v, length uintptr) string
	gVariantUnref              func(v uintptr)

	// GTK.
	gtkSettingsGetDefault                 func() uintptr
	gtkApplicationWindowNew               func(app uintptr) uintptr
	gtkWindowSetTitle                     func(window uintptr, title string)
	gtkWindowSetDefaultSize               func(window uintptr, width, height int32)
	gtkWindowGetDefaultSize               func(window uintptr, width, height *int32)
	gtkWindowSetTitlebar                  func(window, titlebar uintptr)
	gtkWindowSetChild                     func(window, child uintptr)
	gtkWindowPresent                      func(window uintptr)
	gtkWindowDestroy                      func(window uintptr)
	gtkWindowClose                        func(window uintptr)
	gtkWindowMaximize                     func(window uintptr)
	gtkWindowIsMaximized                  func(window uintptr) bool
	gtkWindowFullscreen                   func(window uintptr)
	gtkWindowUnfullscreen                 func(window uintptr)
	gtkWindowIsFullscreen                 func(window uintptr) bool
	gtkHeaderBarNew                       func() uintptr
	gtkHeaderBarPackStart                 func(bar, child uintptr)
	gtkBoxNew                             func(orientation int32, spacing int32) uintptr
	gtkBoxAppend                          func(box, child uintptr)
	gtkButtonNewFromIconName              func(icon string) uintptr
	gtkActionableSetActionName            func(actionable uintptr, name string)
	gtkWidgetAddCSSClass                  func(widget uintptr, class string)
	gtkWidgetSetTooltipText               func(widget uintptr, text string)
	gtkWidgetSetSizeRequest               func(widget uintptr, width, height int32)
	gtkWidgetSetHexpand                   func(widget uintptr, expand bool)
	gtkWidgetSetVexpand                   func(widget uintptr, expand bool)
	gtkWidgetGrabFocus                    func(widget uintptr) bool
	gtkWidgetAddController                func(widget, controller uintptr)
	gtkAccessibleUpdateProperty           func(accessible uintptr, property int32, value string, end int32)
	gtkShortcutControllerNew              func() uintptr
	gtkShortcutControllerAddShortcut      func(controller, shortcut uintptr)
	gtkShortcutTriggerParseString         func(trigger string) uintptr
	gtkShortcutNew                        func(trigger, action uintptr) uintptr
	gtkCallbackActionNew                  func(callback, data, destroy uintptr) uintptr
	gtkEventControllerSetPropagationPhase func(controller uintptr, phase int32)
	gtkAlertDialogNew                     func(format string) uintptr
	gtkAlertDialogSetDetail               func(dialog uintptr, detail string)
	gtkAlertDialogChoose                  func(dialog, parent, cancellable, callback, data uintptr)
	gtkURILauncherNew                     func(uri string) uintptr
	gtkURILauncherLaunch                  func(launcher, parent, cancellable, callback, data uintptr)

	// WebKitGTK 6.0.
	webkitGetMajorVersion                       func() uint32
	webkitGetMinorVersion                       func() uint32
	webkitNetworkSessionNew                     func(dataDir, cacheDir string) uintptr
	webkitNetworkSessionGetType                 func() uintptr
	webkitWebContextGetDefault                  func() uintptr
	webkitWebContextRegisterURIScheme           func(context uintptr, scheme string, callback, data, destroy uintptr)
	webkitWebContextGetSecurityManager          func(context uintptr) uintptr
	webkitSecurityManagerRegisterSecure         func(manager uintptr, scheme string)
	webkitSecurityManagerRegisterCORSEnabled    func(manager uintptr, scheme string)
	webkitUserContentManagerNew                 func() uintptr
	webkitUserContentManagerGetType             func() uintptr
	webkitUserContentManagerRegisterWithReply   func(manager uintptr, name string, world string) bool
	webkitUserContentManagerAddScript           func(manager, script uintptr)
	webkitUserScriptNew                         func(source string, frames, time int32, allow, block uintptr) uintptr
	webkitUserScriptNewForWorld                 func(source string, frames, time int32, world string, allow, block uintptr) uintptr
	webkitUserScriptUnref                       func(script uintptr)
	webkitWebViewGetType                        func() uintptr
	webkitWebViewLoadURI                        func(view uintptr, uri string)
	webkitWebViewReload                         func(view uintptr)
	webkitWebViewGoBack                         func(view uintptr)
	webkitWebViewGoForward                      func(view uintptr)
	webkitWebViewCanGoBack                      func(view uintptr) bool
	webkitWebViewCanGoForward                   func(view uintptr) bool
	webkitWebViewGetTitle                       func(view uintptr) string
	webkitWebViewGetURI                         func(view uintptr) string
	webkitWebViewGetSettings                    func(view uintptr) uintptr
	webkitWebViewGetBackForwardList             func(view uintptr) uintptr
	webkitWebViewSetBackgroundColor             func(view uintptr, color *rgba)
	webkitSettingsSetEnableDeveloperExtras      func(settings uintptr, enabled bool)
	webkitSettingsSetEnableBackForwardGestures  func(settings uintptr, enabled bool)
	webkitURISchemeRequestGetURI                func(request uintptr) string
	webkitURISchemeRequestGetHTTPMethod         func(request uintptr) string
	webkitURISchemeRequestGetHTTPHeaders        func(request uintptr) uintptr
	webkitURISchemeRequestGetHTTPBody           func(request uintptr) uintptr
	webkitURISchemeRequestFinishWithResponse    func(request, response uintptr)
	webkitURISchemeResponseNew                  func(stream uintptr, length int64) uintptr
	webkitURISchemeResponseSetStatus            func(response uintptr, status uint32, reason *byte)
	webkitURISchemeResponseSetContentType       func(response uintptr, contentType string)
	webkitURISchemeResponseSetHTTPHeaders       func(response, headers uintptr)
	webkitPolicyDecisionIgnore                  func(decision uintptr)
	webkitPolicyDecisionUse                     func(decision uintptr)
	webkitNavigationPolicyDecisionGetNavigation func(decision uintptr) uintptr
	webkitNavigationActionGetRequest            func(action uintptr) uintptr
	webkitNavigationActionGetNavigationType     func(action uintptr) int32
	webkitNavigationActionIsUserGesture         func(action uintptr) bool
	webkitURIRequestGetURI                      func(request uintptr) string
	webkitScriptMessageReplyRef                 func(reply uintptr) uintptr
	webkitScriptMessageReplyUnref               func(reply uintptr)
	webkitScriptMessageReplyReturnValue         func(reply, value uintptr)
	webkitScriptMessageReplyReturnErrorMessage  func(reply uintptr, message string)
	jscValueToString                            func(value uintptr) unsafe.Pointer
	jscValueIsString                            func(value uintptr) bool
	jscValueGetContext                          func(value uintptr) uintptr
	jscValueNewString                           func(context uintptr, s string) uintptr
	soupMessageHeadersNew                       func(kind int32) uintptr
	soupMessageHeadersAppend                    func(headers uintptr, name, value string)
	soupMessageHeadersIterInit                  func(iter *soupHeadersIter, headers uintptr)
	soupMessageHeadersIterNext                  func(iter *soupHeadersIter, name, value *unsafe.Pointer) bool
)

type symbol struct {
	fn   any
	name string
}

// loadGTK opens GTK 4 and binds the GLib and GTK functions the host
// calls. It reports a missing library or symbol instead of panicking.
func loadGTK() error {
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return fmt.Errorf("GTK 4 is needed (%s, from a package such as libgtk-4-1 or gtk4): %w", gtkLibrary, err)
	}
	version := []symbol{
		{&gtkGetMajorVersion, "gtk_get_major_version"},
		{&gtkGetMinorVersion, "gtk_get_minor_version"},
	}
	if err := bindAll(lib, "GTK 4", version); err != nil {
		return err
	}
	if major, minor := gtkGetMajorVersion(), gtkGetMinorVersion(); major != 4 || minor < minimumGTKMinor {
		return fmt.Errorf("GTK 4.%d or newer is needed; this system has %d.%d", minimumGTKMinor, major, minor)
	}
	return bindAll(lib, "GTK 4", []symbol{
		{&gApplicationIDIsValid, "g_application_id_is_valid"},
		{&gtkApplicationNew, "gtk_application_new"},
		{&gApplicationRun, "g_application_run"},
		{&gApplicationHold, "g_application_hold"},
		{&gApplicationRelease, "g_application_release"},
		{&gSignalConnectData, "g_signal_connect_data"},
		{&gObjectRef, "g_object_ref"},
		{&gObjectUnref, "g_object_unref"},
		{&gObjectNewWithProperties, "g_object_new_with_properties"},
		{&gObjectSetProperty, "g_object_set_property"},
		{&gValueInit, "g_value_init"},
		{&gValueSetObject, "g_value_set_object"},
		{&gValueSetBoolean, "g_value_set_boolean"},
		{&gValueUnset, "g_value_unset"},
		{&gIdleAdd, "g_idle_add"},
		{&gFree, "g_free"},
		{&gErrorFree, "g_error_free"},
		{&gBytesNew, "g_bytes_new"},
		{&gBytesUnref, "g_bytes_unref"},
		{&gMemoryInputStreamFromData, "g_memory_input_stream_new_from_bytes"},
		{&gUnixInputStreamNew, "g_unix_input_stream_new"},
		{&gInputStreamRead, "g_input_stream_read"},
		{&gSimpleActionNew, "g_simple_action_new"},
		{&gSimpleActionSetEnabled, "g_simple_action_set_enabled"},
		{&gActionMapAddAction, "g_action_map_add_action"},
		{&gBusGetSync, "g_bus_get_sync"},
		{&gDBusConnectionCallSync, "g_dbus_connection_call_sync"},
		{&gDBusConnectionSubscribe, "g_dbus_connection_signal_subscribe"},
		{&gVariantNewString, "g_variant_new_string"},
		{&gVariantNewTuple, "g_variant_new_tuple"},
		{&gVariantGetChildValue, "g_variant_get_child_value"},
		{&gVariantGetVariant, "g_variant_get_variant"},
		{&gVariantGetTypeString, "g_variant_get_type_string"},
		{&gVariantGetUint32, "g_variant_get_uint32"},
		{&gVariantGetString, "g_variant_get_string"},
		{&gVariantUnref, "g_variant_unref"},
		{&gtkSettingsGetDefault, "gtk_settings_get_default"},
		{&gtkApplicationWindowNew, "gtk_application_window_new"},
		{&gtkWindowSetTitle, "gtk_window_set_title"},
		{&gtkWindowSetDefaultSize, "gtk_window_set_default_size"},
		{&gtkWindowGetDefaultSize, "gtk_window_get_default_size"},
		{&gtkWindowSetTitlebar, "gtk_window_set_titlebar"},
		{&gtkWindowSetChild, "gtk_window_set_child"},
		{&gtkWindowPresent, "gtk_window_present"},
		{&gtkWindowDestroy, "gtk_window_destroy"},
		{&gtkWindowClose, "gtk_window_close"},
		{&gtkWindowMaximize, "gtk_window_maximize"},
		{&gtkWindowIsMaximized, "gtk_window_is_maximized"},
		{&gtkWindowFullscreen, "gtk_window_fullscreen"},
		{&gtkWindowUnfullscreen, "gtk_window_unfullscreen"},
		{&gtkWindowIsFullscreen, "gtk_window_is_fullscreen"},
		{&gtkHeaderBarNew, "gtk_header_bar_new"},
		{&gtkHeaderBarPackStart, "gtk_header_bar_pack_start"},
		{&gtkBoxNew, "gtk_box_new"},
		{&gtkBoxAppend, "gtk_box_append"},
		{&gtkButtonNewFromIconName, "gtk_button_new_from_icon_name"},
		{&gtkActionableSetActionName, "gtk_actionable_set_action_name"},
		{&gtkWidgetAddCSSClass, "gtk_widget_add_css_class"},
		{&gtkWidgetSetTooltipText, "gtk_widget_set_tooltip_text"},
		{&gtkWidgetSetSizeRequest, "gtk_widget_set_size_request"},
		{&gtkWidgetSetHexpand, "gtk_widget_set_hexpand"},
		{&gtkWidgetSetVexpand, "gtk_widget_set_vexpand"},
		{&gtkWidgetGrabFocus, "gtk_widget_grab_focus"},
		{&gtkWidgetAddController, "gtk_widget_add_controller"},
		{&gtkAccessibleUpdateProperty, "gtk_accessible_update_property"},
		{&gtkShortcutControllerNew, "gtk_shortcut_controller_new"},
		{&gtkShortcutControllerAddShortcut, "gtk_shortcut_controller_add_shortcut"},
		{&gtkShortcutTriggerParseString, "gtk_shortcut_trigger_parse_string"},
		{&gtkShortcutNew, "gtk_shortcut_new"},
		{&gtkCallbackActionNew, "gtk_callback_action_new"},
		{&gtkEventControllerSetPropagationPhase, "gtk_event_controller_set_propagation_phase"},
		{&gtkAlertDialogNew, "gtk_alert_dialog_new"},
		{&gtkAlertDialogSetDetail, "gtk_alert_dialog_set_detail"},
		{&gtkAlertDialogChoose, "gtk_alert_dialog_choose"},
		{&gtkURILauncherNew, "gtk_uri_launcher_new"},
		{&gtkURILauncherLaunch, "gtk_uri_launcher_launch"},
	})
}

// loadWebKit opens WebKitGTK 6.0 and binds the WebKit, JavaScriptCore and
// libsoup functions the host calls. A missing library is errNoWebKit.
func loadWebKit() error {
	lib, err := purego.Dlopen(webKitLibrary, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return fmt.Errorf("%w (%v)", errNoWebKit, err)
	}
	return bindAll(lib, "WebKitGTK 6.0", []symbol{
		{&webkitGetMajorVersion, "webkit_get_major_version"},
		{&webkitGetMinorVersion, "webkit_get_minor_version"},
		{&webkitNetworkSessionNew, "webkit_network_session_new"},
		{&webkitNetworkSessionGetType, "webkit_network_session_get_type"},
		{&webkitWebContextGetDefault, "webkit_web_context_get_default"},
		{&webkitWebContextRegisterURIScheme, "webkit_web_context_register_uri_scheme"},
		{&webkitWebContextGetSecurityManager, "webkit_web_context_get_security_manager"},
		{&webkitSecurityManagerRegisterSecure, "webkit_security_manager_register_uri_scheme_as_secure"},
		{&webkitSecurityManagerRegisterCORSEnabled, "webkit_security_manager_register_uri_scheme_as_cors_enabled"},
		{&webkitUserContentManagerNew, "webkit_user_content_manager_new"},
		{&webkitUserContentManagerGetType, "webkit_user_content_manager_get_type"},
		{&webkitUserContentManagerRegisterWithReply, "webkit_user_content_manager_register_script_message_handler_with_reply"},
		{&webkitUserContentManagerAddScript, "webkit_user_content_manager_add_script"},
		{&webkitUserScriptNew, "webkit_user_script_new"},
		{&webkitUserScriptNewForWorld, "webkit_user_script_new_for_world"},
		{&webkitUserScriptUnref, "webkit_user_script_unref"},
		{&webkitWebViewGetType, "webkit_web_view_get_type"},
		{&webkitWebViewLoadURI, "webkit_web_view_load_uri"},
		{&webkitWebViewReload, "webkit_web_view_reload"},
		{&webkitWebViewGoBack, "webkit_web_view_go_back"},
		{&webkitWebViewGoForward, "webkit_web_view_go_forward"},
		{&webkitWebViewCanGoBack, "webkit_web_view_can_go_back"},
		{&webkitWebViewCanGoForward, "webkit_web_view_can_go_forward"},
		{&webkitWebViewGetTitle, "webkit_web_view_get_title"},
		{&webkitWebViewGetURI, "webkit_web_view_get_uri"},
		{&webkitWebViewGetSettings, "webkit_web_view_get_settings"},
		{&webkitWebViewGetBackForwardList, "webkit_web_view_get_back_forward_list"},
		{&webkitWebViewGetBackForwardList, "webkit_web_view_get_back_forward_list"},
		{&webkitWebViewSetBackgroundColor, "webkit_web_view_set_background_color"},
		{&webkitSettingsSetEnableDeveloperExtras, "webkit_settings_set_enable_developer_extras"},
		{&webkitSettingsSetEnableBackForwardGestures, "webkit_settings_set_enable_back_forward_navigation_gestures"},
		{&webkitURISchemeRequestGetURI, "webkit_uri_scheme_request_get_uri"},
		{&webkitURISchemeRequestGetHTTPMethod, "webkit_uri_scheme_request_get_http_method"},
		{&webkitURISchemeRequestGetHTTPHeaders, "webkit_uri_scheme_request_get_http_headers"},
		{&webkitURISchemeRequestGetHTTPBody, "webkit_uri_scheme_request_get_http_body"},
		{&webkitURISchemeRequestFinishWithResponse, "webkit_uri_scheme_request_finish_with_response"},
		{&webkitURISchemeResponseNew, "webkit_uri_scheme_response_new"},
		{&webkitURISchemeResponseSetStatus, "webkit_uri_scheme_response_set_status"},
		{&webkitURISchemeResponseSetContentType, "webkit_uri_scheme_response_set_content_type"},
		{&webkitURISchemeResponseSetHTTPHeaders, "webkit_uri_scheme_response_set_http_headers"},
		{&webkitPolicyDecisionIgnore, "webkit_policy_decision_ignore"},
		{&webkitPolicyDecisionUse, "webkit_policy_decision_use"},
		{&webkitNavigationPolicyDecisionGetNavigation, "webkit_navigation_policy_decision_get_navigation_action"},
		{&webkitNavigationActionGetRequest, "webkit_navigation_action_get_request"},
		{&webkitNavigationActionGetNavigationType, "webkit_navigation_action_get_navigation_type"},
		{&webkitNavigationActionIsUserGesture, "webkit_navigation_action_is_user_gesture"},
		{&webkitURIRequestGetURI, "webkit_uri_request_get_uri"},
		{&webkitScriptMessageReplyRef, "webkit_script_message_reply_ref"},
		{&webkitScriptMessageReplyUnref, "webkit_script_message_reply_unref"},
		{&webkitScriptMessageReplyReturnValue, "webkit_script_message_reply_return_value"},
		{&webkitScriptMessageReplyReturnErrorMessage, "webkit_script_message_reply_return_error_message"},
		{&jscValueToString, "jsc_value_to_string"},
		{&jscValueIsString, "jsc_value_is_string"},
		{&jscValueGetContext, "jsc_value_get_context"},
		{&jscValueNewString, "jsc_value_new_string"},
		{&soupMessageHeadersNew, "soup_message_headers_new"},
		{&soupMessageHeadersAppend, "soup_message_headers_append"},
		{&soupMessageHeadersIterInit, "soup_message_headers_iter_init"},
		{&soupMessageHeadersIterNext, "soup_message_headers_iter_next"},
	})
}

func bindAll(lib uintptr, what string, symbols []symbol) error {
	for _, s := range symbols {
		address, err := purego.Dlsym(lib, s.name)
		if err != nil {
			return fmt.Errorf("%s lacks %s: %w", what, s.name, err)
		}
		purego.RegisterFunc(s.fn, address)
	}
	return nil
}

// cString returns s as a NUL-terminated C string in Go memory, for an
// argument read during the call, or nil for "".
func cString(s string) *byte {
	if s == "" {
		return nil
	}
	b := append([]byte(s), 0)
	return &b[0]
}

// cStrings is a NULL-terminated array of C strings for an argument the
// library copies during the call. Keep the returned slice alive until then.
func cStrings(values []string) (array []*byte, first uintptr) {
	array = make([]*byte, 0, len(values)+1)
	for _, value := range values {
		b := append([]byte(value), 0)
		array = append(array, &b[0])
	}
	array = append(array, nil)
	return array, uintptr(unsafe.Pointer(&array[0]))
}

// goString copies a C string the caller keeps.
func goString(p unsafe.Pointer) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(p, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(p), n))
}

// takeString copies a C string GLib allocated and frees it.
func takeString(p unsafe.Pointer) string {
	s := goString(p)
	if p != nil {
		gFree(p)
	}
	return s
}

// gValue is a GValue: its type, then two 8-byte data slots.
type gValue struct {
	gtype uintptr
	data  [2]uint64
}

// soupHeadersIter has room for a SoupMessageHeadersIter: three pointers.
type soupHeadersIter [4]uintptr

// gError is the start of a GError: domain, code, message.
type gError struct {
	domain  uint32
	code    int32
	message unsafe.Pointer
}

// errorMessage reads a GError's message and frees it.
func errorMessage(err uintptr) string {
	if err == 0 {
		return ""
	}
	// err points into C memory; reading through its address keeps the
	// conversion within unsafe.Pointer's rules.
	message := goString((*(**gError)(unsafe.Pointer(&err))).message)
	gErrorFree(err)
	return message
}

// newObject makes a GObject of gtype with construct properties whose
// values are objects. g_object_new is variadic, which purego cannot
// call, so it goes through g_object_new_with_properties.
func newObject(gtype uintptr, names []string, types, objects []uintptr) uintptr {
	values := make([]gValue, len(names))
	for i := range names {
		gValueInit(&values[i], types[i])
		gValueSetObject(&values[i], objects[i])
	}
	array, first := cStrings(names)
	object := gObjectNewWithProperties(gtype, uint32(len(names)), first, &values[0])
	runtime.KeepAlive(array)
	for i := range values {
		gValueUnset(&values[i])
	}
	return object
}

// setBool sets a boolean property.
func setBool(object uintptr, name string, b bool) {
	var value gValue
	gValueInit(&value, gTypeBoolean)
	gValueSetBoolean(&value, b)
	gObjectSetProperty(object, name, &value)
	gValueUnset(&value)
}

// connect connects handler to signal on instance with data.
func connect(instance uintptr, signal string, handler, data uintptr) {
	gSignalConnectData(instance, signal, handler, data, 0, 0)
}
