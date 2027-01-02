package linux

import (
	"fmt"
	"runtime"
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
	orientationHorizontal      = 0
	orientationVertical        = 1
	alignStart                 = 1
	alignEnd                   = 2
	alignCenter                = 3
	policyNever                = 2
	policyAutomatic            = 1
	ellipsizeEnd               = 3
	phaseCapture               = 1
	accessibleDescription      = 1          // GTK_ACCESSIBLE_PROPERTY_DESCRIPTION
	accessibleLabel            = 4          // GTK_ACCESSIBLE_PROPERTY_LABEL
	accessibleModal            = 6          // GTK_ACCESSIBLE_PROPERTY_MODAL
	accessibleMultiSelect      = 8          // GTK_ACCESSIBLE_PROPERTY_MULTI_SELECTABLE
	accessibleRequired         = 12         // GTK_ACCESSIBLE_PROPERTY_REQUIRED
	accessibleInvalid          = 5          // GTK_ACCESSIBLE_STATE_INVALID
	wrapWordChar               = 3          // GTK_WRAP_WORD_CHAR
	invalidListPosition        = 0xffffffff // GTK_INVALID_LIST_POSITION
	listScrollNone             = 0          // GTK_LIST_SCROLL_NONE
	listScrollFocus            = 1          // GTK_LIST_SCROLL_FOCUS
	sourceRemove               = 0          // G_SOURCE_REMOVE
	gIOErrorNotSupported       = 15
	gIOErrorCancelled          = 19
	gtkDialogErrorCancelled    = 1
	gtkDialogErrorDismissed    = 2
	gtkFileChooserOpen         = 0  // GTK_FILE_CHOOSER_ACTION_OPEN
	gtkFileChooserSave         = 1  // GTK_FILE_CHOOSER_ACTION_SAVE
	gtkFileChooserSelectFolder = 2  // GTK_FILE_CHOOSER_ACTION_SELECT_FOLDER
	gtkResponseAccept          = -3 // GTK_RESPONSE_ACCEPT
	accessiblePlaceholder      = 10 // GTK_ACCESSIBLE_PROPERTY_PLACEHOLDER
	sourceContinue             = 1  // G_SOURCE_CONTINUE
	phaseBubble                = 2
	pangoWrapWordChar          = 2 // PANGO_WRAP_WORD_CHAR
	selectionNone              = 0 // GTK_SELECTION_NONE
)

