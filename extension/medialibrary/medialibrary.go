// Package medialibrary provides a compiled service extension for bounded
// read-only Android and iOS media library inspection, bounded thumbnail export,
// scoped media picking, honest runtime library access inspection, and staged
// asset release.
package medialibrary

import (
	"bytes"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// Name is the compiled service extension identity and capability.
const Name = "gofastr.medialibrary/v1"

// Bounds enforced on requests and settled results.
const (
	MaxItems              = 16
	MaxItemBytes          = 64 << 20
	MaxTotalBytes         = 256 << 20
	MaxAlbums             = 64
	MaxPageSize           = 32
	MaxOffset             = 10000
	MinThumbnailDimension = 32
	MaxThumbnailDimension = 512
	// MaxThumbnailBytes caps raw thumbnail bytes at 36 KiB so the base64
	// payload plus JSON envelope always fits well inside extension.MaxServiceResult (64 KiB).
	MaxThumbnailBytes = 36 << 10
	MaxTitleBytes     = 96
	MaxNameBytes      = 128
)

// Operation selects one media library service action.
type Operation string

// Supported media library operations.
const (
	PickMedia     Operation = "pick-media"
	AccessStatus  Operation = "access-status"
	ListAlbums    Operation = "list-albums"
	BrowseAlbum   Operation = "browse-album"
	ReadThumbnail Operation = "thumbnail"
	Release       Operation = "release"
)

// MediaKind selects photo, video, or mixed media.
type MediaKind string

// Supported media kinds.
const (
	Photo MediaKind = "photo"
	Video MediaKind = "video"
	Mixed MediaKind = "mixed"
)

// AccessLevel reports the OS library read grant without prompting.
type AccessLevel string

// Observed media library access levels.
const (
	AccessNone        AccessLevel = "none"
	AccessPartial     AccessLevel = "partial"
	AccessFull        AccessLevel = "full"
	AccessDenied      AccessLevel = "denied"
	AccessUnavailable AccessLevel = "unavailable"
)

// Request configures one media library service operation.
type Request struct {
	Operation     Operation `json:"operation"`
	Kind          MediaKind `json:"kind,omitempty"`
	MaxItems      int       `json:"maxItems,omitempty"`
	MaxItemBytes  int64     `json:"maxItemBytes,omitempty"`
	MaxTotalBytes int64     `json:"maxTotalBytes,omitempty"`
	MaxAlbums     int       `json:"maxAlbums,omitempty"`
	AlbumID       string    `json:"albumId,omitempty"`
	Limit         int       `json:"limit,omitempty"`
	Offset        int       `json:"offset,omitempty"`
	AssetID       string    `json:"assetId,omitempty"`
	MaxDimension  int       `json:"maxDimension,omitempty"`
	MaxBytes      int       `json:"maxBytes,omitempty"`
}

// MediaItem describes one opaque media asset without exposing content URIs or OS paths.
type MediaItem struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Kind            MediaKind `json:"kind"`
	MediaType       string    `json:"mediaType"`
	SizeBytes       int64     `json:"sizeBytes"`
	Width           int       `json:"width,omitempty"`
	Height          int       `json:"height,omitempty"`
	DurationMillis  int64     `json:"durationMillis,omitempty"`
	CreatedAtMillis int64     `json:"createdAtMillis,omitempty"`
}

// Album describes one accessible media library album with an opaque identifier.
type Album struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	ItemCount int       `json:"itemCount"`
	Kind      MediaKind `json:"kind"`
}

