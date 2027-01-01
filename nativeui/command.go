package nativeui

import (
	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/motion"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/extension"
)

// Command is a local renderer request. Connection and instance IDs are issued
// by Runtime; caller revisions order buffer checkpoints, not repository writes.
type Command struct {
	Version                 int                         `json:"version"`
	Kind                    string                      `json:"kind"`
	Connection              string                      `json:"connection,omitempty"`
	Instance                string                      `json:"instance,omitempty"`
	Retaining               string                      `json:"retaining,omitempty"` // Source instance kept under a push or sheet.
	RequestID               string                      `json:"requestId,omitempty"`
	Route                   string                      `json:"route,omitempty"`
	Action                  string                      `json:"action,omitempty"`
	Values                  map[string]string           `json:"values,omitempty"`
	Revision                uint64                      `json:"revision"`
	ViewRevision            uint64                      `json:"viewRevision,omitempty"` // Last view baseline mounted by the renderer.
	Choice                  string                      `json:"choice,omitempty"`
	Hello                   *Hello                      `json:"hello,omitempty"`
	Receipt                 *EffectReceipt              `json:"receipt,omitempty"`
	PresentationID          string                      `json:"presentationId,omitempty"`
	Selected                []string                    `json:"selected,omitempty"`
	FileID                  string                      `json:"fileId,omitempty"`
	FileResult              *FileResult                 `json:"fileResult,omitempty"`
	ServiceID               string                      `json:"serviceId,omitempty"`
	ServiceResult           *ServiceResult              `json:"serviceResult,omitempty"`
	DataVersion             string                      `json:"dataVersion,omitempty"`
	Lifecycle               LifecycleState              `json:"lifecycle,omitempty"`
	NetworkChange           *network.Result             `json:"networkChange,omitempty"`
	BatteryChange           *deviceinfo.Battery         `json:"batteryChange,omitempty"`
	LocaleChange            *deviceinfo.Locale          `json:"localeChange,omitempty"`
	ThermalChange           *deviceinfo.Thermal         `json:"thermalChange,omitempty"`
	AudioRouteChange        *audio.Route                `json:"audioRouteChange,omitempty"`
	AudioInterruptionChange *audio.Interruption         `json:"audioInterruptionChange,omitempty"`
	EventGeneration         uint64                      `json:"eventGeneration,omitempty"`
	GeofenceEvent           *location.GeofenceEvent     `json:"geofenceEvent,omitempty"`
	BackgroundLocationFix   *location.Fix               `json:"backgroundLocationFix,omitempty"`
	NotificationReply       *notifications.Reply        `json:"notificationReply,omitempty"`
	ExtensionEvent          *extensionEventWire         `json:"extensionEvent,omitempty"`
	MediaControl            *mediacontrols.ControlEvent `json:"mediaControl,omitempty"`
	MediaUpdateID           string                      `json:"mediaUpdateId,omitempty"`

	Acceleration    *motion.Acceleration    `json:"acceleration,omitempty"`
	AngularVelocity *motion.AngularVelocity `json:"angularVelocity,omitempty"`
	Heading         *motion.Heading         `json:"heading,omitempty"`
	Pressure        *motion.Pressure        `json:"pressure,omitempty"`
	StepCount       *motion.StepCount       `json:"stepCount,omitempty"`

	// ComposerSource identifies an open being refreshed in place. The same
	// mounted UIKit bar continues its checkpoint sequence across instances.
	ComposerSource string `json:"composerSource,omitempty"`

	// DraftNumbers carries entered text for writable number fields whose Values
	// entries were normalized for submission. Hello replies advertise support.
	DraftNumbers map[string]string `json:"draftNumbers,omitempty"`

	// UnappliedRevision identifies the last complete reply whose draft append
	// the renderer could not display. Send it with RequestID on checkpoints
	// and complete retries until the append reaches the editor.
	UnappliedRevision *uint64 `json:"unappliedRevision,omitempty"`

	// FileDrop marks an action started by an incoming drop. The selected
	// path stays with the renderer and the file uses the stream continuation.
	FileDrop bool `json:"fileDrop,omitempty"`

	// Viewport reports the window's current size. Any command can carry it;
	// the runtime keeps the latest one per connection and passes it to
	// screens in Request.Viewport. It requires CapabilityViewport.
	Viewport *Viewport `json:"viewport,omitempty"`

	// ServiceClosing allows GTK to settle an observed desktop service result
	// with the admitted values when invalid editor values would block close.
	ServiceClosing bool `json:"serviceClosing,omitempty"`
}