var (
	gtkGetMinorVersion func() uint32
	gtkGetMajorVersion func() uint32

	gApplicationIDIsValid    func(id string) bool
	gtkApplicationNew        func(id *byte, flags uint32) uintptr
	gApplicationRun          func(app uintptr, argc int32, argv uintptr) int32
	gSignalConnectData       func(instance uintptr, signal string, handler, data, destroy uintptr, flags uint32) uint64
	gSignalHandlerDisconnect func(instance uintptr, handler uint64)
	gSignalStopEmission      func(instance uintptr, signal string)
	gtkWidgetGetFrameClock   func(widget uintptr) uintptr
	gObjectGetData           func(object uintptr, key string) uintptr
	gObjectSetData           func(object uintptr, key string, data uintptr)
	gObjectRef               func(object uintptr) uintptr
	gObjectUnref             func(object uintptr)
	gObjectRefSink           func(object uintptr) uintptr
	gTypeCheckInstanceIsA    func(instance, gtype uintptr) bool
	gIdleAdd                 func(function, data uintptr) uint32
	gTimeoutAdd              func(interval uint32, function, data uintptr) uint32
	gSourceRemove            func(id uint32) bool
	gErrorFree               func(err uintptr)
	gErrorMatches            func(err uintptr, domain uint32, code int32) bool
	gIOErrorQuark            func() uint32
	gCancellableNew          func() uintptr
	gCancellableCancel       func(cancellable uintptr)

	gSimpleActionNew           func(name string, parameterType uintptr) uintptr
	gSimpleActionSetEnabled    func(action uintptr, enabled bool)
	gActionMapAddAction        func(actionMap, action uintptr)
	gActionMapRemoveAction     func(actionMap uintptr, name string)
	gVariantTypeNew            func(typeString string) uintptr
	gVariantTypeFree           func(variantType uintptr)
	gVariantNewString          func(value string) uintptr
	gVariantGetString          func(variant, length uintptr) string
	gMenuNew                   func() uintptr
	gMenuItemNew               func(label string, detailedAction *byte) uintptr
	gMenuItemSetActionValue    func(item uintptr, action string, target uintptr)
	gMenuItemSetAttributeValue func(item uintptr, attribute string, value uintptr)
	gMenuAppendItem            func(menu, item uintptr)
	gMenuAppendSubmenu         func(menu uintptr, label string, submenu uintptr)

	gtkApplicationWindowNew func(app uintptr) uintptr
	gtkWindowGroupNew       func() uintptr
	gtkWindowGroupAddWindow func(group, win uintptr)
	gtkWindowSetTitle       func(window uintptr, title string)
	gtkWindowSetDefaultSize func(window uintptr, width, height int32)
	gtkWindowSetTitlebar    func(window, titlebar uintptr)
	gtkWindowSetChild       func(window, child uintptr)
	gtkWindowPresent        func(window uintptr)
	gtkWindowDestroy        func(window uintptr)
	gtkWindowGetFocus       func(window uintptr) uintptr
	gtkWindowSetFocus       func(window, focus uintptr)
	gtkWindowIsActive       func(window uintptr) bool

	gtkHeaderBarNew       func() uintptr
	gtkHeaderBarPackStart func(bar, child uintptr)
	gtkHeaderBarPackEnd   func(bar, child uintptr)

	gtkButtonNewFromIconName          func(icon string) uintptr
	gtkImageNewFromIconName           func(icon string) uintptr
	gtkPictureNew                     func() uintptr
	gtkPictureSetPaintable            func(picture, paintable uintptr)
	gtkPictureSetAlternativeText      func(picture uintptr, text string)
	gBytesNew                         func(data *byte, size uintptr) uintptr
	gdkMemoryTextureNew               func(width, height, format int32, bytes, stride uintptr) uintptr
	gtkButtonNewWithLabel             func(label string) uintptr
	gtkActionableSetActionName        func(actionable uintptr, name string)
	gtkActionableSetActionTargetValue func(actionable, target uintptr)
	gtkMenuButtonNew                  func() uintptr
	gtkMenuButtonSetIconName          func(button uintptr, icon string)
	gtkMenuButtonSetMenuModel         func(button, model uintptr)
	gtkPopoverMenuBarNewFromModel     func(model uintptr) uintptr
	gtkPopoverMenuBarSetMenuModel     func(bar, model uintptr)
	gtkSpinnerNew                     func() uintptr
	gtkSpinnerSetSpinning             func(spinner uintptr, spinning bool)

	gtkBoxNew                  func(orientation int32, spacing int32) uintptr
	gtkBoxAppend               func(box, child uintptr)
	gtkBoxRemove               func(box, child uintptr)
	gtkBoxPrepend              func(box, child uintptr)
	gtkSeparatorNew            func(orientation int32) uintptr
	gtkLabelNew                func(text string) uintptr
	gtkLabelSetText            func(label uintptr, text string)
	gtkLabelSetWrap            func(label uintptr, wrap bool)
	gtkLabelSetXalign          func(label uintptr, xalign float32)
	gtkLabelSetSelectable      func(label uintptr, selectable bool)
	gtkLabelSetEllipsize       func(label uintptr, mode int32)
	gtkLabelSetWidthChars      func(label uintptr, chars int32)
	gtkScrolledWindowNew       func() uintptr
	gtkScrolledWindowSetChild  func(window, child uintptr)
	gtkScrolledWindowSetPolicy func(window uintptr, horizontal, vertical int32)

	gtkWidgetSetVisible         func(widget uintptr, visible bool)
	gtkWidgetGetVisible         func(widget uintptr) bool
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
	gtkWidgetGetMapped          func(widget uintptr) bool
	gtkWidgetIsAncestor         func(widget, ancestor uintptr) bool
	gtkWidgetAddController      func(widget, controller uintptr)
	gtkAccessibleUpdateProperty func(accessible uintptr, property int32, value string, end int32)
	gtkAccessibleUpdateFlag     func(accessible uintptr, property int32, value int32, end int32)
	gtkAccessibleUpdateState    func(accessible uintptr, state int32, value int32, end int32)
	gtkAccessibleResetProperty  func(accessible uintptr, property int32)
	gtkWidgetRemoveCSSClass     func(widget uintptr, class string)
	gtkWidgetSetCanTarget       func(widget uintptr, can bool)
	gtkWidgetSetFocusable       func(widget uintptr, focusable bool)
	gFree                       func(memory unsafe.Pointer)

	gtkEntryNew                       func() uintptr
	gtkEntrySetPlaceholderText        func(entry uintptr, text string)
	gtkEntrySetActivatesDefault       func(entry uintptr, activates bool)
	gtkEntrySetInputPurpose           func(entry uintptr, purpose int32)
	gtkPasswordEntryNew               func() uintptr
	gtkTextSetInputHints              func(text uintptr, hints uint32)
	gtkTextSetPlaceholderText         func(text uintptr, placeholder string)
	gtkTextSetActivatesDefault        func(text uintptr, activates bool)
	gtkEditableGetDelegate            func(editable uintptr) uintptr
	gtkEditableInsertText             func(editable uintptr, text string, length int32, position *int32)
	gtkEntryGrabFocusWithoutSelecting func(entry uintptr) bool
	gtkEditableGetText                func(editable uintptr) string
	gtkEditableSetText                func(editable uintptr, text string)
	gtkEditableSetEditable            func(editable uintptr, isEditable bool)
	gtkEditableSetWidthChars          func(editable uintptr, chars int32)
	gtkScaleNewWithRange              func(orientation int32, min, max, step float64) uintptr
	gtkScaleSetDrawValue              func(scale uintptr, draw bool)
	gtkScaleSetDigits                 func(scale uintptr, digits int32)
	gtkRangeSetValue                  func(r uintptr, value float64)
	gtkRangeGetValue                  func(r uintptr) float64
	gtkRangeSetIncrements             func(r uintptr, step, page float64)
	gtkRangeSetRoundDigits            func(r uintptr, digits int32)
	gtkProgressBarNew                 func() uintptr
	gtkProgressBarSetFraction         func(bar uintptr, fraction float64)
	gtkProgressBarPulse               func(bar uintptr)
	gtkProgressBarSetShowText         func(bar uintptr, show bool)
	gtkTextViewNew                    func() uintptr
	gtkTextViewGetBuffer              func(view uintptr) uintptr
	gtkTextViewSetWrapMode            func(view uintptr, mode int32)
	gtkTextViewSetAcceptsTab          func(view uintptr, accepts bool)
	gtkTextViewSetTopMargin           func(view uintptr, margin int32)
	gtkTextViewSetBottomMargin        func(view uintptr, margin int32)
	gtkTextViewSetLeftMargin          func(view uintptr, margin int32)
	gtkTextViewSetRightMargin         func(view uintptr, margin int32)
	gtkTextBufferSetText              func(buffer uintptr, text string, length int32)
	gtkTextBufferGetBounds            func(buffer uintptr, start, end *textIter)
	gtkTextBufferGetText              func(buffer uintptr, start, end *textIter, hidden bool) unsafe.Pointer
	gtkSwitchNew                      func() uintptr
	gtkSwitchSetActive                func(widget uintptr, active bool)
	gtkSwitchGetActive                func(widget uintptr) bool
	gtkDropDownNewFromStrings         func(strings uintptr) uintptr
	gtkDropDownSetSelected            func(dropDown uintptr, position uint32)
	gtkDropDownSetModel               func(dropDown, model uintptr)
	gtkDropDownGetSelected            func(dropDown uintptr) uint32
	gtkMenuButtonSetPopover           func(button, popover uintptr)
	gtkMenuButtonSetChild             func(button, child uintptr)
	gtkMenuButtonPopdown              func(button uintptr)
	gtkPopoverNew                     func() uintptr
	gtkPopoverGetType                 func() uintptr
	gtkPopoverSetChild                func(popover, child uintptr)
	gtkCalendarNew                    func() uintptr
	gtkCalendarSelectDay              func(calendar, date uintptr)
	gtkCalendarGetDate                func(calendar uintptr) uintptr
	gDateTimeNewLocal                 func(year, month, day, hour, minute int32, seconds float64) uintptr
	gDateTimeGetYear                  func(date uintptr) int32
	gDateTimeGetMonth                 func(date uintptr) int32
	gDateTimeGetDayOfMonth            func(date uintptr) int32
	gDateTimeFormat                   func(date uintptr, format string) unsafe.Pointer
	gDateTimeUnref                    func(date uintptr)
	gtkSpinButtonNewWithRange         func(min, max, step float64) uintptr
	gtkSpinButtonSetValue             func(spin uintptr, value float64)
	gtkSpinButtonGetValueAsInt        func(spin uintptr) int32
	gtkSpinButtonSetWrap              func(spin uintptr, wrap bool)
	gtkExpanderNew                    func(label string) uintptr
	gtkExpanderSetChild               func(expander, child uintptr)
	gtkExpanderSetExpanded            func(expander uintptr, expanded bool)
	gtkGridNew                        func() uintptr
	gtkGridAttach                     func(grid, child uintptr, column, row, width, height int32)
	gtkGridSetRowSpacing              func(grid uintptr, spacing uint32)
	gtkGridSetColumnSpacing           func(grid uintptr, spacing uint32)
	gtkOverlayNew                     func() uintptr
	gtkOverlaySetChild                func(overlay, child uintptr)
	gtkOverlayAddOverlay              func(overlay, child uintptr)
	gtkLabelSetMnemonicWidget         func(label, widget uintptr)

	gtkWidgetHasFocus          func(widget uintptr) bool
	gtkWidgetSetOpacity        func(widget uintptr, opacity float64)
	gtkWidgetGetColor          func(widget uintptr, color *[4]float32)
	gtkWidgetCreatePangoLayout func(widget uintptr, text string) uintptr
	gtkDrawingAreaNew          func() uintptr
	gtkDrawingAreaSetDrawFunc  func(area, draw, data, destroy uintptr)
	pangoLayoutSetWidth        func(layout uintptr, width int32)
	pangoLayoutSetEllipsize    func(layout uintptr, mode int32)
	pangoLayoutGetPixelSize    func(layout uintptr, width, height *int32)
	pangoCairoShowLayout       func(cairo, layout uintptr)
	cairoSetSourceRGBA         func(cairo uintptr, r, g, b, a float64)
	cairoMoveTo                func(cairo uintptr, x, y float64)

	gtkStackNew                 func() uintptr
	gtkStackAddTitled           func(stack, child uintptr, name, title string) uintptr
	gtkStackRemove              func(stack, child uintptr)
	gtkStackSetVisibleChildName func(stack uintptr, name string)
	gtkStackGetVisibleChildName func(stack uintptr) string
	gtkStackSidebarNew          func() uintptr
	gtkStackSidebarSetStack     func(sidebar, stack uintptr)

	gtkStringListNew                  func(strings uintptr) uintptr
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
	gtkEventControllerKeyNew              func() uintptr
	gtkEventControllerSetPropagationPhase func(controller uintptr, phase int32)

	gtkAlertDialogNew              func(format string) uintptr
	gtkAlertDialogSetDetail        func(dialog uintptr, detail string)
	gtkAlertDialogSetButtons       func(dialog uintptr, labels uintptr)
	gtkAlertDialogSetCancelButton  func(dialog uintptr, button int32)
	gtkAlertDialogSetDefaultButton func(dialog uintptr, button int32)
	gtkAlertDialogChoose           func(dialog, parent, cancellable, callback, data uintptr)
	gtkAlertDialogChooseFinish     func(dialog, result, err uintptr) int32

	// Step 3: search, filters, paging, selection, sheets and
	// presentations.
	gtkSearchEntryNew                func() uintptr
	gtkSearchEntrySetPlaceholderText func(entry uintptr, text string)
	gtkStringListSplice              func(list uintptr, position, removals uint32, additions uintptr)
	gtkStringObjectGetString         func(object uintptr) string
	gtkSortListModelNew              func(model, sorter uintptr) uintptr
	gtkSortListModelSetSectionSorter func(model, sorter uintptr)
	gtkCustomSorterNew               func(compare, data, destroy uintptr) uintptr
	gtkListViewSetHeaderFactory      func(view, factory uintptr)
	gtkListHeaderGetChild            func(header uintptr) uintptr
	gtkListHeaderGetItem             func(header uintptr) uintptr
	gtkListHeaderSetChild            func(header, child uintptr)
	gtkMultiSelectionNew             func(model uintptr) uintptr
	gtkSelectionModelIsSelected      func(model uintptr, position uint32) bool
	gtkSelectionModelSelectItem      func(model uintptr, position uint32, unselectRest bool) bool
	gtkSelectionModelUnselectItem    func(model uintptr, position uint32) bool
	gtkListItemGetSelected           func(item uintptr) bool
	gtkListItemSetSelectable         func(item uintptr, selectable bool)
	gtkCheckButtonNew                func() uintptr
	gtkCheckButtonNewWithLabel       func(label string) uintptr
	gtkCheckButtonSetActive          func(button uintptr, active bool)
	gtkCheckButtonGetActive          func(button uintptr) bool
	gtkCheckButtonSetGroup           func(button, group uintptr)
	gtkToggleButtonNew               func() uintptr
	gtkToggleButtonNewWithLabel      func(label string) uintptr
	gtkToggleButtonSetActive         func(button uintptr, active bool)
	gtkToggleButtonGetActive         func(button uintptr) bool
	gtkButtonSetLabel                func(button uintptr, label string)
	gtkButtonSetIconName             func(button uintptr, icon string)
	gtkCallbackActionNew             func(callback, data, destroy uintptr) uintptr
	gtkWindowGetType                 func() uintptr
	gtkLabelGetType                  func() uintptr
	gtkAccessibleRoleGetType         func() uintptr
	gValueInit                       func(value *gValue, gtype uintptr) *gValue
	gValueSetEnum                    func(value *gValue, v int32)
	gValueUnset                      func(value *gValue)
	gObjectNewWithProperties         func(gtype uintptr, n uint32, names uintptr, values *gValue) uintptr
	gTypeClassRef                    func(gtype uintptr) uintptr
	gTypeClassUnref                  func(class uintptr)
	gEnumGetValueByNick              func(class uintptr, nick string) *gEnumValue
	gtkWindowSetModal                func(window uintptr, modal bool)
	gtkWindowSetTransientFor         func(window, parent uintptr)
	gtkWindowSetDestroyWithParent    func(window uintptr, destroy bool)
	gtkWindowSetDefaultWidget        func(window, widget uintptr)
	gtkWindowSetDeletable            func(window uintptr, deletable bool)
	gtkWindowSetResizable            func(window uintptr, resizable bool)
	gtkHeaderBarSetShowTitleButtons  func(bar uintptr, show bool)
	gSimpleActionGroupNew            func() uintptr
	gtkWidgetInsertActionGroup       func(widget uintptr, name string, group uintptr)
	gtkWidgetGetDisplay              func(widget uintptr) uintptr
	gdkDisplayGetClipboard           func(display uintptr) uintptr
	gTypeNameFromInstance            func(instance uintptr) string
	gdkClipboardSetText              func(clipboard uintptr, text string)
	gdkClipboardSetContent           func(clipboard, provider uintptr) bool
	gdkContentProviderNewForBytes    func(mimeType string, bytes uintptr) uintptr
	gdkClipboardReadAsync            func(clipboard, mimeTypes uintptr, priority int32, cancellable, callback, data uintptr)
	gdkClipboardReadFinish           func(clipboard, result uintptr, mimeType, failure *uintptr) uintptr
	gInputStreamReadBytesAsync       func(stream, count uintptr, priority int32, cancellable, callback, data uintptr)
	gInputStreamReadBytesFinish      func(stream, result uintptr, failure *uintptr) uintptr
	gBytesGetData                    func(bytes uintptr, size *uintptr) unsafe.Pointer
	gBytesUnref                      func(bytes uintptr)

	// Optional GTK 4.10+ URI launcher symbols; nil when unavailable so
	// open-url/v1 falls back to xdg-open.
	gtkURILauncherNew          func(uri string) uintptr
	gtkURILauncherLaunch       func(launcher, parent, cancellable, callback, data uintptr)
	gtkURILauncherLaunchFinish func(launcher, result, err uintptr) bool
	gtkDialogErrorQuark        func() uint32

	// Optional GTK 4.12+ GtkFileLauncher symbols for single-file desktop
	// app-chooser handoff (sharing/v1 files).
	gtkFileLauncherNew          func(file uintptr) uintptr
	gtkFileLauncherSetAlwaysAsk func(launcher uintptr, alwaysAsk bool)
	gtkFileLauncherLaunch       func(launcher, parent, cancellable, callback, data uintptr)
	gtkFileLauncherLaunchFinish func(launcher, result uintptr, err *uintptr) bool
	gtkFileLauncherAvailable    bool

	// Copy-only file drops and bounded URI list decoding.
	gtkDropTargetNew                 func(gtype uintptr, actions uint32) uintptr
	gtkDropTargetAsyncNew            func(formats uintptr, actions uint32) uintptr
	gdkDropGetFormats                func(drop uintptr) uintptr
	gdkDropGetActions                func(drop uintptr) uint32
	gdkDropGetDrag                   func(drop uintptr) uintptr
	gdkDragGetContent                func(drag uintptr) uintptr
	gdkContentProviderRefFormats     func(provider uintptr) uintptr
	gdkContentFormatsContainGType    func(formats, gtype uintptr) bool
	gdkContentFormatsContainMimeType func(formats uintptr, mime string) bool
	gdkContentFormatsNew             func(mimeTypes uintptr, count uint32) uintptr
	gdkContentFormatsUnref           func(formats uintptr)
	gdkDropReadAsync                 func(drop, mimeTypes uintptr, priority int32, cancellable, callback, data uintptr)
	gdkDropReadFinish                func(drop, result uintptr, mimeType, failure *uintptr) uintptr
	gdkDropFinish                    func(drop uintptr, action uint32)
	gdkFileListGetType               func() uintptr
	gdkFileListGetFiles              func(list unsafe.Pointer) *gSList
	gSListFree                       func(list *gSList)
	gFileIsNative                    func(file uintptr) bool
	gFileGetURI                      func(file uintptr) unsafe.Pointer
	gValueGetBoxed                   func(value *gValue) unsafe.Pointer

	// File dialogs and filters. On supported GTK versions, use
	// GtkFileChooserNative when the GtkFileDialog symbols are missing.
	gFileNewForPath                 func(path string) uintptr
	gFileGetPath                    func(file uintptr) unsafe.Pointer
	gListModelGetNItems             func(model uintptr) uint32
	gListModelGetItem               func(model uintptr, position uint32) uintptr
	gListStoreNew                   func(itemType uintptr) uintptr
	gListStoreAppend                func(store, item uintptr)
	gtkFileFilterGetType            func() uintptr
	gtkFileFilterNew                func() uintptr
	gtkFileFilterSetName            func(filter uintptr, name string)
	gtkFileFilterAddPattern         func(filter uintptr, pattern string)
	gtkFileFilterAddSuffix          func(filter uintptr, suffix string)
	gtkFileDialogNew                func() uintptr
	gtkFileDialogSetTitle           func(dialog uintptr, title string)
	gtkFileDialogSetModal           func(dialog uintptr, modal bool)
	gtkFileDialogSetInitialName     func(dialog uintptr, name string)
	gtkFileDialogSetFilters         func(dialog, filters uintptr)
	gtkFileDialogSetDefaultFilter   func(dialog, filter uintptr)
	gtkFileDialogOpen               func(dialog, parent, cancellable, callback, data uintptr)
	gtkFileDialogOpenFinish         func(dialog, result, err uintptr) uintptr
	gtkFileDialogOpenMultiple       func(dialog, parent, cancellable, callback, data uintptr)
	gtkFileDialogOpenMultipleFinish func(dialog, result, err uintptr) uintptr
	gtkFileDialogSelectFolder       func(dialog, parent, cancellable, callback, data uintptr)
	gtkFileDialogSelectFolderFinish func(dialog, result, err uintptr) uintptr
	gtkFileDialogSave               func(dialog, parent, cancellable, callback, data uintptr)
	gtkFileDialogSaveFinish         func(dialog, result, err uintptr) uintptr
	gtkFileChooserNativeNew         func(title string, parent uintptr, action int32, acceptLabel, cancelLabel *byte) uintptr
	gtkNativeDialogSetModal         func(dialog uintptr, modal bool)
	gtkNativeDialogShow             func(dialog uintptr)
	gtkNativeDialogHide             func(dialog uintptr)
	gtkNativeDialogDestroy          func(dialog uintptr)
	gtkFileChooserSetMultiple       func(chooser uintptr, selectMultiple bool)
	gtkFileChooserSetCurrentName    func(chooser uintptr, name string)
	gtkFileChooserAddFilter         func(chooser, filter uintptr)
	gtkFileChooserSetFilter         func(chooser, filter uintptr)
	gtkFileChooserGetFile           func(chooser uintptr) uintptr
	gtkFileChooserGetFiles          func(chooser uintptr) uintptr

	gtkFileDialogAvailable       bool
	gtkFileDialogMultiAvailable  bool
	gtkFileDialogFolderAvailable bool
	gtkFileChooserAvailable      bool

	// Sortable tables, collection grids and read-only rich text.
	gtkLabelSetMarkup                  func(label uintptr, markup string)
	gtkLabelSetWrapMode                func(label uintptr, mode int32)
	gtkButtonNew                       func() uintptr
	gtkButtonSetChild                  func(button, child uintptr)
	gtkGridSetColumnHomogeneous        func(grid uintptr, homogeneous bool)
	gtkGridRemove                      func(grid, child uintptr)
	gtkFlowBoxNew                      func() uintptr
	gtkFlowBoxSetHomogeneous           func(box uintptr, homogeneous bool)
	gtkFlowBoxSetMinChildrenPerLine    func(box uintptr, n uint32)
	gtkFlowBoxSetMaxChildrenPerLine    func(box uintptr, n uint32)
	gtkFlowBoxSetColumnSpacing         func(box uintptr, spacing uint32)
	gtkFlowBoxSetRowSpacing            func(box uintptr, spacing uint32)
	gtkFlowBoxSetSelectionMode         func(box uintptr, mode int32)
	gtkFlowBoxSetActivateOnSingleClick func(box uintptr, single bool)
	gtkFlowBoxAppend                   func(box, child uintptr)
	gtkFlowBoxRemove                   func(box, child uintptr)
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
		{&gSignalHandlerDisconnect, "g_signal_handler_disconnect"},
		{&gSignalStopEmission, "g_signal_stop_emission_by_name"},
		{&gtkWidgetGetFrameClock, "gtk_widget_get_frame_clock"},
		{&gObjectGetData, "g_object_get_data"},
		{&gObjectSetData, "g_object_set_data"},
		{&gObjectRef, "g_object_ref"},
		{&gObjectUnref, "g_object_unref"},
		{&gObjectRefSink, "g_object_ref_sink"},
		{&gTypeCheckInstanceIsA, "g_type_check_instance_is_a"},
		{&gIdleAdd, "g_idle_add"},
		{&gTimeoutAdd, "g_timeout_add"},
		{&gSourceRemove, "g_source_remove"},
		{&gErrorFree, "g_error_free"},
		{&gErrorMatches, "g_error_matches"},
		{&gIOErrorQuark, "g_io_error_quark"},
		{&gCancellableNew, "g_cancellable_new"},
		{&gCancellableCancel, "g_cancellable_cancel"},
		{&gSimpleActionNew, "g_simple_action_new"},
		{&gSimpleActionSetEnabled, "g_simple_action_set_enabled"},
		{&gActionMapAddAction, "g_action_map_add_action"},
		{&gActionMapRemoveAction, "g_action_map_remove_action"},
		{&gVariantTypeNew, "g_variant_type_new"},
		{&gVariantTypeFree, "g_variant_type_free"},
		{&gVariantNewString, "g_variant_new_string"},
		{&gVariantGetString, "g_variant_get_string"},
		{&gMenuNew, "g_menu_new"},
		{&gMenuItemNew, "g_menu_item_new"},
		{&gMenuItemSetActionValue, "g_menu_item_set_action_and_target_value"},
		{&gMenuItemSetAttributeValue, "g_menu_item_set_attribute_value"},
		{&gMenuAppendItem, "g_menu_append_item"},
		{&gMenuAppendSubmenu, "g_menu_append_submenu"},
		{&gtkApplicationWindowNew, "gtk_application_window_new"},
		{&gtkWindowGroupNew, "gtk_window_group_new"},
		{&gtkWindowGroupAddWindow, "gtk_window_group_add_window"},
		{&gtkWindowSetTitle, "gtk_window_set_title"},
		{&gtkWindowSetDefaultSize, "gtk_window_set_default_size"},
		{&gtkWindowSetTitlebar, "gtk_window_set_titlebar"},
		{&gtkWindowSetChild, "gtk_window_set_child"},
		{&gtkWindowPresent, "gtk_window_present"},
		{&gtkWindowDestroy, "gtk_window_destroy"},
		{&gtkWindowGetFocus, "gtk_window_get_focus"},
		{&gtkWindowSetFocus, "gtk_window_set_focus"},
		{&gtkWindowIsActive, "gtk_window_is_active"},
		{&gtkHeaderBarNew, "gtk_header_bar_new"},
		{&gtkHeaderBarPackStart, "gtk_header_bar_pack_start"},
		{&gtkHeaderBarPackEnd, "gtk_header_bar_pack_end"},
		{&gtkButtonNewFromIconName, "gtk_button_new_from_icon_name"},
		{&gtkImageNewFromIconName, "gtk_image_new_from_icon_name"},
		{&gtkPictureNew, "gtk_picture_new"},
		{&gtkPictureSetPaintable, "gtk_picture_set_paintable"},
		{&gtkPictureSetAlternativeText, "gtk_picture_set_alternative_text"},
		{&gBytesNew, "g_bytes_new"},
		{&gdkMemoryTextureNew, "gdk_memory_texture_new"},
		{&gtkButtonNewWithLabel, "gtk_button_new_with_label"},
		{&gtkActionableSetActionName, "gtk_actionable_set_action_name"},
		{&gtkActionableSetActionTargetValue, "gtk_actionable_set_action_target_value"},
		{&gtkMenuButtonNew, "gtk_menu_button_new"},
		{&gtkMenuButtonSetIconName, "gtk_menu_button_set_icon_name"},
		{&gtkMenuButtonSetMenuModel, "gtk_menu_button_set_menu_model"},
		{&gtkPopoverMenuBarNewFromModel, "gtk_popover_menu_bar_new_from_model"},
		{&gtkPopoverMenuBarSetMenuModel, "gtk_popover_menu_bar_set_menu_model"},
		{&gtkSpinnerNew, "gtk_spinner_new"},
		{&gtkSpinnerSetSpinning, "gtk_spinner_set_spinning"},
		{&gtkBoxNew, "gtk_box_new"},
		{&gtkBoxAppend, "gtk_box_append"},
		{&gtkBoxRemove, "gtk_box_remove"},
		{&gtkBoxPrepend, "gtk_box_prepend"},
		{&gtkSeparatorNew, "gtk_separator_new"},
		{&gtkLabelNew, "gtk_label_new"},
		{&gtkLabelSetText, "gtk_label_set_text"},
		{&gtkLabelSetWrap, "gtk_label_set_wrap"},
		{&gtkLabelSetXalign, "gtk_label_set_xalign"},
		{&gtkLabelSetSelectable, "gtk_label_set_selectable"},
		{&gtkLabelSetEllipsize, "gtk_label_set_ellipsize"},
		{&gtkLabelSetWidthChars, "gtk_label_set_width_chars"},
		{&gtkScrolledWindowNew, "gtk_scrolled_window_new"},
		{&gtkScrolledWindowSetChild, "gtk_scrolled_window_set_child"},
		{&gtkScrolledWindowSetPolicy, "gtk_scrolled_window_set_policy"},
		{&gtkWidgetSetVisible, "gtk_widget_set_visible"},
		{&gtkWidgetGetVisible, "gtk_widget_get_visible"},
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
		{&gtkWidgetGetMapped, "gtk_widget_get_mapped"},
		{&gtkWidgetIsAncestor, "gtk_widget_is_ancestor"},
		{&gtkWidgetAddController, "gtk_widget_add_controller"},
		{&gtkAccessibleUpdateProperty, "gtk_accessible_update_property"},
		{&gtkAccessibleUpdateFlag, "gtk_accessible_update_property"},
		{&gtkAccessibleUpdateState, "gtk_accessible_update_state"},
		{&gtkAccessibleResetProperty, "gtk_accessible_reset_property"},
		{&gtkWidgetRemoveCSSClass, "gtk_widget_remove_css_class"},
		{&gtkWidgetSetCanTarget, "gtk_widget_set_can_target"},
		{&gtkWidgetSetFocusable, "gtk_widget_set_focusable"},
		{&gFree, "g_free"},
		{&gtkEntryNew, "gtk_entry_new"},
		{&gtkEntrySetPlaceholderText, "gtk_entry_set_placeholder_text"},
		{&gtkEntrySetActivatesDefault, "gtk_entry_set_activates_default"},
		{&gtkEntrySetInputPurpose, "gtk_entry_set_input_purpose"},
		{&gtkPasswordEntryNew, "gtk_password_entry_new"},
		{&gtkTextSetInputHints, "gtk_text_set_input_hints"},
		{&gtkTextSetPlaceholderText, "gtk_text_set_placeholder_text"},
		{&gtkTextSetActivatesDefault, "gtk_text_set_activates_default"},
		{&gtkEditableGetDelegate, "gtk_editable_get_delegate"},
		{&gtkEditableInsertText, "gtk_editable_insert_text"},
		{&gtkEntryGrabFocusWithoutSelecting, "gtk_entry_grab_focus_without_selecting"},
		{&gtkEditableGetText, "gtk_editable_get_text"},
		{&gtkEditableSetText, "gtk_editable_set_text"},
		{&gtkEditableSetEditable, "gtk_editable_set_editable"},
		{&gtkEditableSetWidthChars, "gtk_editable_set_width_chars"},
		{&gtkWidgetHasFocus, "gtk_widget_has_focus"},
		{&gtkWidgetSetOpacity, "gtk_widget_set_opacity"},
		{&gtkWidgetGetColor, "gtk_widget_get_color"},
		{&gtkWidgetCreatePangoLayout, "gtk_widget_create_pango_layout"},
		{&gtkDrawingAreaNew, "gtk_drawing_area_new"},
		{&gtkDrawingAreaSetDrawFunc, "gtk_drawing_area_set_draw_func"},
		{&pangoLayoutSetWidth, "pango_layout_set_width"},
		{&pangoLayoutSetEllipsize, "pango_layout_set_ellipsize"},
		{&pangoLayoutGetPixelSize, "pango_layout_get_pixel_size"},
		{&pangoCairoShowLayout, "pango_cairo_show_layout"},
		{&cairoSetSourceRGBA, "cairo_set_source_rgba"},
		{&cairoMoveTo, "cairo_move_to"},
		{&gtkScaleNewWithRange, "gtk_scale_new_with_range"},
		{&gtkScaleSetDrawValue, "gtk_scale_set_draw_value"},
		{&gtkScaleSetDigits, "gtk_scale_set_digits"},
		{&gtkRangeSetValue, "gtk_range_set_value"},
		{&gtkRangeGetValue, "gtk_range_get_value"},
		{&gtkRangeSetIncrements, "gtk_range_set_increments"},
		{&gtkRangeSetRoundDigits, "gtk_range_set_round_digits"},
		{&gtkProgressBarNew, "gtk_progress_bar_new"},
		{&gtkProgressBarSetFraction, "gtk_progress_bar_set_fraction"},
		{&gtkProgressBarPulse, "gtk_progress_bar_pulse"},
		{&gtkProgressBarSetShowText, "gtk_progress_bar_set_show_text"},
		{&gtkTextViewNew, "gtk_text_view_new"},
		{&gtkTextViewGetBuffer, "gtk_text_view_get_buffer"},
		{&gtkTextViewSetWrapMode, "gtk_text_view_set_wrap_mode"},
		{&gtkTextViewSetAcceptsTab, "gtk_text_view_set_accepts_tab"},
		{&gtkTextViewSetTopMargin, "gtk_text_view_set_top_margin"},
		{&gtkTextViewSetBottomMargin, "gtk_text_view_set_bottom_margin"},
		{&gtkTextViewSetLeftMargin, "gtk_text_view_set_left_margin"},
		{&gtkTextViewSetRightMargin, "gtk_text_view_set_right_margin"},
		{&gtkTextBufferSetText, "gtk_text_buffer_set_text"},
		{&gtkTextBufferGetBounds, "gtk_text_buffer_get_bounds"},
		{&gtkTextBufferGetText, "gtk_text_buffer_get_text"},
		{&gtkSwitchNew, "gtk_switch_new"},
		{&gtkSwitchSetActive, "gtk_switch_set_active"},
		{&gtkSwitchGetActive, "gtk_switch_get_active"},
		{&gtkDropDownNewFromStrings, "gtk_drop_down_new_from_strings"},
		{&gtkDropDownSetSelected, "gtk_drop_down_set_selected"},
		{&gtkDropDownSetModel, "gtk_drop_down_set_model"},
		{&gtkDropDownGetSelected, "gtk_drop_down_get_selected"},
		{&gtkMenuButtonSetPopover, "gtk_menu_button_set_popover"},
		{&gtkMenuButtonSetChild, "gtk_menu_button_set_child"},
		{&gtkMenuButtonPopdown, "gtk_menu_button_popdown"},
		{&gtkPopoverNew, "gtk_popover_new"},
		{&gtkPopoverGetType, "gtk_popover_get_type"},
		{&gtkPopoverSetChild, "gtk_popover_set_child"},
		{&gtkCalendarNew, "gtk_calendar_new"},
		{&gtkCalendarSelectDay, "gtk_calendar_select_day"},
		{&gtkCalendarGetDate, "gtk_calendar_get_date"},
		{&gDateTimeNewLocal, "g_date_time_new_local"},
		{&gDateTimeGetYear, "g_date_time_get_year"},
		{&gDateTimeGetMonth, "g_date_time_get_month"},
		{&gDateTimeGetDayOfMonth, "g_date_time_get_day_of_month"},
		{&gDateTimeFormat, "g_date_time_format"},
		{&gDateTimeUnref, "g_date_time_unref"},
		{&gtkSpinButtonNewWithRange, "gtk_spin_button_new_with_range"},
		{&gtkSpinButtonSetValue, "gtk_spin_button_set_value"},
		{&gtkSpinButtonGetValueAsInt, "gtk_spin_button_get_value_as_int"},
		{&gtkSpinButtonSetWrap, "gtk_spin_button_set_wrap"},
		{&gtkExpanderNew, "gtk_expander_new"},
		{&gtkExpanderSetChild, "gtk_expander_set_child"},
		{&gtkExpanderSetExpanded, "gtk_expander_set_expanded"},
		{&gtkGridNew, "gtk_grid_new"},
		{&gtkGridAttach, "gtk_grid_attach"},
		{&gtkGridSetRowSpacing, "gtk_grid_set_row_spacing"},
		{&gtkGridSetColumnSpacing, "gtk_grid_set_column_spacing"},
		{&gtkOverlayNew, "gtk_overlay_new"},
		{&gtkOverlaySetChild, "gtk_overlay_set_child"},
		{&gtkOverlayAddOverlay, "gtk_overlay_add_overlay"},
		{&gtkLabelSetMnemonicWidget, "gtk_label_set_mnemonic_widget"},
		{&gtkStackNew, "gtk_stack_new"},
		{&gtkStackAddTitled, "gtk_stack_add_titled"},
		{&gtkStackRemove, "gtk_stack_remove"},
		{&gtkStackSetVisibleChildName, "gtk_stack_set_visible_child_name"},
		{&gtkStackGetVisibleChildName, "gtk_stack_get_visible_child_name"},
		{&gtkStackSidebarNew, "gtk_stack_sidebar_new"},
		{&gtkStackSidebarSetStack, "gtk_stack_sidebar_set_stack"},
		{&gtkStringListNew, "gtk_string_list_new"},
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
		{&gtkEventControllerKeyNew, "gtk_event_controller_key_new"},
		{&gtkEventControllerSetPropagationPhase, "gtk_event_controller_set_propagation_phase"},
		{&gtkAlertDialogNew, "gtk_alert_dialog_new"},
		{&gtkAlertDialogSetDetail, "gtk_alert_dialog_set_detail"},
		{&gtkAlertDialogSetButtons, "gtk_alert_dialog_set_buttons"},
		{&gtkAlertDialogSetCancelButton, "gtk_alert_dialog_set_cancel_button"},
		{&gtkAlertDialogSetDefaultButton, "gtk_alert_dialog_set_default_button"},
		{&gtkAlertDialogChoose, "gtk_alert_dialog_choose"},
		{&gtkAlertDialogChooseFinish, "gtk_alert_dialog_choose_finish"},
		{&gtkSearchEntryNew, "gtk_search_entry_new"},
		{&gtkSearchEntrySetPlaceholderText, "gtk_search_entry_set_placeholder_text"},
		{&gtkStringListSplice, "gtk_string_list_splice"},
		{&gtkStringObjectGetString, "gtk_string_object_get_string"},
		{&gtkSortListModelNew, "gtk_sort_list_model_new"},
		{&gtkSortListModelSetSectionSorter, "gtk_sort_list_model_set_section_sorter"},
		{&gtkCustomSorterNew, "gtk_custom_sorter_new"},
		{&gtkListViewSetHeaderFactory, "gtk_list_view_set_header_factory"},
		{&gtkListHeaderGetChild, "gtk_list_header_get_child"},
		{&gtkListHeaderGetItem, "gtk_list_header_get_item"},
		{&gtkListHeaderSetChild, "gtk_list_header_set_child"},
		{&gtkMultiSelectionNew, "gtk_multi_selection_new"},
		{&gtkSelectionModelIsSelected, "gtk_selection_model_is_selected"},
		{&gtkSelectionModelSelectItem, "gtk_selection_model_select_item"},
		{&gtkSelectionModelUnselectItem, "gtk_selection_model_unselect_item"},
		{&gtkListItemGetSelected, "gtk_list_item_get_selected"},
		{&gtkListItemSetSelectable, "gtk_list_item_set_selectable"},
		{&gtkCheckButtonNew, "gtk_check_button_new"},
		{&gtkCheckButtonNewWithLabel, "gtk_check_button_new_with_label"},
		{&gtkCheckButtonSetActive, "gtk_check_button_set_active"},
		{&gtkCheckButtonGetActive, "gtk_check_button_get_active"},
		{&gtkCheckButtonSetGroup, "gtk_check_button_set_group"},
		{&gtkToggleButtonNew, "gtk_toggle_button_new"},
		{&gtkToggleButtonNewWithLabel, "gtk_toggle_button_new_with_label"},
		{&gtkToggleButtonSetActive, "gtk_toggle_button_set_active"},
		{&gtkToggleButtonGetActive, "gtk_toggle_button_get_active"},
		{&gtkButtonSetLabel, "gtk_button_set_label"},
		{&gtkButtonSetIconName, "gtk_button_set_icon_name"},
		{&gtkCallbackActionNew, "gtk_callback_action_new"},
		{&gtkWindowGetType, "gtk_window_get_type"},
		{&gtkLabelGetType, "gtk_label_get_type"},
		{&gtkAccessibleRoleGetType, "gtk_accessible_role_get_type"},
		{&gValueInit, "g_value_init"},
		{&gValueSetEnum, "g_value_set_enum"},
		{&gValueUnset, "g_value_unset"},
		{&gObjectNewWithProperties, "g_object_new_with_properties"},
		{&gTypeClassRef, "g_type_class_ref"},
		{&gTypeClassUnref, "g_type_class_unref"},
		{&gEnumGetValueByNick, "g_enum_get_value_by_nick"},
		{&gtkWindowSetModal, "gtk_window_set_modal"},
		{&gtkWindowSetTransientFor, "gtk_window_set_transient_for"},
		{&gtkWindowSetDestroyWithParent, "gtk_window_set_destroy_with_parent"},
		{&gtkWindowSetDefaultWidget, "gtk_window_set_default_widget"},
		{&gtkWindowSetDeletable, "gtk_window_set_deletable"},
		{&gtkWindowSetResizable, "gtk_window_set_resizable"},
		{&gtkHeaderBarSetShowTitleButtons, "gtk_header_bar_set_show_title_buttons"},
		{&gSimpleActionGroupNew, "g_simple_action_group_new"},
		{&gtkWidgetInsertActionGroup, "gtk_widget_insert_action_group"},
		{&gtkWidgetGetDisplay, "gtk_widget_get_display"},
		{&gdkDisplayGetClipboard, "gdk_display_get_clipboard"},
		{&gTypeNameFromInstance, "g_type_name_from_instance"},
		{&gdkClipboardSetText, "gdk_clipboard_set_text"},
		{&gdkClipboardSetContent, "gdk_clipboard_set_content"},
		{&gdkContentProviderNewForBytes, "gdk_content_provider_new_for_bytes"},
		{&gdkClipboardReadAsync, "gdk_clipboard_read_async"},
		{&gdkClipboardReadFinish, "gdk_clipboard_read_finish"},
		{&gInputStreamReadBytesAsync, "g_input_stream_read_bytes_async"},
		{&gInputStreamReadBytesFinish, "g_input_stream_read_bytes_finish"},
		{&gBytesGetData, "g_bytes_get_data"},
		{&gBytesUnref, "g_bytes_unref"},
		{&gFileNewForPath, "g_file_new_for_path"},
		{&gFileGetPath, "g_file_get_path"},
		{&gListModelGetNItems, "g_list_model_get_n_items"},
		{&gListModelGetItem, "g_list_model_get_item"},
		{&gtkDropTargetNew, "gtk_drop_target_new"},
		{&gtkDropTargetAsyncNew, "gtk_drop_target_async_new"},
		{&gdkDropGetFormats, "gdk_drop_get_formats"},
		{&gdkDropGetActions, "gdk_drop_get_actions"},
		{&gdkDropGetDrag, "gdk_drop_get_drag"},
		{&gdkDragGetContent, "gdk_drag_get_content"},
		{&gdkContentProviderRefFormats, "gdk_content_provider_ref_formats"},
		{&gdkContentFormatsContainGType, "gdk_content_formats_contain_gtype"},
		{&gdkContentFormatsContainMimeType, "gdk_content_formats_contain_mime_type"},
		{&gdkContentFormatsNew, "gdk_content_formats_new"},
		{&gdkContentFormatsUnref, "gdk_content_formats_unref"},
		{&gdkDropReadAsync, "gdk_drop_read_async"},
		{&gdkDropReadFinish, "gdk_drop_read_finish"},
		{&gdkDropFinish, "gdk_drop_finish"},
		{&gdkFileListGetType, "gdk_file_list_get_type"},
		{&gdkFileListGetFiles, "gdk_file_list_get_files"},
		{&gSListFree, "g_slist_free"},
		{&gFileIsNative, "g_file_is_native"},
		{&gFileGetURI, "g_file_get_uri"},
		{&gValueGetBoxed, "g_value_get_boxed"},
		{&gListStoreNew, "g_list_store_new"},
		{&gListStoreAppend, "g_list_store_append"},
		{&gtkFileFilterGetType, "gtk_file_filter_get_type"},
		{&gtkFileFilterNew, "gtk_file_filter_new"},
		{&gtkFileFilterSetName, "gtk_file_filter_set_name"},
		{&gtkFileFilterAddPattern, "gtk_file_filter_add_pattern"},
		{&gtkLabelSetMarkup, "gtk_label_set_markup"},
		{&gtkLabelSetWrapMode, "gtk_label_set_wrap_mode"},
		{&gtkButtonNew, "gtk_button_new"},
		{&gtkButtonSetChild, "gtk_button_set_child"},
		{&gtkGridSetColumnHomogeneous, "gtk_grid_set_column_homogeneous"},
		{&gtkGridRemove, "gtk_grid_remove"},
		{&gtkFlowBoxNew, "gtk_flow_box_new"},
		{&gtkFlowBoxSetHomogeneous, "gtk_flow_box_set_homogeneous"},
		{&gtkFlowBoxSetMinChildrenPerLine, "gtk_flow_box_set_min_children_per_line"},
		{&gtkFlowBoxSetMaxChildrenPerLine, "gtk_flow_box_set_max_children_per_line"},
		{&gtkFlowBoxSetColumnSpacing, "gtk_flow_box_set_column_spacing"},
		{&gtkFlowBoxSetRowSpacing, "gtk_flow_box_set_row_spacing"},
		{&gtkFlowBoxSetSelectionMode, "gtk_flow_box_set_selection_mode"},
		{&gtkFlowBoxSetActivateOnSingleClick, "gtk_flow_box_set_activate_on_single_click"},
		{&gtkFlowBoxAppend, "gtk_flow_box_append"},
		{&gtkFlowBoxRemove, "gtk_flow_box_remove"},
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
	bindOptionalURILauncher(lib)
	bindOptionalFileLauncher(lib)
	_ = bind(lib, &gtkFileFilterAddSuffix, "gtk_file_filter_add_suffix")
	gtkFileDialogAvailable = tryBindGroup(lib, []gtkSymbol{
		{&gtkFileDialogNew, "gtk_file_dialog_new"},
		{&gtkFileDialogSetTitle, "gtk_file_dialog_set_title"},
		{&gtkFileDialogSetModal, "gtk_file_dialog_set_modal"},
		{&gtkFileDialogSetInitialName, "gtk_file_dialog_set_initial_name"},
		{&gtkFileDialogSetFilters, "gtk_file_dialog_set_filters"},
		{&gtkFileDialogSetDefaultFilter, "gtk_file_dialog_set_default_filter"},
		{&gtkFileDialogOpen, "gtk_file_dialog_open"},
		{&gtkFileDialogOpenFinish, "gtk_file_dialog_open_finish"},
		{&gtkFileDialogSave, "gtk_file_dialog_save"},
		{&gtkFileDialogSaveFinish, "gtk_file_dialog_save_finish"},
		{&gtkDialogErrorQuark, "gtk_dialog_error_quark"},
	})
	gtkFileDialogMultiAvailable = gtkFileDialogAvailable && tryBindGroup(lib, []gtkSymbol{
		{&gtkFileDialogOpenMultiple, "gtk_file_dialog_open_multiple"},
		{&gtkFileDialogOpenMultipleFinish, "gtk_file_dialog_open_multiple_finish"},
	})
	gtkFileDialogFolderAvailable = gtkFileDialogAvailable && tryBindGroup(lib, []gtkSymbol{
		{&gtkFileDialogSelectFolder, "gtk_file_dialog_select_folder"},
		{&gtkFileDialogSelectFolderFinish, "gtk_file_dialog_select_folder_finish"},
	})
	gtkFileChooserAvailable = tryBindGroup(lib, []gtkSymbol{
		{&gtkFileChooserNativeNew, "gtk_file_chooser_native_new"},
		{&gtkNativeDialogSetModal, "gtk_native_dialog_set_modal"},
		{&gtkNativeDialogShow, "gtk_native_dialog_show"},
		{&gtkNativeDialogHide, "gtk_native_dialog_hide"},
		{&gtkNativeDialogDestroy, "gtk_native_dialog_destroy"},
		{&gtkFileChooserSetMultiple, "gtk_file_chooser_set_select_multiple"},
		{&gtkFileChooserSetCurrentName, "gtk_file_chooser_set_current_name"},
		{&gtkFileChooserAddFilter, "gtk_file_chooser_add_filter"},
		{&gtkFileChooserSetFilter, "gtk_file_chooser_set_filter"},
		{&gtkFileChooserGetFile, "gtk_file_chooser_get_file"},
	})
	gtkFileChooserGetFiles = nil
	if gtkFileChooserAvailable {
		_ = bindOptional(lib, &gtkFileChooserGetFiles, "gtk_file_chooser_get_files")
	}
	return nil
}

