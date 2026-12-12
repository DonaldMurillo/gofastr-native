// Package offlinemaps provides a compiled service extension for bounded
// offline raster map tile packs.
//
// Register Definition with nativeui.NewWithExtensions and issue requests with
// Service in nativeui.ServiceRequest.Extension. Completed results arrive in the
// route's Services continuation as ServiceResult.Extension and decode with
// DecodeResult.
package offlinemaps

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

//go:embed gofastr-native.extension.json GofastrOfflineMaps.java OfflineMapsPolicy.java
var assets embed.FS

// Name is the compiled service extension identity and capability.
const Name = "gofastr.offlinemaps/v1"

// Bounds and safety limits enforced by both Go policy and the Android adapter.
const (
	MaxPacks            = 8
	MaxTilesPerPack     = 512
	MaxPackBytes        = 32 << 20
	MaxTileBytes        = 256 << 10
	MaxZoom             = 18
	MaxNameBytes        = 96
	MaxTemplateBytes    = 512
	MaxAttributionBytes = 128
	MaxLatitude         = 85.0511
	maxSweptTempCount   = 1024
)

var packIDPattern = regexp.MustCompile(`^mappack-[0-9a-f]{32}$`)

// Operation selects which offline tile-pack action to perform.
type Operation string

const (
	Download Operation = "download"
	List     Operation = "list"
	Status   Operation = "status"
	Delete   Operation = "delete"
	Clear    Operation = "clear"
)

// Bounds defines a Web Mercator geographic bounding box in degrees.
type Bounds struct {
	South float64 `json:"south"`
	West  float64 `json:"west"`
	North float64 `json:"north"`
	East  float64 `json:"east"`
}

// UnmarshalJSON requires all four bounding-box coordinates, including zeros.
func (b *Bounds) UnmarshalJSON(data []byte) error {
	var raw struct {
		South *float64 `json:"south"`
		West  *float64 `json:"west"`
		North *float64 `json:"north"`
		East  *float64 `json:"east"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&raw); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("offlinemaps: trailing bounds content")
	}
	if raw.South == nil || raw.West == nil || raw.North == nil || raw.East == nil {
		return errors.New("offlinemaps: bounds require south, west, north, and east")
	}
	*b = Bounds{
		South: *raw.South,
		West:  *raw.West,
		North: *raw.North,
		East:  *raw.East,
	}
	return nil
}

// Validate checks that bounds are finite and within Web Mercator limits.
func (b Bounds) Validate() error {
	if !finite(b.South) || !finite(b.West) || !finite(b.North) || !finite(b.East) {
		return errors.New("offlinemaps: bounds coordinates must be finite")
	}
	if b.South < -MaxLatitude || b.North > MaxLatitude || b.South > b.North {
		return errors.New("offlinemaps: latitude bounds must satisfy -85.0511 <= south <= north <= 85.0511")
	}
	if b.West < -180 || b.East > 180 || b.West > b.East {
		return errors.New("offlinemaps: longitude bounds must satisfy -180 <= west <= east <= 180")
	}
	return nil
}

// Request asks the offline maps service to download, inspect, or remove packs.
type Request struct {
	Operation    Operation `json:"operation"`
	PackID       string    `json:"packId,omitempty"`
	Name         string    `json:"name,omitempty"`
	TileTemplate string    `json:"tileTemplate,omitempty"`
	Attribution  string    `json:"attribution,omitempty"`
	Bounds       *Bounds   `json:"bounds,omitempty"`
	MinZoom      int       `json:"minZoom,omitempty"`
	MaxZoom      int       `json:"maxZoom,omitempty"`
	MaxBytes     int64     `json:"maxBytes,omitempty"`
	AllowMetered bool      `json:"allowMetered,omitempty"`
}

// Pack describes one stored offline raster tile pack without raw OS paths.
type Pack struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Attribution     string `json:"attribution"`
	Bounds          Bounds `json:"bounds"`
	MinZoom         int    `json:"minZoom"`
	MaxZoom         int    `json:"maxZoom"`
	TileCount       int    `json:"tileCount"`
	BytesStored     int64  `json:"bytesStored"`
	Complete        bool   `json:"complete"`
	CreatedAtMillis int64  `json:"createdAtMillis"`
}

// Result is the typed payload returned by a completed offline maps operation.
type Result struct {
	Operation        Operation `json:"operation"`
	Pack             *Pack     `json:"pack,omitempty"`
	Packs            []Pack    `json:"packs,omitempty"`
	TotalBytesStored int64     `json:"totalBytesStored,omitempty"`
	PackID           string    `json:"packId,omitempty"`
	Found            bool      `json:"found,omitempty"`
	Deleted          bool      `json:"deleted,omitempty"`
	DeletedCount     int       `json:"deletedCount,omitempty"`
	SweptTempCount   int       `json:"sweptTempCount,omitempty"`
}

// ValidPackID reports whether id matches the opaque offline pack ID format.
func ValidPackID(id string) bool {
	return packIDPattern.MatchString(id)
}

// TileCount computes the deterministic Slippy Map (Web Mercator) raster tile
// count for bounds across zoom levels [minZoom, maxZoom] and enforces
// 1 <= count <= MaxTilesPerPack.
func TileCount(bounds Bounds, minZoom, maxZoom int) (int, error) {
	if err := bounds.Validate(); err != nil {
		return 0, err
	}
	if minZoom < 0 || maxZoom < minZoom || maxZoom > MaxZoom {
		return 0, fmt.Errorf("offlinemaps: zoom range must satisfy 0 <= minZoom <= maxZoom <= %d", MaxZoom)
	}
	var total int64
	for z := minZoom; z <= maxZoom; z++ {
		xMin := lonToTileX(bounds.West, z)
		xMax := lonToTileX(bounds.East, z)
		yMin := latToTileY(bounds.North, z)
		yMax := latToTileY(bounds.South, z)
		if xMax < xMin || yMax < yMin {
			return 0, errors.New("offlinemaps: invalid tile range")
		}
		total += int64(xMax-xMin+1) * int64(yMax-yMin+1)
	}
	if total < 1 || total > MaxTilesPerPack {
		return 0, fmt.Errorf("offlinemaps: tile count %d exceeds limit %d", total, MaxTilesPerPack)
	}
	return int(total), nil
}

func lonToTileX(lon float64, zoom int) int {
	n := 1 << zoom
	raw := math.Floor(((lon + 180.0) / 360.0) * float64(n))
	return clampTile(raw, n)
}

func latToTileY(lat float64, zoom int) int {
	n := 1 << zoom
	rad := lat * math.Pi / 180.0
	sin := math.Sin(rad)
	mercY := 0.5 - math.Log((1.0+sin)/(1.0-sin))/(4.0*math.Pi)
	raw := math.Floor(mercY * float64(n))
	return clampTile(raw, n)
}

func clampTile(raw float64, n int) int {
	if raw < 0 {
		return 0
	}
	if raw >= float64(n) {
		return n - 1
	}
	return int(raw)
}

// Validate checks that req is well-formed for its Operation and contains no
// forbidden fields.
func (req Request) Validate() error {
	switch req.Operation {
	case Download:
		if req.PackID != "" {
			return errors.New("offlinemaps: download does not accept packId")
		}
		if !plainText(req.Name, MaxNameBytes) {
			return errors.New("offlinemaps: download requires a plain UTF-8 name of 1 to 96 bytes")
		}
		if err := validateTileTemplate(req.TileTemplate); err != nil {
			return err
		}
		if !plainText(req.Attribution, MaxAttributionBytes) {
			return errors.New("offlinemaps: download requires plain UTF-8 attribution of 1 to 128 bytes")
		}
		if req.Bounds == nil {
			return errors.New("offlinemaps: download requires bounds")
		}
		if _, err := TileCount(*req.Bounds, req.MinZoom, req.MaxZoom); err != nil {
			return err
		}
		if req.MaxBytes < 1 || req.MaxBytes > MaxPackBytes {
			return fmt.Errorf("offlinemaps: maxBytes must be between 1 and %d", MaxPackBytes)
		}
		return nil
	case List, Clear:
		if req.PackID != "" || req.hasDownloadFields() {
			return fmt.Errorf("offlinemaps: %s accepts no extra fields", req.Operation)
		}
		return nil
	case Status, Delete:
		if !ValidPackID(req.PackID) {
			return fmt.Errorf("offlinemaps: %s requires a valid packId", req.Operation)
		}
		if req.hasDownloadFields() {
			return fmt.Errorf("offlinemaps: %s accepts only packId", req.Operation)
		}
		return nil
	default:
		return fmt.Errorf("offlinemaps: unsupported operation %q", req.Operation)
	}
}

func (req Request) hasDownloadFields() bool {
	return req.Name != "" || req.TileTemplate != "" || req.Attribution != "" ||
		req.Bounds != nil || req.MinZoom != 0 || req.MaxZoom != 0 ||
		req.MaxBytes != 0 || req.AllowMetered
}

type wireRequest struct {
	Operation    Operation `json:"operation"`
	PackID       *string   `json:"packId,omitempty"`
	Name         *string   `json:"name,omitempty"`
	TileTemplate *string   `json:"tileTemplate,omitempty"`
	Attribution  *string   `json:"attribution,omitempty"`
	Bounds       *Bounds   `json:"bounds,omitempty"`
	MinZoom      *int      `json:"minZoom,omitempty"`
	MaxZoom      *int      `json:"maxZoom,omitempty"`
	MaxBytes     *int64    `json:"maxBytes,omitempty"`
	AllowMetered *bool     `json:"allowMetered,omitempty"`
}

func (w wireRequest) toRequest() (Request, error) {
	switch w.Operation {
	case Download:
		if w.PackID != nil {
			return Request{}, errors.New("offlinemaps: download does not accept packId")
		}
		if w.Name == nil || w.TileTemplate == nil || w.Attribution == nil ||
			w.Bounds == nil || w.MinZoom == nil || w.MaxZoom == nil || w.MaxBytes == nil {
			return Request{}, errors.New("offlinemaps: download requires name, tileTemplate, attribution, bounds, minZoom, maxZoom, and maxBytes")
		}
		allowMetered := false
		if w.AllowMetered != nil {
			allowMetered = *w.AllowMetered
		}
		bounds := *w.Bounds
		req := Request{
			Operation:    Download,
			Name:         *w.Name,
			TileTemplate: *w.TileTemplate,
			Attribution:  *w.Attribution,
			Bounds:       &bounds,
			MinZoom:      *w.MinZoom,
			MaxZoom:      *w.MaxZoom,
			MaxBytes:     *w.MaxBytes,
			AllowMetered: allowMetered,
		}
		return req, req.Validate()
	case List, Clear:
		if w.PackID != nil || w.hasDownloadPointers() {
			return Request{}, fmt.Errorf("offlinemaps: %s accepts no extra fields", w.Operation)
		}
		return Request{Operation: w.Operation}, nil
	case Status, Delete:
		if w.PackID == nil || w.hasDownloadPointers() {
			return Request{}, fmt.Errorf("offlinemaps: %s requires only packId", w.Operation)
		}
		req := Request{Operation: w.Operation, PackID: *w.PackID}
		return req, req.Validate()
	default:
		return Request{}, fmt.Errorf("offlinemaps: unsupported operation %q", w.Operation)
	}
}

func (w wireRequest) hasDownloadPointers() bool {
	return w.Name != nil || w.TileTemplate != nil || w.Attribution != nil ||
		w.Bounds != nil || w.MinZoom != nil || w.MaxZoom != nil ||
		w.MaxBytes != nil || w.AllowMetered != nil
}

// Service validates req and encodes it for nativeui.ServiceRequest.Extension.
func Service(req Request) (*extension.ServiceOperation, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	var wire wireRequest
	wire.Operation = req.Operation
	switch req.Operation {
	case Download:
		name := req.Name
		tileTemplate := req.TileTemplate
		attribution := req.Attribution
		bounds := *req.Bounds
		minZoom := req.MinZoom
		maxZoom := req.MaxZoom
		maxBytes := req.MaxBytes
		wire.Name = &name
		wire.TileTemplate = &tileTemplate
		wire.Attribution = &attribution
		wire.Bounds = &bounds
		wire.MinZoom = &minZoom
		wire.MaxZoom = &maxZoom
		wire.MaxBytes = &maxBytes
		if req.AllowMetered {
			allow := true
			wire.AllowMetered = &allow
		}
	case Status, Delete:
		packID := req.PackID
		wire.PackID = &packID
	}
	payload, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}
	if len(payload) > extension.MaxPayload {
		return nil, errors.New("offlinemaps: request exceeds service payload limit")
	}
	return &extension.ServiceOperation{Name: Name, Payload: string(payload)}, nil
}

type wirePack struct {
	ID              *string `json:"id"`
	Name            *string `json:"name"`
	Attribution     *string `json:"attribution"`
	Bounds          *Bounds `json:"bounds"`
	MinZoom         *int    `json:"minZoom"`
	MaxZoom         *int    `json:"maxZoom"`
	TileCount       *int    `json:"tileCount"`
	BytesStored     *int64  `json:"bytesStored"`
	Complete        *bool   `json:"complete"`
	CreatedAtMillis *int64  `json:"createdAtMillis"`
}

func (w wirePack) toPack() (Pack, error) {
	if w.ID == nil || w.Name == nil || w.Attribution == nil || w.Bounds == nil ||
		w.MinZoom == nil || w.MaxZoom == nil || w.TileCount == nil ||
		w.BytesStored == nil || w.Complete == nil || w.CreatedAtMillis == nil {
		return Pack{}, errors.New("offlinemaps: pack is missing required fields")
	}
	pack := Pack{
		ID:              *w.ID,
		Name:            *w.Name,
		Attribution:     *w.Attribution,
		Bounds:          *w.Bounds,
		MinZoom:         *w.MinZoom,
		MaxZoom:         *w.MaxZoom,
		TileCount:       *w.TileCount,
		BytesStored:     *w.BytesStored,
		Complete:        *w.Complete,
		CreatedAtMillis: *w.CreatedAtMillis,
	}
	return pack, pack.Validate()
}

// Validate checks pack metadata invariants.
func (p Pack) Validate() error {
	if !ValidPackID(p.ID) {
		return errors.New("offlinemaps: invalid pack ID")
	}
	if !plainText(p.Name, MaxNameBytes) {
		return errors.New("offlinemaps: invalid pack name")
	}
	if !plainText(p.Attribution, MaxAttributionBytes) {
		return errors.New("offlinemaps: invalid pack attribution")
	}
	expectedTiles, err := TileCount(p.Bounds, p.MinZoom, p.MaxZoom)
	if err != nil {
		return err
	}
	if p.TileCount != expectedTiles {
		return fmt.Errorf("offlinemaps: pack tileCount %d does not match bounds count %d", p.TileCount, expectedTiles)
	}
	if p.BytesStored < 1 || p.BytesStored > MaxPackBytes {
		return errors.New("offlinemaps: pack bytesStored out of range")
	}
	if !p.Complete {
		return errors.New("offlinemaps: committed pack must be complete")
	}
	if p.CreatedAtMillis <= 0 {
		return errors.New("offlinemaps: pack createdAtMillis must be positive")
	}
	return nil
}

type wireResult struct {
	Operation        Operation  `json:"operation"`
	Pack             *wirePack  `json:"pack,omitempty"`
	Packs            []wirePack `json:"packs,omitempty"`
	TotalBytesStored *int64     `json:"totalBytesStored,omitempty"`
	PackID           *string    `json:"packId,omitempty"`
	Found            *bool      `json:"found,omitempty"`
	Deleted          *bool      `json:"deleted,omitempty"`
	DeletedCount     *int       `json:"deletedCount,omitempty"`
	SweptTempCount   *int       `json:"sweptTempCount,omitempty"`
}

// DecodeResult strictly decodes and validates nativeui.ServiceResult.Extension
// from a completed offline maps result.
func DecodeResult(raw string) (Result, error) {
	var wire wireResult
	if err := extension.DecodeResult(raw, &wire); err != nil {
		return Result{}, err
	}
	switch wire.Operation {
	case Download:
		if wire.Pack == nil || wire.Packs != nil || wire.TotalBytesStored != nil ||
			wire.PackID != nil || wire.Found != nil || wire.Deleted != nil ||
			wire.DeletedCount != nil || wire.SweptTempCount != nil {
			return Result{}, errors.New("offlinemaps: invalid download result fields")
		}
		pack, err := wire.Pack.toPack()
		if err != nil {
			return Result{}, err
		}
		return Result{Operation: Download, Pack: &pack}, nil
	case List:
		if wire.Pack != nil || wire.TotalBytesStored == nil || wire.PackID != nil ||
			wire.Found != nil || wire.Deleted != nil || wire.DeletedCount != nil ||
			wire.SweptTempCount != nil {
			return Result{}, errors.New("offlinemaps: invalid list result fields")
		}
		if len(wire.Packs) > MaxPacks {
			return Result{}, fmt.Errorf("offlinemaps: list returned more than %d packs", MaxPacks)
		}
		packs := make([]Pack, 0, len(wire.Packs))
		seen := make(map[string]bool, len(wire.Packs))
		var sum int64
		for _, item := range wire.Packs {
			pack, err := item.toPack()
			if err != nil {
				return Result{}, err
			}
			if seen[pack.ID] {
				return Result{}, errors.New("offlinemaps: duplicate pack ID in list result")
			}
			seen[pack.ID] = true
			sum += pack.BytesStored
			packs = append(packs, pack)
		}
		if *wire.TotalBytesStored != sum {
			return Result{}, errors.New("offlinemaps: totalBytesStored does not match sum of packs")
		}
		return Result{Operation: List, Packs: packs, TotalBytesStored: sum}, nil
	case Status:
		if wire.PackID == nil || wire.Found == nil || wire.Packs != nil ||
			wire.TotalBytesStored != nil || wire.Deleted != nil ||
			wire.DeletedCount != nil || wire.SweptTempCount != nil {
			return Result{}, errors.New("offlinemaps: invalid status result fields")
		}
		if !ValidPackID(*wire.PackID) {
			return Result{}, errors.New("offlinemaps: invalid status packId")
		}
		res := Result{Operation: Status, PackID: *wire.PackID, Found: *wire.Found}
		if *wire.Found {
			if wire.Pack == nil {
				return Result{}, errors.New("offlinemaps: found status result requires pack metadata")
			}
			pack, err := wire.Pack.toPack()
			if err != nil {
				return Result{}, err
			}
			if pack.ID != *wire.PackID {
				return Result{}, errors.New("offlinemaps: status pack ID does not match packId")
			}
			res.Pack = &pack
		} else if wire.Pack != nil {
			return Result{}, errors.New("offlinemaps: missing status result must not include pack metadata")
		}
		return res, nil
	case Delete:
		if wire.PackID == nil || wire.Deleted == nil || wire.Pack != nil ||
			wire.Packs != nil || wire.TotalBytesStored != nil || wire.Found != nil ||
			wire.DeletedCount != nil || wire.SweptTempCount != nil {
			return Result{}, errors.New("offlinemaps: invalid delete result fields")
		}
		if !ValidPackID(*wire.PackID) {
			return Result{}, errors.New("offlinemaps: invalid delete packId")
		}
		return Result{Operation: Delete, PackID: *wire.PackID, Deleted: *wire.Deleted}, nil
	case Clear:
		if wire.DeletedCount == nil || wire.SweptTempCount == nil || wire.Pack != nil ||
			wire.Packs != nil || wire.TotalBytesStored != nil || wire.PackID != nil ||
			wire.Found != nil || wire.Deleted != nil {
			return Result{}, errors.New("offlinemaps: invalid clear result fields")
		}
		if *wire.DeletedCount < 0 || *wire.DeletedCount > MaxPacks {
			return Result{}, errors.New("offlinemaps: invalid deletedCount in clear result")
		}
		if *wire.SweptTempCount < 0 || *wire.SweptTempCount > maxSweptTempCount {
			return Result{}, errors.New("offlinemaps: invalid sweptTempCount in clear result")
		}
		return Result{
			Operation:      Clear,
			DeletedCount:   *wire.DeletedCount,
			SweptTempCount: *wire.SweptTempCount,
		}, nil
	default:
		return Result{}, fmt.Errorf("offlinemaps: unsupported result operation %q", wire.Operation)
	}
}

// Accept checks that res is a valid completed result for req.
func (req Request) Accept(res Result) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if res.Operation != req.Operation {
		return fmt.Errorf("offlinemaps: result operation %q does not match request %q", res.Operation, req.Operation)
	}
	switch req.Operation {
	case Download:
		if res.Pack == nil || len(res.Packs) != 0 || res.TotalBytesStored != 0 ||
			res.PackID != "" || res.Found || res.Deleted ||
			res.DeletedCount != 0 || res.SweptTempCount != 0 {
			return errors.New("offlinemaps: unexpected fields in download result")
		}
		if err := res.Pack.Validate(); err != nil {
			return err
		}
		if res.Pack.Name != req.Name || res.Pack.Attribution != req.Attribution {
			return errors.New("offlinemaps: downloaded pack metadata does not match request")
		}
		if res.Pack.Bounds != *req.Bounds || res.Pack.MinZoom != req.MinZoom || res.Pack.MaxZoom != req.MaxZoom {
			return errors.New("offlinemaps: downloaded pack region or zoom does not match request")
		}
		if res.Pack.BytesStored > req.MaxBytes {
			return errors.New("offlinemaps: downloaded pack exceeds requested maxBytes")
		}
		return nil
	case List:
		if res.Pack != nil || res.PackID != "" || res.Found || res.Deleted ||
			res.DeletedCount != 0 || res.SweptTempCount != 0 {
			return errors.New("offlinemaps: unexpected fields in list result")
		}
		if len(res.Packs) > MaxPacks {
			return errors.New("offlinemaps: list result exceeds maximum pack count")
		}
		seen := make(map[string]bool, len(res.Packs))
		var sum int64
		for _, pack := range res.Packs {
			if err := pack.Validate(); err != nil {
				return err
			}
			if seen[pack.ID] {
				return errors.New("offlinemaps: duplicate pack ID in list result")
			}
			seen[pack.ID] = true
			sum += pack.BytesStored
		}
		if res.TotalBytesStored != sum {
			return errors.New("offlinemaps: totalBytesStored does not match pack sum")
		}
		return nil
	case Status:
		if res.PackID != req.PackID || len(res.Packs) != 0 || res.TotalBytesStored != 0 ||
			res.Deleted || res.DeletedCount != 0 || res.SweptTempCount != 0 {
			return errors.New("offlinemaps: unexpected fields in status result")
		}
		if res.Found {
			if res.Pack == nil {
				return errors.New("offlinemaps: found status result requires pack")
			}
			if err := res.Pack.Validate(); err != nil {
				return err
			}
			if res.Pack.ID != req.PackID {
				return errors.New("offlinemaps: status pack ID does not match requested packId")
			}
		} else if res.Pack != nil {
			return errors.New("offlinemaps: missing status result must not carry pack")
		}
		return nil
	case Delete:
		if res.PackID != req.PackID || res.Pack != nil || len(res.Packs) != 0 ||
			res.TotalBytesStored != 0 || res.Found ||
			res.DeletedCount != 0 || res.SweptTempCount != 0 {
			return errors.New("offlinemaps: unexpected fields in delete result")
		}
		return nil
	case Clear:
		if res.Pack != nil || len(res.Packs) != 0 || res.TotalBytesStored != 0 ||
			res.PackID != "" || res.Found || res.Deleted {
			return errors.New("offlinemaps: unexpected fields in clear result")
		}
		if res.DeletedCount < 0 || res.DeletedCount > MaxPacks {
			return errors.New("offlinemaps: clear deletedCount out of range")
		}
		if res.SweptTempCount < 0 || res.SweptTempCount > maxSweptTempCount {
			return errors.New("offlinemaps: clear sweptTempCount out of range")
		}
		return nil
	default:
		return fmt.Errorf("offlinemaps: unsupported operation %q", req.Operation)
	}
}

// Definition returns the compiled extension manifest, embedded Android adapter
// sources, and authoritative Go service validation callbacks.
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

func validateService(operation extension.ServiceOperation) error {
	_, err := decodeOperation(operation)
	return err
}

func acceptService(operation extension.ServiceOperation, raw string) error {
	req, err := decodeOperation(operation)
	if err != nil {
		return err
	}
	res, err := DecodeResult(raw)
	if err != nil {
		return err
	}
	return req.Accept(res)
}

func decodeOperation(operation extension.ServiceOperation) (Request, error) {
	if operation.Name != Name {
		return Request{}, errors.New("offlinemaps: unexpected extension identity")
	}
	var wire wireRequest
	if err := extension.Decode(operation.Payload, &wire); err != nil {
		return Request{}, err
	}
	return wire.toRequest()
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func plainText(value string, limit int) bool {
	if len(value) == 0 || len(value) > limit || !utf8.ValidString(value) || strings.TrimSpace(value) == "" {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validateTileTemplate(template string) error {
	if len(template) == 0 || len(template) > MaxTemplateBytes || !utf8.ValidString(template) {
		return errors.New("offlinemaps: tileTemplate must be 1 to 512 UTF-8 bytes")
	}
	for _, r := range template {
		if unicode.IsControl(r) || unicode.IsSpace(r) || r == '\\' || r == '#' {
			return errors.New("offlinemaps: tileTemplate contains disallowed characters")
		}
	}
	withoutScheme, ok := strings.CutPrefix(template, "https://")
	if !ok {
		return errors.New("offlinemaps: tileTemplate must use https://")
	}
	withoutQuery, query, _ := strings.Cut(withoutScheme, "?")
	authority, pathPart, hasSlash := strings.Cut(withoutQuery, "/")
	if !hasSlash || authority == "" || strings.Contains(authority, "@") || strings.ContainsAny(authority, "{}") {
		return errors.New("offlinemaps: tileTemplate must be a credential-free HTTPS URL with placeholders in its path")
	}
	if strings.ContainsAny(query, "{}") {
		return errors.New("offlinemaps: tileTemplate placeholders are only allowed in the URL path")
	}
	rawPath := "/" + pathPart
	for _, segment := range strings.Split(rawPath, "/") {
		if segment == "." || segment == ".." {
			return errors.New("offlinemaps: tileTemplate must not contain dot path segments")
		}
	}
	for _, token := range []string{"{z}", "{x}", "{y}"} {
		if strings.Count(rawPath, token) != 1 {
			return errors.New("offlinemaps: tileTemplate path must contain {z}, {x}, and {y} once each")
		}
	}
	sample := strings.NewReplacer("{z}", "0", "{x}", "0", "{y}", "0").Replace(template)
	if strings.ContainsAny(sample, "{}") {
		return errors.New("offlinemaps: tileTemplate contains unsupported placeholders")
	}
	parsed, err := url.Parse(sample)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Hostname() == "" || parsed.Opaque != "" || parsed.Fragment != "" {
		return errors.New("offlinemaps: tileTemplate must be a valid credential-free HTTPS URL")
	}
	return nil
}
