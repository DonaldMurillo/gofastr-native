package photos

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image/jpeg"
	"image/png"
	"io"
	"path/filepath"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// MediaKind identifies a supported media category for multi-item media picking.
type MediaKind string

const (
	MediaPhoto MediaKind = "photo"
	MediaVideo MediaKind = "video"
)

const (
	// MaxMediaItems is the largest selection supported by MediaPickRequest.
	MaxMediaItems = 10
	// MaxMediaItemBytes is the largest per-item byte budget accepted by MediaPickRequest.
	MaxMediaItemBytes int64 = 64 << 20
	// MaxMediaTotalBytes is the largest combined byte budget accepted by MediaPickRequest.
	MaxMediaTotalBytes int64 = 256 << 20
	// MaxMediaDimension is the upper bound for reported photo or video pixel dimensions.
	MaxMediaDimension = 16384
	// MaxMediaDurationMillis is the upper bound for reported video duration (24 hours).
	MaxMediaDurationMillis int64 = 24 * 60 * 60 * 1000
)

// MediaPickRequest asks a renderer for one or more bounded photos and/or videos
// delivered as ordered private streamed snapshots, never OS paths or gallery URIs.
type MediaPickRequest struct {
	Title             string      `json:"title"`
	Kinds             []MediaKind `json:"kinds"`
	MaxItems          int         `json:"maxItems"`
	MaxItemBytes      int64       `json:"maxItemBytes"`
	MaxTotalBytes     int64       `json:"maxTotalBytes"`
	MaxImageDimension int         `json:"maxImageDimension,omitempty"`
}

// MediaItem describes one picked photo or video and owns its private streamed
// snapshot handle in Go after settlement.
type MediaItem struct {
	Kind           MediaKind     `json:"kind"`
	Handle         *files.Handle `json:"-"`
	Name           string        `json:"name"`
	MediaType      string        `json:"mediaType"`
	Size           int64         `json:"size"`
	Width          int           `json:"width,omitempty"`
	Height         int           `json:"height,omitempty"`
	DurationMillis int64         `json:"durationMillis,omitempty"`
}

// MediaPickResult holds the ordered media items returned by a completed pick-media task.
type MediaPickResult struct {
	Items []MediaItem `json:"items"`
}

// AllowsKind reports whether request allows the given media kind.
func (request MediaPickRequest) AllowsKind(kind MediaKind) bool {
	for _, allowed := range request.Kinds {
		if allowed == kind {
			return true
		}
	}
	return false
}

// Validate checks the title, media kind allowlist, item count, byte budgets, and image dimension cap.
func (request MediaPickRequest) Validate() error {
	if strings.TrimSpace(request.Title) == "" || !uitext.Plain(request.Title, 200) {
		return errors.New("photos: invalid media picker title")
	}
	if len(request.Kinds) == 0 || len(request.Kinds) > 2 {
		return errors.New("photos: choose photo, video, or both media kinds")
	}
	seen := make(map[MediaKind]bool, len(request.Kinds))
	for _, kind := range request.Kinds {
		if (kind != MediaPhoto && kind != MediaVideo) || seen[kind] {
			return errors.New("photos: invalid or duplicate media kind")
		}
		seen[kind] = true
	}
	if request.MaxItems < 1 || request.MaxItems > MaxMediaItems ||
		request.MaxItemBytes < 1 || request.MaxItemBytes > MaxMediaItemBytes ||
		request.MaxTotalBytes < request.MaxItemBytes || request.MaxTotalBytes > MaxMediaTotalBytes {
		return errors.New("photos: invalid media picker limits")
	}
	if request.MaxImageDimension < 0 || request.MaxImageDimension > MaxDimension {
		return errors.New("photos: invalid max image dimension")
	}
	if request.MaxImageDimension > 0 && !seen[MediaPhoto] {
		return errors.New("photos: max image dimension requires photo media kind")
	}
	return nil
}

// AcceptFile checks one streamed item's filename and media type against the request
// before the file bridge opens a private scratch snapshot.
func (request MediaPickRequest) AcceptFile(name, mediaType string) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if err := validatePlainMediaName(name); err != nil {
		return err
	}
	kind, ok := mediaKindForType(mediaType)
	if !ok || !request.AllowsKind(kind) {
		return errors.New("photos: media type is not allowed by this request")
	}
	if !mediaExtensionMatches(name, mediaType) {
		return errors.New("photos: filename extension does not match media type")
	}
	return nil
}