type gtkSymbol struct {
	fn   any
	name string
}

func tryBindGroup(lib uintptr, symbols []gtkSymbol) bool {
	for _, symbol := range symbols {
		if err := bind(lib, symbol.fn, symbol.name); err != nil {
			return false
		}
	}
	return true
}

func gtkFileDialogsAvailable() bool {
	return gtkFileDialogAvailable || gtkFileChooserAvailable
}

func gtkMultiFileDialogsAvailable() bool {
	return gtkFileDialogMultiAvailable || (gtkFileChooserAvailable && gtkFileChooserGetFiles != nil)
}

func gtkFolderDialogsAvailable() bool {
	return gtkFileDialogFolderAvailable || gtkFileChooserAvailable
}

func bind(lib uintptr, fn any, name string) error {
	address, err := purego.Dlsym(lib, name)
	if err != nil {
		return fmt.Errorf("GTK 4 lacks %s: %w", name, err)
	}
	purego.RegisterFunc(fn, address)
	return nil
}

func bindOptional(lib uintptr, fn any, name string) bool {
	address, err := purego.Dlsym(lib, name)
	if err != nil {
		return false
	}
	purego.RegisterFunc(fn, address)
	return true
}

func bindOptionalURILauncher(lib uintptr) {
	gtkURILauncherNew = nil
	gtkURILauncherLaunch = nil
	gtkURILauncherLaunchFinish = nil
	gtkDialogErrorQuark = nil
	if bindOptional(lib, &gtkURILauncherNew, "gtk_uri_launcher_new") &&
		bindOptional(lib, &gtkURILauncherLaunch, "gtk_uri_launcher_launch") &&
		bindOptional(lib, &gtkURILauncherLaunchFinish, "gtk_uri_launcher_launch_finish") {
		bindOptional(lib, &gtkDialogErrorQuark, "gtk_dialog_error_quark")
		return
	}
	gtkURILauncherNew = nil
	gtkURILauncherLaunch = nil
	gtkURILauncherLaunchFinish = nil
}