// EditorState is the renderer-facing result of shared Go editor policy.
// Values are checkpointed values; a renderer must not replace a newer live buffer.
type EditorState struct {
	Baseline    map[string]string `json:"baseline"`
	Values      map[string]string `json:"values"`
	Revision    uint64            `json:"revision"`
	Dirty       bool              `json:"dirty"`
	Pending     bool              `json:"pending"`
	Unknown     bool              `json:"unknown"`
	Restored    bool              `json:"restored"`
	DraftStored bool              `json:"draftStored"`
	CanLeave    bool              `json:"canLeave"`
	CanNavigate bool              `json:"canNavigate"`
	Fields      map[string]string `json:"fields,omitempty"`
	Message     string            `json:"message,omitempty"`
}

// Reply is an observed command outcome. Expected failures stay structured even
// across gomobile, where a Go error alone cannot carry field validation details.
type Reply struct {
	Version        int               `json:"version"`
	Connection     string            `json:"connection,omitempty"`
	Instance       string            `json:"instance,omitempty"`
	RequestID      string            `json:"requestId,omitempty"`
	Revision       uint64            `json:"revision"`
	Contract       *Contract         `json:"contract,omitempty"`
	Screen         *Screen           `json:"screen,omitempty"`
	Response       *Response         `json:"response,omitempty"`
	Editor         *EditorState      `json:"editor,omitempty"`
	Error          *ActionError      `json:"error,omitempty"`
	Effects        []EffectReceipt   `json:"effects,omitempty"`
	EffectIDs      map[string]string `json:"effectIds,omitempty"`
	PresentationID string            `json:"presentationId,omitempty"`
	FileID         string            `json:"fileId,omitempty"`
	ServiceID      string            `json:"serviceId,omitempty"`
	DataVersion    string            `json:"dataVersion,omitempty"`
	Changed        bool              `json:"changed"`
	// Committed reports a successful write even when complete must withhold
	// navigation or cannot persist the local draft.
	Committed bool `json:"committed,omitempty"`
	// RetainingOpen confirms that open accepts the retaining field. Older
	// runtimes may echo navigation operations without supporting the field.
	RetainingOpen bool `json:"retainingOpen,omitempty"`
	// ViewPatch carries an incremental view/v1 diff for "refresh-view" when the
	// renderer negotiated CapabilityViewPatch.
	ViewPatch *ViewPatch `json:"viewPatch,omitempty"`
	// ViewRevision identifies the baseline after applying a snapshot or patch.
	ViewRevision uint64 `json:"viewRevision,omitempty"`
	// Components carries updated extension components alongside ViewPatch when
	// ComponentsUpdated is true.
	Components        []extension.Component `json:"components,omitempty"`
	ComponentsUpdated bool                  `json:"componentsUpdated,omitempty"`
	// DraftAppended marks a completion whose editor values include a new append.
	DraftAppended bool `json:"draftAppended,omitempty"`
	// DraftNumbers confirms that commands may supply the entered number text.
	DraftNumbers bool          `json:"draftNumbers,omitempty"`
	AppEvents    bool          `json:"appEvents,omitempty"`
	NetworkWatch *NetworkWatch `json:"networkWatch,omitempty"`
	BatteryWatch *BatteryWatch `json:"batteryWatch,omitempty"`
	LocaleWatch  *LocaleWatch  `json:"localeWatch,omitempty"`
	// ThermalEvents confirms the app runtime implements thermal event commands.
	// Older runtimes can echo operation names without implementing them.
	ThermalEvents bool          `json:"thermalEvents,omitempty"`
	ThermalWatch  *ThermalWatch `json:"thermalWatch,omitempty"`
	// AudioEvents confirms the app runtime implements audio observation commands.
	// Older runtimes can echo operation names without implementing them.
	AudioEvents            bool                    `json:"audioEvents,omitempty"`
	AudioRouteWatch        *AudioRouteWatch        `json:"audioRouteWatch,omitempty"`
	AudioInterruptionWatch *AudioInterruptionWatch `json:"audioInterruptionWatch,omitempty"`
	// GeofenceEvents confirms the app runtime implements geofence event commands.
	// Older runtimes can echo operation names without implementing them.
	GeofenceEvents bool           `json:"geofenceEvents,omitempty"`
	GeofenceWatch  *GeofenceWatch `json:"geofenceWatch,omitempty"`
	// BackgroundLocationEvents confirms the app runtime implements background
	// location event commands. Older runtimes can echo operation names without
	// implementing them.
	BackgroundLocationEvents bool                     `json:"backgroundLocationEvents,omitempty"`
	BackgroundLocationWatch  *BackgroundLocationWatch `json:"backgroundLocationWatch,omitempty"`
	// MediaControlEvents confirms the app runtime implements media-control event commands.
	// Older runtimes can echo operation names without implementing them.
	MediaControlEvents   bool                 `json:"mediaControlEvents,omitempty"`
	MediaControlsUpdates bool                 `json:"mediaControlsUpdates,omitempty"`
	MediaControlsUpdate  *MediaControlsUpdate `json:"mediaControlsUpdate,omitempty"`
	MediaControlsWatch   *MediaControlsWatch  `json:"mediaControlsWatch,omitempty"`
	MotionWatch          *MotionWatch         `json:"motionWatch,omitempty"`

	// RecoverableCloseDiscard confirms that leave(discard-on-close) retains
	// the restored editor baseline for a recovery checkpoint.
	RecoverableCloseDiscard bool `json:"recoverableCloseDiscard,omitempty"`
}

// NetworkWatch tells the renderer whether Go wants a foreground observation.
// The generation fences callbacks from a stopped observer.
type NetworkWatch struct {
	Generation uint64 `json:"generation"`
	Active     bool   `json:"active"`
}

// BatteryWatch tells the renderer whether Go wants a foreground battery
// observation. The generation fences callbacks from a stopped observer.
type BatteryWatch NetworkWatch

// LocaleWatch tells the renderer whether Go wants locale and time zone
// updates. The generation fences callbacks from a stopped observer.
type LocaleWatch NetworkWatch

// ThermalWatch tells the renderer whether Go wants a foreground thermal
// observation. The generation fences callbacks from a stopped observer.
type ThermalWatch NetworkWatch

// AudioRouteWatch tells the renderer whether Go wants a foreground audio
// output route observation. The generation fences callbacks from a stopped
// observer.
type AudioRouteWatch NetworkWatch

// AudioInterruptionWatch tells the renderer whether Go wants a foreground
// audio focus interruption observation. The generation fences callbacks from a
// stopped observer.
type AudioInterruptionWatch NetworkWatch

// GeofenceWatch tells the renderer whether Go wants geofence transition
// deliveries. The generation fences deliveries from a stopped observer.
type GeofenceWatch NetworkWatch

// BackgroundLocationWatch tells the renderer whether Go wants background
// location fix deliveries. The generation fences deliveries from a stopped
// observer.
type BackgroundLocationWatch NetworkWatch

// MediaControlsWatch tells the renderer whether Go wants remote media control
// commands. The generation fences callbacks from a stopped observer.
type MediaControlsWatch NetworkWatch

// MotionWatch carries the demand cursor and the lease for each active sensor.
// A zero lease means no listener is needed for that sensor.
type MotionWatch struct {
	Generation    uint64 `json:"generation"`
	Accelerometer uint64 `json:"accelerometer"`
	Gyroscope     uint64 `json:"gyroscope"`
	Compass       uint64 `json:"compass"`
	Barometer     uint64 `json:"barometer"`
	Steps         uint64 `json:"steps"`
}