// Validate checks one picked media item's metadata fields (excluding the streamed handle).
func (item MediaItem) Validate() error {
	if item.Kind != MediaPhoto && item.Kind != MediaVideo {
		return errors.New("photos: invalid media item kind")
	}
	if err := validatePlainMediaName(item.Name); err != nil {
		return err
	}
	kind, ok := mediaKindForType(item.MediaType)
	if !ok || kind != item.Kind {
		return errors.New("photos: media type does not match media kind")
	}
	if !mediaExtensionMatches(item.Name, item.MediaType) {
		return errors.New("photos: filename extension does not match media type")
	}
	if item.Size < 1 || item.Size > MaxMediaItemBytes {
		return errors.New("photos: media item size is out of bounds")
	}
	if item.Width < 0 || item.Height < 0 || (item.Width == 0) != (item.Height == 0) ||
		item.Width > MaxMediaDimension || item.Height > MaxMediaDimension {
		return errors.New("photos: media item dimensions are invalid")
	}
	if item.DurationMillis < 0 || item.DurationMillis > MaxMediaDurationMillis {
		return errors.New("photos: media item duration is out of bounds")
	}
	if item.Kind == MediaPhoto && item.DurationMillis != 0 {
		return errors.New("photos: photos cannot report a video duration")
	}
	return nil
}

// Validate checks the item count, per-item metadata, and combined byte cap of a result.
func (result MediaPickResult) Validate() error {
	if len(result.Items) < 1 || len(result.Items) > MaxMediaItems {
		return errors.New("photos: media pick result item count is out of bounds")
	}
	var total int64
	for _, item := range result.Items {
		if err := item.Validate(); err != nil {
			return err
		}
		if item.Size > MaxMediaTotalBytes-total {
			return errors.New("photos: combined media size exceeds limit")
		}
		total += item.Size
	}
	return nil
}

// AcceptMetadata verifies that result metadata satisfies the request bounds before
// streamed handles are attached.
func (request MediaPickRequest) AcceptMetadata(result MediaPickResult) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if err := result.Validate(); err != nil {
		return err
	}
	if len(result.Items) > request.MaxItems {
		return errors.New("photos: too many media items returned")
	}
	var total int64
	for _, item := range result.Items {
		if !request.AllowsKind(item.Kind) {
			return errors.New("photos: media kind is not allowed by this request")
		}
		if item.Size > request.MaxItemBytes {
			return errors.New("photos: media item exceeds per-item byte limit")
		}
		if item.Size > request.MaxTotalBytes-total {
			return errors.New("photos: combined media size exceeds total byte limit")
		}
		if item.Kind == MediaPhoto && request.MaxImageDimension > 0 && item.Width > 0 &&
			(item.Width > request.MaxImageDimension || item.Height > request.MaxImageDimension) {
			return errors.New("photos: photo dimensions exceed maxImageDimension")
		}
		total += item.Size
	}
	return nil
}

// Accept verifies result metadata, attached streamed handles, container magic bytes,
// and image dimension caps when MaxImageDimension is requested.
func (request MediaPickRequest) Accept(result MediaPickResult) error {
	if err := request.AcceptMetadata(result); err != nil {
		return err
	}
	for _, item := range result.Items {
		if item.Handle == nil {
			return errors.New("photos: media item is missing its streamed handle")
		}
		info := item.Handle.Info()
		if info.Name != item.Name || info.MediaType != item.MediaType || info.Size != item.Size {
			return errors.New("photos: media item metadata does not match streamed file")
		}
		if err := verifyStreamedMedia(item, request.MaxImageDimension); err != nil {
			return err
		}
	}
	return nil
}

func verifyStreamedMedia(item MediaItem, maxImageDimension int) error {
	reader, err := item.Handle.Open()
	if err != nil {
		return errors.New("photos: could not read streamed media item")
	}
	defer reader.Close()
	var header [32]byte
	n, err := io.ReadFull(reader, header[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return errors.New("photos: could not read streamed media header")
	}
	if !matchesMediaSignature(header[:n], item.MediaType) {
		return errors.New("photos: streamed media content does not match its declared media type")
	}
	if item.Kind == MediaPhoto && maxImageDimension > 0 {
		w, h, err := decodePhotoDimensions(item.Handle, item.MediaType)
		if err != nil || w < 1 || h < 1 || w > maxImageDimension || h > maxImageDimension {
			return errors.New("photos: streamed photo dimensions are invalid or exceed maxImageDimension")
		}
		if item.Width > 0 && (item.Width != w || item.Height != h) {
			return errors.New("photos: reported photo dimensions do not match streamed image")
		}
	}
	return nil
}

func decodePhotoDimensions(handle *files.Handle, mediaType string) (int, int, error) {
	reader, err := handle.Open()
	if err != nil {
		return 0, 0, err
	}
	defer reader.Close()
	switch mediaType {
	case "image/jpeg":
		cfg, err := jpeg.DecodeConfig(reader)
		return cfg.Width, cfg.Height, err
	case "image/png":
		cfg, err := png.DecodeConfig(reader)
		return cfg.Width, cfg.Height, err
	case "image/webp":
		var buf [32]byte
		n, err := io.ReadFull(reader, buf[:])
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return 0, 0, err
		}
		return parseWebPDimensions(buf[:n])
	default:
		return 0, 0, errors.New("photos: unsupported photo media type")
	}
}

func parseWebPDimensions(b []byte) (int, int, error) {
	if len(b) < 20 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return 0, 0, errors.New("photos: invalid WebP header")
	}
	switch string(b[12:16]) {
	case "VP8X":
		if len(b) < 30 {
			return 0, 0, errors.New("photos: truncated WebP VP8X header")
		}
		w := 1 + (int(b[24]) | (int(b[25]) << 8) | (int(b[26]) << 16))
		h := 1 + (int(b[27]) | (int(b[28]) << 8) | (int(b[29]) << 16))
		return w, h, nil
	case "VP8L":
		if len(b) < 25 || b[20] != 0x2f {
			return 0, 0, errors.New("photos: truncated WebP VP8L header")
		}
		bits := binary.LittleEndian.Uint32(b[21:25])
		w := int(bits&0x3fff) + 1
		h := int((bits>>14)&0x3fff) + 1
		return w, h, nil
	case "VP8 ":
		if len(b) < 30 || b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return 0, 0, errors.New("photos: invalid WebP VP8 header")
		}
		w := int(binary.LittleEndian.Uint16(b[26:28]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(b[28:30]) & 0x3fff)
		return w, h, nil
	default:
		return 0, 0, errors.New("photos: unknown WebP chunk")
	}
}

func validatePlainMediaName(name string) error {
	if err := validateSaveName(name); err != nil {
		return errors.New("photos: a plain media filename is required")
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" || strings.HasPrefix(stem, ".") {
		return errors.New("photos: a plain media filename is required")
	}
	return nil
}

func mediaKindForType(mediaType string) (MediaKind, bool) {
	switch mediaType {
	case "image/jpeg", "image/png", "image/webp":
		return MediaPhoto, true
	case "video/mp4", "video/quicktime", "video/webm":
		return MediaVideo, true
	default:
		return "", false
	}
}

func mediaExtensionMatches(name, mediaType string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	switch mediaType {
	case "image/jpeg":
		return ext == ".jpg" || ext == ".jpeg"
	case "image/png":
		return ext == ".png"
	case "image/webp":
		return ext == ".webp"
	case "video/mp4":
		return ext == ".mp4" || ext == ".m4v"
	case "video/quicktime":
		return ext == ".mov" || ext == ".qt"
	case "video/webm":
		return ext == ".webm"
	default:
		return false
	}
}

func matchesMediaSignature(header []byte, mediaType string) bool {
	switch mediaType {
	case "image/jpeg":
		return len(header) >= 3 && header[0] == 0xFF && header[1] == 0xD8 && header[2] == 0xFF
	case "image/png":
		return len(header) >= 8 && bytes.Equal(header[:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A})
	case "image/webp":
		return len(header) >= 12 && string(header[0:4]) == "RIFF" && string(header[8:12]) == "WEBP"
	case "video/mp4":
		if !isISOFTYP(header) {
			return false
		}
		return string(header[8:12]) != "qt  "
	case "video/quicktime":
		return isISOFTYP(header) && string(header[8:12]) == "qt  "
	case "video/webm":
		return len(header) >= 4 && header[0] == 0x1A && header[1] == 0x45 && header[2] == 0xDF && header[3] == 0xA3
	default:
		return false
	}
}

func isISOFTYP(header []byte) bool {
	if len(header) < 12 || string(header[4:8]) != "ftyp" {
		return false
	}
	boxSize := binary.BigEndian.Uint32(header[0:4])
	if boxSize != 1 && boxSize < 12 {
		return false
	}
	for _, b := range header[8:12] {
		if b < 0x20 || b > 0x7E {
			return false
		}
	}
	return true
}