func bindOptionalFileLauncher(lib uintptr) {
	gtkFileLauncherNew = nil
	gtkFileLauncherSetAlwaysAsk = nil
	gtkFileLauncherLaunch = nil
	gtkFileLauncherLaunchFinish = nil
	gtkFileLauncherAvailable = false
	if bindOptional(lib, &gtkFileLauncherNew, "gtk_file_launcher_new") &&
		bindOptional(lib, &gtkFileLauncherSetAlwaysAsk, "gtk_file_launcher_set_always_ask") &&
		bindOptional(lib, &gtkFileLauncherLaunch, "gtk_file_launcher_launch") &&
		bindOptional(lib, &gtkFileLauncherLaunchFinish, "gtk_file_launcher_launch_finish") {
		if gtkDialogErrorQuark == nil {
			bindOptional(lib, &gtkDialogErrorQuark, "gtk_dialog_error_quark")
		}
		gtkFileLauncherAvailable = true
		return
	}
	gtkFileLauncherNew = nil
	gtkFileLauncherSetAlwaysAsk = nil
	gtkFileLauncherLaunch = nil
	gtkFileLauncherLaunchFinish = nil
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

// gValue is a GValue: its type, then two 8-byte data slots.
type gValue struct {
	gtype uintptr
	data  [2]uint64
}

// gEnumValue is the start of a GEnumValue: the value, then its names.
type gEnumValue struct {
	value int32
}

// newDialogWindow makes a GtkWindow whose accessible role is role, a
// GtkAccessibleRole nick such as "dialog" or "alert-dialog". The role is
// a construct-only property, and g_object_new is variadic, which purego
// cannot call, so the window is made with g_object_new_with_properties.
// It returns 0 if GTK does not know the role.
func newDialogWindow(role string) uintptr {
	roleType := gtkAccessibleRoleGetType()
	class := gTypeClassRef(roleType)
	defer gTypeClassUnref(class)
	nick := gEnumGetValueByNick(class, role)
	if nick == nil {
		return 0
	}
	var value gValue
	gValueInit(&value, roleType)
	gValueSetEnum(&value, nick.value)
	names, first := cStrings([]string{"accessible-role"})
	window := gObjectNewWithProperties(gtkWindowGetType(), 1, first, &value)
	runtime.KeepAlive(names)
	gValueUnset(&value)
	return window
}

// newHeadingLabel makes a GtkLabel whose accessible role is "heading",
// falling back to an ordinary label if GTK does not know the role.
func newHeadingLabel() uintptr {
	roleType := gtkAccessibleRoleGetType()
	class := gTypeClassRef(roleType)
	defer gTypeClassUnref(class)
	nick := gEnumGetValueByNick(class, "heading")
	if nick == nil {
		return gtkLabelNew("")
	}
	var value gValue
	gValueInit(&value, roleType)
	gValueSetEnum(&value, nick.value)
	names, first := cStrings([]string{"accessible-role"})
	widget := gObjectNewWithProperties(gtkLabelGetType(), 1, first, &value)
	runtime.KeepAlive(names)
	gValueUnset(&value)
	if widget == 0 {
		return gtkLabelNew("")
	}
	return widget
}

// textIter has room for a GtkTextIter, which callers allocate: 14
// pointer-sized and int fields, under 128 bytes on 64-bit systems.
type textIter [16]uint64

// takeString copies a C string GLib allocated and frees it.
func takeString(p unsafe.Pointer) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(p, n)) != 0 {
		n++
	}
	s := string(unsafe.Slice((*byte)(p), n))
	gFree(p)
	return s
}

// connect connects handler to signal on instance with data.
func connect(instance uintptr, signal string, handler, data uintptr) {
	gSignalConnectData(instance, signal, handler, data, 0, 0)
}