// Thumbnail describes one bounded thumbnail exported for an opaque media item ID.
type Thumbnail struct {
	AssetID    string `json:"assetId"`
	MediaType  string `json:"mediaType"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	SizeBytes  int    `json:"sizeBytes"`
	DataBase64 string `json:"dataBase64"`
}

// Result is the settled payload returned by a completed media library operation.
type Result struct {
	Operation Operation   `json:"operation"`
	Access    AccessLevel `json:"access,omitempty"`
	Items     []MediaItem `json:"items,omitempty"`
	Albums    []Album     `json:"albums,omitempty"`
	HasMore   bool        `json:"hasMore,omitempty"`
	Thumbnail *Thumbnail  `json:"thumbnail,omitempty"`
	Released  int         `json:"released,omitempty"`
}

var (
	assetIDPattern = regexp.MustCompile(`^media-[0-9a-f]{32}$`)
	albumIDPattern = regexp.MustCompile(`^album-[0-9a-f]{32}$`)
	jpegMagic      = []byte{0xff, 0xd8, 0xff}
	pngMagic       = []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
)

var photoMediaTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
	"image/heic": true,
	"image/heif": true,
}

var videoMediaTypes = map[string]bool{
	"video/mp4":       true,
	"video/webm":      true,
	"video/quicktime": true,
	"video/3gpp":      true,
}

var thumbnailMediaTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
}

var allowedRequestKeys = map[Operation]map[string]bool{
	PickMedia: {
		"operation":     true,
		"kind":          true,
		"maxItems":      true,
		"maxItemBytes":  true,
		"maxTotalBytes": true,
	},
	AccessStatus: {
		"operation": true,
		"kind":      true,
	},
	ListAlbums: {
		"operation": true,
		"kind":      true,
		"maxAlbums": true,
	},
	BrowseAlbum: {
		"operation": true,
		"albumId":   true,
		"kind":      true,
		"limit":     true,
		"offset":    true,
	},
	ReadThumbnail: {
		"operation":    true,
		"assetId":      true,
		"maxDimension": true,
		"maxBytes":     true,
	},
	Release: {
		"operation": true,
		"assetId":   true,
	},
}

var allowedResultKeys = map[Operation]map[string]bool{
	PickMedia: {
		"operation": true,
		"items":     true,
	},
	AccessStatus: {
		"operation": true,
		"access":    true,
	},
	ListAlbums: {
		"operation": true,
		"access":    true,
		"albums":    true,
	},
	BrowseAlbum: {
		"operation": true,
		"access":    true,
		"items":     true,
		"hasMore":   true,
	},
	ReadThumbnail: {
		"operation": true,
		"thumbnail": true,
	},
	Release: {
		"operation": true,
		"released":  true,
	},
}

//go:embed gofastr-native.extension.json GofastrMediaLibrary.java MediaLibraryPolicy.java
//go:embed GofastrMediaLibrary.swift MediaLibraryPolicy.swift
var assets embed.FS

// Definition returns the compiled media library service extension and its Go validators.
func Definition() extension.Definition {
	content, err := assets.ReadFile(extension.ManifestName)
	if err != nil {
		panic(err)
	}
	manifest, err := extension.ParseManifest(content)
	if err != nil {
		panic(err)
	}
	return extension.Definition{
		Manifest:        manifest,
		Assets:          assets,
		ValidateService: validateService,
		AcceptService:   acceptService,
	}
}

// ValidAssetID reports whether id is an opaque media asset identifier.
func ValidAssetID(id string) bool {
	return assetIDPattern.MatchString(id)
}

// ValidAlbumID reports whether id is an opaque album identifier.
func ValidAlbumID(id string) bool {
	return albumIDPattern.MatchString(id)
}

// ValidMediaKind reports whether kind is photo, video, or mixed.
func ValidMediaKind(kind MediaKind) bool {
	return kind == Photo || kind == Video || kind == Mixed
}

// ValidAccessLevel reports whether level is a recognized access status.
func ValidAccessLevel(level AccessLevel) bool {
	switch level {
	case AccessNone, AccessPartial, AccessFull, AccessDenied, AccessUnavailable:
		return true
	default:
		return false
	}
}

// AllowedMediaType reports whether mediaType is in the allowlist for kind.
func AllowedMediaType(kind MediaKind, mediaType string) bool {
	switch kind {
	case Photo:
		return photoMediaTypes[mediaType]
	case Video:
		return videoMediaTypes[mediaType]
	case Mixed:
		return photoMediaTypes[mediaType] || videoMediaTypes[mediaType]
	default:
		return false
	}
}

// Service validates req and encodes it as an extension.ServiceOperation.
func Service(req Request) (*extension.ServiceOperation, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	op := &extension.ServiceOperation{Name: Name, Payload: string(encoded)}
	if err := validateService(*op); err != nil {
		return nil, err
	}
	return op, nil
}

// DecodeResult strictly decodes a bounded media library service result.
func DecodeResult(raw string) (Result, error) {
	if !strings.HasPrefix(strings.TrimSpace(raw), "{") {
		return Result{}, errors.New("medialibrary: result must be a JSON object")
	}
	var res Result
	if err := extension.DecodeResult(raw, &res); err != nil {
		return Result{}, err
	}
	return res, nil
}

// Validate checks that req uses a supported operation, valid bounds, and no
// fields belonging to another operation.
func (req Request) Validate() error {
	switch req.Operation {
	case PickMedia:
		if !ValidMediaKind(req.Kind) {
			return errors.New("medialibrary: pick-media requires kind photo, video, or mixed")
		}
		if req.MaxItems < 1 || req.MaxItems > MaxItems {
			return fmt.Errorf("medialibrary: maxItems must be between 1 and %d", MaxItems)
		}
		if req.MaxItemBytes < 1 || req.MaxItemBytes > MaxItemBytes {
			return fmt.Errorf("medialibrary: maxItemBytes must be between 1 and %d", MaxItemBytes)
		}
		if req.MaxTotalBytes < req.MaxItemBytes || req.MaxTotalBytes > MaxTotalBytes {
			return fmt.Errorf("medialibrary: maxTotalBytes must be between maxItemBytes and %d", MaxTotalBytes)
		}
		if req.MaxAlbums != 0 || req.AlbumID != "" || req.Limit != 0 || req.Offset != 0 ||
			req.AssetID != "" || req.MaxDimension != 0 || req.MaxBytes != 0 {
			return errors.New("medialibrary: pick-media forbids album, pagination, thumbnail, and assetId fields")
		}
		return nil

	case AccessStatus:
		if !ValidMediaKind(req.Kind) {
			return errors.New("medialibrary: access-status requires kind photo, video, or mixed")
		}
		if req.MaxItems != 0 || req.MaxItemBytes != 0 || req.MaxTotalBytes != 0 ||
			req.MaxAlbums != 0 || req.AlbumID != "" || req.Limit != 0 || req.Offset != 0 ||
			req.AssetID != "" || req.MaxDimension != 0 || req.MaxBytes != 0 {
			return errors.New("medialibrary: access-status only accepts operation and kind")
		}
		return nil

	case ListAlbums:
		if !ValidMediaKind(req.Kind) {
			return errors.New("medialibrary: list-albums requires kind photo, video, or mixed")
		}
		if req.MaxAlbums < 1 || req.MaxAlbums > MaxAlbums {
			return fmt.Errorf("medialibrary: maxAlbums must be between 1 and %d", MaxAlbums)
		}
		if req.MaxItems != 0 || req.MaxItemBytes != 0 || req.MaxTotalBytes != 0 ||
			req.AlbumID != "" || req.Limit != 0 || req.Offset != 0 ||
			req.AssetID != "" || req.MaxDimension != 0 || req.MaxBytes != 0 {
			return errors.New("medialibrary: list-albums forbids pick, browse, thumbnail, and release fields")
		}
		return nil

	case BrowseAlbum:
		if !ValidAlbumID(req.AlbumID) {
			return errors.New("medialibrary: browse-album requires an opaque albumId")
		}
		if !ValidMediaKind(req.Kind) {
			return errors.New("medialibrary: browse-album requires kind photo, video, or mixed")
		}
		if req.Limit < 1 || req.Limit > MaxPageSize {
			return fmt.Errorf("medialibrary: limit must be between 1 and %d", MaxPageSize)
		}
		if req.Offset < 0 || req.Offset > MaxOffset {
			return fmt.Errorf("medialibrary: offset must be between 0 and %d", MaxOffset)
		}
		if req.MaxItems != 0 || req.MaxItemBytes != 0 || req.MaxTotalBytes != 0 ||
			req.MaxAlbums != 0 || req.AssetID != "" || req.MaxDimension != 0 || req.MaxBytes != 0 {
			return errors.New("medialibrary: browse-album forbids pick, list-albums, thumbnail, and assetId fields")
		}
		return nil

	case ReadThumbnail:
		if !ValidAssetID(req.AssetID) {
			return errors.New("medialibrary: thumbnail requires an opaque assetId")
		}
		if req.MaxDimension < MinThumbnailDimension || req.MaxDimension > MaxThumbnailDimension {
			return fmt.Errorf("medialibrary: maxDimension must be between %d and %d", MinThumbnailDimension, MaxThumbnailDimension)
		}
		if req.MaxBytes < 1 || req.MaxBytes > MaxThumbnailBytes {
			return fmt.Errorf("medialibrary: maxBytes must be between 1 and %d", MaxThumbnailBytes)
		}
		if req.Kind != "" || req.MaxItems != 0 || req.MaxItemBytes != 0 || req.MaxTotalBytes != 0 ||
			req.MaxAlbums != 0 || req.AlbumID != "" || req.Limit != 0 || req.Offset != 0 {
			return errors.New("medialibrary: thumbnail only accepts operation, assetId, maxDimension, and maxBytes")
		}
		return nil

	case Release:
		if req.AssetID != "" && !ValidAssetID(req.AssetID) {
			return errors.New("medialibrary: release assetId must be empty or an opaque asset ID")
		}
		if req.Kind != "" || req.MaxItems != 0 || req.MaxItemBytes != 0 || req.MaxTotalBytes != 0 ||
			req.MaxAlbums != 0 || req.AlbumID != "" || req.Limit != 0 || req.Offset != 0 ||
			req.MaxDimension != 0 || req.MaxBytes != 0 {
			return errors.New("medialibrary: release only accepts operation and optional assetId")
		}
		return nil

	default:
		return fmt.Errorf("medialibrary: unsupported operation %q", req.Operation)
	}
}

// Accept validates res against req's operation, bounds, MIME allowlists, and
// opaque identifier rules.
func (req Request) Accept(res Result) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if res.Operation != req.Operation {
		return fmt.Errorf("medialibrary: result operation %q does not match request %q", res.Operation, req.Operation)
	}
	switch req.Operation {
	case PickMedia:
		if res.Access != "" || len(res.Albums) > 0 || res.HasMore || res.Thumbnail != nil || res.Released != 0 {
			return errors.New("medialibrary: pick-media result contains forbidden fields")
		}
		if len(res.Items) < 1 || len(res.Items) > req.MaxItems {
			return fmt.Errorf("medialibrary: pick-media must return between 1 and %d items", req.MaxItems)
		}
		seen := make(map[string]bool, len(res.Items))
		var total int64
		for _, item := range res.Items {
			if err := validateMediaItem(item, req.Kind, true, req.MaxItemBytes); err != nil {
				return err
			}
			if seen[item.ID] {
				return errors.New("medialibrary: duplicate asset ID in pick-media result")
			}
			seen[item.ID] = true
			if item.SizeBytes > req.MaxTotalBytes-total {
				return errors.New("medialibrary: pick-media items exceed maxTotalBytes")
			}
			total += item.SizeBytes
		}
		return nil

	case AccessStatus:
		if len(res.Items) > 0 || len(res.Albums) > 0 || res.HasMore || res.Thumbnail != nil || res.Released != 0 {
			return errors.New("medialibrary: access-status result contains forbidden fields")
		}
		if !ValidAccessLevel(res.Access) {
			return fmt.Errorf("medialibrary: invalid access level %q", res.Access)
		}
		return nil

	case ListAlbums:
		if len(res.Items) > 0 || res.HasMore || res.Thumbnail != nil || res.Released != 0 {
			return errors.New("medialibrary: list-albums result contains forbidden fields")
		}
		if res.Access != AccessFull && res.Access != AccessPartial {
			return fmt.Errorf("medialibrary: list-albums completed result requires full or partial access, got %q", res.Access)
		}
		if len(res.Albums) > req.MaxAlbums {
			return fmt.Errorf("medialibrary: list-albums returned more than %d albums", req.MaxAlbums)
		}
		seen := make(map[string]bool, len(res.Albums))
		for _, album := range res.Albums {
			if err := validateAlbum(album, req.Kind); err != nil {
				return err
			}
			if seen[album.ID] {
				return errors.New("medialibrary: duplicate album ID in list-albums result")
			}
			seen[album.ID] = true
		}
		return nil

	case BrowseAlbum:
		if len(res.Albums) > 0 || res.Thumbnail != nil || res.Released != 0 {
			return errors.New("medialibrary: browse-album result contains forbidden fields")
		}
		if res.Access != AccessFull && res.Access != AccessPartial {
			return fmt.Errorf("medialibrary: browse-album completed result requires full or partial access, got %q", res.Access)
		}
		if len(res.Items) > req.Limit {
			return fmt.Errorf("medialibrary: browse-album returned more than %d items", req.Limit)
		}
		if len(res.Items) == 0 && res.HasMore {
			return errors.New("medialibrary: browse-album cannot report hasMore with zero items")
		}
		seen := make(map[string]bool, len(res.Items))
		for _, item := range res.Items {
			if err := validateMediaItem(item, req.Kind, false, 0); err != nil {
				return err
			}
			if seen[item.ID] {
				return errors.New("medialibrary: duplicate asset ID in browse-album result")
			}
			seen[item.ID] = true
		}
		return nil

	case ReadThumbnail:
		if res.Access != "" || len(res.Items) > 0 || len(res.Albums) > 0 || res.HasMore || res.Released != 0 {
			return errors.New("medialibrary: thumbnail result contains forbidden fields")
		}
		if res.Thumbnail == nil {
			return errors.New("medialibrary: thumbnail result requires thumbnail payload")
		}
		return validateThumbnail(*res.Thumbnail, req)

	case Release:
		if res.Access != "" || len(res.Items) > 0 || len(res.Albums) > 0 || res.HasMore || res.Thumbnail != nil {
			return errors.New("medialibrary: release result contains forbidden fields")
		}
		if res.Released < 0 {
			return errors.New("medialibrary: released count must be non-negative")
		}
		if req.AssetID != "" && res.Released > 1 {
			return errors.New("medialibrary: releasing one asset cannot report more than 1 released")
		}
		return nil

	default:
		return fmt.Errorf("medialibrary: unsupported operation %q", req.Operation)
	}
}

func validateService(operation extension.ServiceOperation) error {
	if operation.Name != Name {
		return fmt.Errorf("medialibrary: unexpected extension name %q", operation.Name)
	}
	if !strings.HasPrefix(strings.TrimSpace(operation.Payload), "{") {
		return errors.New("medialibrary: request payload must be a JSON object")
	}
	var req Request
	if err := extension.Decode(operation.Payload, &req); err != nil {
		return err
	}
	if err := checkAllowedKeys(operation.Payload, allowedRequestKeys[req.Operation]); err != nil {
		return err
	}
	return req.Validate()
}

func acceptService(operation extension.ServiceOperation, raw string) error {
	if operation.Name != Name {
		return fmt.Errorf("medialibrary: unexpected extension name %q", operation.Name)
	}
	if !strings.HasPrefix(strings.TrimSpace(operation.Payload), "{") {
		return errors.New("medialibrary: request payload must be a JSON object")
	}
	var req Request
	if err := extension.Decode(operation.Payload, &req); err != nil {
		return err
	}
	if err := checkAllowedKeys(operation.Payload, allowedRequestKeys[req.Operation]); err != nil {
		return err
	}
	if err := req.Validate(); err != nil {
		return err
	}
	res, err := DecodeResult(raw)
	if err != nil {
		return err
	}
	if err := checkAllowedKeys(raw, allowedResultKeys[req.Operation]); err != nil {
		return err
	}
	return req.Accept(res)
}

func checkAllowedKeys(payload string, allowed map[string]bool) error {
	if len(allowed) == 0 {
		return errors.New("medialibrary: unknown operation")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &fields); err != nil {
		return err
	}
	for key := range fields {
		if !allowed[key] {
			return fmt.Errorf("medialibrary: field %q is forbidden for this operation", key)
		}
	}
	return nil
}

func validateMediaItem(item MediaItem, requestedKind MediaKind, staged bool, maxItemBytes int64) error {
	if !ValidAssetID(item.ID) {
		return errors.New("medialibrary: item ID must be an opaque media-<32hex> identifier")
	}
	if !validName(item.Name) {
		return errors.New("medialibrary: invalid item name")
	}
	if item.Kind != Photo && item.Kind != Video {
		return errors.New("medialibrary: item kind must be photo or video")
	}
	if requestedKind != Mixed && item.Kind != requestedKind {
		return fmt.Errorf("medialibrary: item kind %q does not match requested kind %q", item.Kind, requestedKind)
	}
	if !AllowedMediaType(item.Kind, item.MediaType) {
		return fmt.Errorf("medialibrary: disallowed mediaType %q for kind %q", item.MediaType, item.Kind)
	}
	if staged {
		if item.SizeBytes < 1 || item.SizeBytes > maxItemBytes {
			return errors.New("medialibrary: staged item sizeBytes is out of bounds")
		}
	} else if item.SizeBytes < 0 {
		return errors.New("medialibrary: item sizeBytes must be non-negative")
	}
	if item.Width < 0 || item.Height < 0 {
		return errors.New("medialibrary: item dimensions must be non-negative")
	}
	if item.DurationMillis < 0 {
		return errors.New("medialibrary: item durationMillis must be non-negative")
	}
	if item.Kind == Photo && item.DurationMillis != 0 {
		return errors.New("medialibrary: photo items must not carry durationMillis")
	}
	if item.CreatedAtMillis < 0 {
		return errors.New("medialibrary: item createdAtMillis must be non-negative")
	}
	return nil
}

func validateAlbum(album Album, requestedKind MediaKind) error {
	if !ValidAlbumID(album.ID) {
		return errors.New("medialibrary: album ID must be an opaque album-<32hex> identifier")
	}
	if !validTitle(album.Title) {
		return errors.New("medialibrary: invalid album title")
	}
	if album.ItemCount < 0 {
		return errors.New("medialibrary: album itemCount must be non-negative")
	}
	if !ValidMediaKind(album.Kind) {
		return errors.New("medialibrary: invalid album kind")
	}
	if requestedKind != Mixed && album.Kind != requestedKind {
		return fmt.Errorf("medialibrary: album kind %q does not match requested kind %q", album.Kind, requestedKind)
	}
	return nil
}

func validateThumbnail(thumb Thumbnail, req Request) error {
	if thumb.AssetID != req.AssetID {
		return errors.New("medialibrary: thumbnail assetId does not match request")
	}
	if !thumbnailMediaTypes[thumb.MediaType] {
		return fmt.Errorf("medialibrary: disallowed thumbnail mediaType %q", thumb.MediaType)
	}
	if thumb.Width < 1 || thumb.Width > req.MaxDimension || thumb.Height < 1 || thumb.Height > req.MaxDimension {
		return errors.New("medialibrary: thumbnail dimensions are out of bounds")
	}
	if thumb.SizeBytes < 1 || thumb.SizeBytes > req.MaxBytes {
		return errors.New("medialibrary: thumbnail sizeBytes is out of bounds")
	}
	if thumb.DataBase64 == "" || strings.ContainsAny(thumb.DataBase64, "\r\n \t") {
		return errors.New("medialibrary: thumbnail dataBase64 must be non-empty single-line base64")
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(thumb.DataBase64)
	if err != nil {
		return errors.New("medialibrary: invalid thumbnail base64 payload")
	}
	if len(decoded) != thumb.SizeBytes || len(decoded) > req.MaxBytes {
		return errors.New("medialibrary: decoded thumbnail size does not match sizeBytes or exceeds maxBytes")
	}
	switch thumb.MediaType {
	case "image/jpeg":
		if !bytes.HasPrefix(decoded, jpegMagic) {
			return errors.New("medialibrary: jpeg thumbnail bytes failed header check")
		}
	case "image/png":
		if !bytes.HasPrefix(decoded, pngMagic) {
			return errors.New("medialibrary: png thumbnail bytes failed header check")
		}
	}
	return nil
}

func validName(name string) bool {
	if name == "" || strings.TrimSpace(name) == "" || name == "." || name == ".." {
		return false
	}
	if !uitext.Plain(name, MaxNameBytes) {
		return false
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "://") || strings.Contains(name, "..") {
		return false
	}
	return true
}

func validTitle(title string) bool {
	if title == "" || strings.TrimSpace(title) == "" {
		return false
	}
	if !uitext.Plain(title, MaxTitleBytes) {
		return false
	}
	if strings.ContainsAny(title, `/\`) || strings.Contains(title, "://") || strings.Contains(title, "..") {
		return false
	}
	return true
}
