// Package location defines bounded location, background location, and geofence operations.
package location

import (
	"errors"
	"math"
	"regexp"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

type Operation string

const (
	Status           Operation = "status"
	Authorize        Operation = "authorize"
	Current          Operation = "current"
	Track            Operation = "track"
	RegisterGeofence Operation = "register-geofence"
	RemoveGeofence   Operation = "remove-geofence"
	ListGeofences    Operation = "list-geofences"
	// ObserveGeofences identifies geofence transition subscription support in
	// renderer contracts. Subscribe through nativeui.AppEvents; it is not a
	// one-shot Request operation.
	ObserveGeofences Operation = "observe-geofences"

	AuthorizeBackground Operation = "authorize-background"
	StartBackground     Operation = "start-background"
	StopBackground      Operation = "stop-background"
	// ObserveBackground identifies background location fix subscription support
	// in renderer contracts. Subscribe through nativeui.AppEvents; it is not a
	// one-shot Request operation.
	ObserveBackground Operation = "observe-background"
)

type Accuracy string

const (
	Best     Accuracy = "best"
	Balanced Accuracy = "balanced"
	Coarse   Accuracy = "coarse"
)

type Permission string

const (
	NotDetermined Permission = "not_determined"
	Denied        Permission = "denied"
	Restricted    Permission = "restricted"
	WhenInUse     Permission = "when_in_use"
	Always        Permission = "always"
)

const (
	DefaultTimeoutMillis              = 15000
	MaxGeofences                      = 20
	MinGeofenceRadiusMeters           = 50.0
	MaxGeofenceRadiusMeters           = 50000.0
	MinGeofenceExpiration             = int64(60 * 1000)
	MaxGeofenceExpiration             = int64(7 * 24 * 3600 * 1000)
	MinBackgroundIntervalMillis       = 5000
	MaxBackgroundIntervalMillis       = 3600000
	MaxBackgroundDistanceFilterMeters = 50000.0
	MaxBackgroundFixes                = 64
)

type GeofenceTransition string

const (
	GeofenceEnter GeofenceTransition = "enter"
	GeofenceExit  GeofenceTransition = "exit"
)

var geofenceIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidGeofenceID reports whether id is a valid bounded geofence identifier.
func ValidGeofenceID(id string) bool {
	return geofenceIDPattern.MatchString(id)
}

// Geofence describes a bounded circular region monitored by the host.
type Geofence struct {
	ID               string  `json:"id"`
	Latitude         float64 `json:"latitude"`
	Longitude        float64 `json:"longitude"`
	RadiusMeters     float64 `json:"radiusMeters"`
	ExpirationMillis int64   `json:"expirationMillis,omitempty"`
	NotifyOnEntry    bool    `json:"notifyOnEntry"`
	NotifyOnExit     bool    `json:"notifyOnExit"`
}

func (geofence Geofence) Validate() error {
	if !ValidGeofenceID(geofence.ID) {
		return errors.New("location: invalid geofence identifier")
	}
	if !finite(geofence.Latitude) || geofence.Latitude < -90 || geofence.Latitude > 90 ||
		!finite(geofence.Longitude) || geofence.Longitude < -180 || geofence.Longitude > 180 {
		return errors.New("location: invalid geofence coordinates")
	}
	if !finite(geofence.RadiusMeters) || geofence.RadiusMeters < MinGeofenceRadiusMeters || geofence.RadiusMeters > MaxGeofenceRadiusMeters {
		return errors.New("location: invalid geofence radius")
	}
	if geofence.ExpirationMillis != 0 && (geofence.ExpirationMillis < MinGeofenceExpiration || geofence.ExpirationMillis > MaxGeofenceExpiration) {
		return errors.New("location: invalid geofence expiration")
	}
	if !geofence.NotifyOnEntry && !geofence.NotifyOnExit {
		return errors.New("location: geofence must notify on entry or exit")
	}
	return nil
}

// GeofenceEvent reports a validated entry or exit transition for one geofence.
type GeofenceEvent struct {
	GeofenceID      string             `json:"geofenceId"`
	Transition      GeofenceTransition `json:"transition"`
	TimestampMillis int64              `json:"timestampMillis"`
}

func (event GeofenceEvent) Validate() error {
	if !ValidGeofenceID(event.GeofenceID) {
		return errors.New("location: invalid geofence event identifier")
	}
	if event.Transition != GeofenceEnter && event.Transition != GeofenceExit {
		return errors.New("location: invalid geofence transition")
	}
	if event.TimestampMillis <= 0 {
		return errors.New("location: invalid geofence event timestamp")
	}
	return nil
}

type Request struct {
	Operation            Operation `json:"operation"`
	Accuracy             Accuracy  `json:"accuracy,omitempty"`
	TimeoutMillis        int       `json:"timeoutMillis,omitempty"`
	MaxSamples           int       `json:"maxSamples,omitempty"`
	DurationMillis       int       `json:"durationMillis,omitempty"`
	IntervalMillis       int       `json:"intervalMillis,omitempty"`
	DistanceFilterMeters float64   `json:"distanceFilterMeters,omitempty"`
	Reason               string    `json:"reason,omitempty"`
	Geofence             *Geofence `json:"geofence,omitempty"`
	GeofenceID           string    `json:"geofenceId,omitempty"`
}

// IsGeofence reports whether request targets one of the one-shot geofence operations.
func (request Request) IsGeofence() bool {
	switch request.Operation {
	case RegisterGeofence, RemoveGeofence, ListGeofences:
		return true
	}
	return false
}

// IsBackground reports whether request targets one of the one-shot background location operations.
func (request Request) IsBackground() bool {
	switch request.Operation {
	case AuthorizeBackground, StartBackground, StopBackground:
		return true
	}
	return false
}

type Result struct {
	Permission       Permission `json:"permission"`
	ServicesEnabled  bool       `json:"servicesEnabled"`
	Precise          bool       `json:"precise"`
	BackgroundActive bool       `json:"backgroundActive,omitempty"`
	Fixes            []Fix      `json:"fixes,omitempty"`
	Geofences        []Geofence `json:"geofences,omitempty"`
}

// Fix uses -1 for unknown vertical accuracy, speed, or course. Altitude is
// meaningful only when vertical accuracy is nonnegative. Timestamps are Unix milliseconds.
type Fix struct {
	Latitude                 float64 `json:"latitude"`
	Longitude                float64 `json:"longitude"`
	HorizontalAccuracyMeters float64 `json:"horizontalAccuracyMeters"`
	AltitudeMeters           float64 `json:"altitudeMeters"`
	VerticalAccuracyMeters   float64 `json:"verticalAccuracyMeters"`
	SpeedMetersPerSecond     float64 `json:"speedMetersPerSecond"`
	CourseDegrees            float64 `json:"courseDegrees"`
	TimestampMillis          int64   `json:"timestampMillis"`
}

// Validate checks finite numbers, coordinate ranges, accuracy, unknown-value
// sentinels, and timestamp bounds for one location fix.
func (fix Fix) Validate() error {
	for _, value := range []float64{fix.Latitude, fix.Longitude, fix.HorizontalAccuracyMeters, fix.AltitudeMeters, fix.VerticalAccuracyMeters, fix.SpeedMetersPerSecond, fix.CourseDegrees} {
		if !finite(value) {
			return errors.New("location: nonfinite fix")
		}
	}
	if fix.Latitude < -90 || fix.Latitude > 90 || fix.Longitude < -180 || fix.Longitude > 180 || fix.HorizontalAccuracyMeters < 0 || fix.VerticalAccuracyMeters < 0 && fix.VerticalAccuracyMeters != -1 || fix.SpeedMetersPerSecond < 0 && fix.SpeedMetersPerSecond != -1 || (fix.CourseDegrees < 0 && fix.CourseDegrees != -1) || fix.CourseDegrees >= 360 || fix.TimestampMillis < 0 {
		return errors.New("location: invalid fix")
	}
	return nil
}

func (request Request) Validate() error {
	if !uitext.Plain(request.Reason, 200) || !finite(request.DistanceFilterMeters) || request.DistanceFilterMeters < 0 {
		return errors.New("location: invalid reason or distance filter")
	}
	switch request.Operation {
	case Status, Authorize:
		if request.Geofence != nil || request.GeofenceID != "" {
			return errors.New("location: unexpected geofence arguments")
		}
		if request.Accuracy != "" || request.TimeoutMillis != 0 || request.MaxSamples != 0 || request.DurationMillis != 0 || request.IntervalMillis != 0 || request.DistanceFilterMeters != 0 || request.Operation == Status && request.Reason != "" {
			return errors.New("location: unexpected permission operation arguments")
		}
		return nil
	case Current, Track:
		if request.Geofence != nil || request.GeofenceID != "" {
			return errors.New("location: unexpected geofence arguments")
		}
		if request.IntervalMillis != 0 {
			return errors.New("location: unexpected intervalMillis on foreground operation")
		}
		if request.Accuracy != "" && request.Accuracy != Best && request.Accuracy != Balanced && request.Accuracy != Coarse {
			return errors.New("location: invalid accuracy")
		}
	case RegisterGeofence, RemoveGeofence, ListGeofences:
		if request.Accuracy != "" || request.TimeoutMillis != 0 || request.MaxSamples != 0 || request.DurationMillis != 0 || request.IntervalMillis != 0 || request.DistanceFilterMeters != 0 || request.Reason != "" {
			return errors.New("location: unexpected non-geofence arguments")
		}
		switch request.Operation {
		case RegisterGeofence:
			if request.Geofence == nil || request.GeofenceID != "" {
				return errors.New("location: register-geofence requires geofence")
			}
			return request.Geofence.Validate()
		case RemoveGeofence:
			if request.Geofence != nil || !ValidGeofenceID(request.GeofenceID) {
				return errors.New("location: remove-geofence requires valid geofenceId")
			}
			return nil
		case ListGeofences:
			if request.Geofence != nil || request.GeofenceID != "" {
				return errors.New("location: list-geofences accepts no arguments")
			}
			return nil
		}
	case AuthorizeBackground:
		if request.Geofence != nil || request.GeofenceID != "" {
			return errors.New("location: unexpected geofence arguments")
		}
		if request.Accuracy != "" || request.TimeoutMillis != 0 || request.MaxSamples != 0 || request.DurationMillis != 0 || request.IntervalMillis != 0 || request.DistanceFilterMeters != 0 {
			return errors.New("location: unexpected authorize-background arguments")
		}
		return nil
	case StartBackground:
		if request.Geofence != nil || request.GeofenceID != "" {
			return errors.New("location: unexpected geofence arguments")
		}
		if request.Accuracy != "" && request.Accuracy != Best && request.Accuracy != Balanced && request.Accuracy != Coarse {
			return errors.New("location: invalid accuracy")
		}
		if request.TimeoutMillis != 0 || request.MaxSamples != 0 || request.DurationMillis != 0 {
			return errors.New("location: unexpected start-background arguments")
		}
		if request.IntervalMillis < MinBackgroundIntervalMillis || request.IntervalMillis > MaxBackgroundIntervalMillis || request.DistanceFilterMeters > MaxBackgroundDistanceFilterMeters {
			return errors.New("location: invalid background location bounds")
		}
		return nil
	case StopBackground:
		if request.Geofence != nil || request.GeofenceID != "" || request.Accuracy != "" || request.TimeoutMillis != 0 || request.MaxSamples != 0 || request.DurationMillis != 0 || request.IntervalMillis != 0 || request.DistanceFilterMeters != 0 || request.Reason != "" {
			return errors.New("location: stop-background accepts no arguments")
		}
		return nil
	default:
		return errors.New("location: unknown operation")
	}
	if request.Operation == Current {
		if request.TimeoutMillis < 0 || request.TimeoutMillis > 60000 || request.MaxSamples != 0 || request.DurationMillis != 0 || request.DistanceFilterMeters != 0 {
			return errors.New("location: invalid current position bounds")
		}
	} else if request.TimeoutMillis != 0 || request.MaxSamples < 1 || request.MaxSamples > 100 || request.DurationMillis < 1000 || request.DurationMillis > 120000 {
		return errors.New("location: invalid tracking bounds")
	}
	return nil
}

func ValidPermission(permission Permission) bool {
	switch permission {
	case NotDetermined, Denied, Restricted, WhenInUse, Always:
		return true
	}
	return false
}

func (request Request) Accept(result Result) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if !ValidPermission(result.Permission) {
		return errors.New("location: invalid permission")
	}
	switch request.Operation {
	case Status:
		if len(result.Fixes) != 0 || len(result.Geofences) != 0 {
			return errors.New("location: permission result contains fixes or geofences")
		}
		if result.BackgroundActive && (!result.ServicesEnabled || result.Permission != Always) {
			return errors.New("location: backgroundActive requires enabled location and always permission")
		}
	case Authorize:
		if len(result.Fixes) != 0 || len(result.Geofences) != 0 || result.BackgroundActive {
			return errors.New("location: permission result contains unexpected fields")
		}
	case Current, Track:
		if len(result.Geofences) != 0 || result.BackgroundActive {
			return errors.New("location: position result contains unexpected fields")
		}
		limit := request.MaxSamples
		if request.Operation == Current {
			limit = 1
		}
		if !result.ServicesEnabled || result.Permission != WhenInUse && result.Permission != Always || len(result.Fixes) < 1 || len(result.Fixes) > limit {
			return errors.New("location: invalid position result")
		}
	case RegisterGeofence:
		if len(result.Fixes) != 0 || result.BackgroundActive {
			return errors.New("location: geofence result contains unexpected fields")
		}
		if !result.ServicesEnabled || !result.Precise || (result.Permission != WhenInUse && result.Permission != Always) {
			return errors.New("location: geofence registration requires precise enabled location")
		}
		if len(result.Geofences) != 1 || result.Geofences[0] != *request.Geofence {
			return errors.New("location: register-geofence result does not match requested geofence")
		}
		return nil
	case RemoveGeofence:
		if len(result.Fixes) != 0 || len(result.Geofences) != 0 || result.BackgroundActive {
			return errors.New("location: remove-geofence result contains unexpected fields")
		}
		return nil
	case ListGeofences:
		if len(result.Fixes) != 0 || result.BackgroundActive {
			return errors.New("location: geofence list contains unexpected fields")
		}
		if len(result.Geofences) > MaxGeofences {
			return errors.New("location: too many geofences")
		}
		seen := make(map[string]bool, len(result.Geofences))
		for _, geofence := range result.Geofences {
			if err := geofence.Validate(); err != nil {
				return err
			}
			if seen[geofence.ID] {
				return errors.New("location: duplicate geofence identifier")
			}
			seen[geofence.ID] = true
		}
		return nil
	case AuthorizeBackground:
		if len(result.Fixes) != 0 || len(result.Geofences) != 0 || result.BackgroundActive {
			return errors.New("location: authorize-background result contains unexpected fields")
		}
		if !result.ServicesEnabled || result.Permission != Always {
			return errors.New("location: authorize-background requires enabled location and always permission")
		}
		return nil
	case StartBackground:
		if len(result.Fixes) != 0 || len(result.Geofences) != 0 {
			return errors.New("location: start-background result contains fixes or geofences")
		}
		if !result.ServicesEnabled || result.Permission != Always || !result.BackgroundActive {
			return errors.New("location: start-background requires always permission, enabled location, and active background state")
		}
		return nil
	case StopBackground:
		if len(result.Fixes) != 0 || len(result.Geofences) != 0 || result.BackgroundActive {
			return errors.New("location: stop-background result must report inactive background state without fixes or geofences")
		}
		return nil
	}
	for _, fix := range result.Fixes {
		if err := fix.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }
