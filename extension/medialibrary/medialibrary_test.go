package medialibrary

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

const (
	validAlbumID  = "album-0123456789abcdef0123456789abcdef"
	validAssetID  = "media-0123456789abcdef0123456789abcdef"
	validAssetID2 = "media-fedcba9876543210fedcba9876543210"
)

var (
	sampleJPEG = []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0xff, 0xd9}
	samplePNG  = []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x00}
)

func TestExtensionContract(t *testing.T) {
	def := Definition()
	extensiontest.Check(t, def)

	if problems := extensionlint.Static(def.Manifest, def.Assets); len(problems) != 0 {
		t.Fatalf("unexpected static lint problems: %v", problems)
	}
	if def.Manifest.Name != Name {
		t.Fatalf("manifest name = %q, want %q", def.Manifest.Name, Name)
	}
	if def.Manifest.APIVersion() != extension.APIVersion {
		t.Fatalf("manifest api = %d, want %d", def.Manifest.APIVersion(), extension.APIVersion)
	}
	if def.Manifest.Kind != extension.ServiceKind {
		t.Fatalf("manifest kind = %q, want %q", def.Manifest.Kind, extension.ServiceKind)
	}
	if def.Manifest.HasWebView() {
		t.Fatal("WebView has no media library adapter")
	}
	ios := def.Manifest.IOS
	if !def.Manifest.HasIOS() || ios.Factory != "GofastrMediaLibrary" ||
		!slices.Equal(ios.Sources, []string{"GofastrMediaLibrary.swift", "MediaLibraryPolicy.swift"}) {
		t.Fatalf("unexpected iOS adapter: %+v", ios)
	}
	for _, source := range ios.Sources {
		if data, err := def.Assets.ReadFile(source); err != nil || len(data) == 0 {
			t.Errorf("embedded iOS source %q: %d bytes, %v", source, len(data), err)
		}
	}
	if def.Manifest.Android == nil {
		t.Fatal("missing android manifest block")
	}
	if def.Manifest.Android.Factory != "GofastrMediaLibrary" {
		t.Fatalf("android factory = %q, want GofastrMediaLibrary", def.Manifest.Android.Factory)
	}
	wantPerms := []string{
		"android.permission.READ_MEDIA_IMAGES",
		"android.permission.READ_MEDIA_VIDEO",
		"android.permission.READ_MEDIA_VISUAL_USER_SELECTED",
		"android.permission.READ_EXTERNAL_STORAGE",
	}
	for _, perm := range wantPerms {
		if !slices.Contains(def.Manifest.Android.Permissions, perm) {
			t.Errorf("missing expected Android permission %q", perm)
		}
	}
}

func TestRequestValidationAndMutationGuards(t *testing.T) {
	validReqs := []Request{
		{Operation: AccessStatus, Kind: Photo},
		{Operation: AccessStatus, Kind: Video},
		{Operation: AccessStatus, Kind: Mixed},
		{Operation: ListAlbums, Kind: Photo, MaxAlbums: 1},
		{Operation: ListAlbums, Kind: Mixed, MaxAlbums: MaxAlbums},
		{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Video, Limit: 1, Offset: 0},
		{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Mixed, Limit: MaxPageSize, Offset: MaxOffset},
		{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: MinThumbnailDimension, MaxBytes: 1},
		{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: MaxThumbnailDimension, MaxBytes: MaxThumbnailBytes},
		{Operation: PickMedia, Kind: Mixed, MaxItems: 1, MaxItemBytes: 1, MaxTotalBytes: 1},
		{Operation: PickMedia, Kind: Photo, MaxItems: MaxItems, MaxItemBytes: MaxItemBytes, MaxTotalBytes: MaxTotalBytes},
		{Operation: Release},
		{Operation: Release, AssetID: validAssetID},
	}
	for _, req := range validReqs {
		op, err := Service(req)
		if err != nil {
			t.Fatalf("Service(%+v) failed: %v", req, err)
		}
		if err := validateService(*op); err != nil {
			t.Fatalf("validateService(%+v) failed: %v", req, err)
		}
	}

	invalidReqs := []struct {
		name string
		req  Request
	}{
		{"empty op", Request{}},
		{"unknown op", Request{Operation: "delete-all"}},
		{"access bad kind", Request{Operation: AccessStatus, Kind: "audio"}},
		{"access extra maxAlbums", Request{Operation: AccessStatus, Kind: Photo, MaxAlbums: 1}},
		{"access extra maxBytes", Request{Operation: AccessStatus, Kind: Photo, MaxBytes: 64}},
		{"albums bad kind", Request{Operation: ListAlbums, Kind: "", MaxAlbums: 5}},
		{"albums zero max", Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 0}},
		{"albums over max", Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: MaxAlbums + 1}},
		{"albums extra limit", Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 5, Limit: 1}},
		{"albums extra maxDimension", Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 5, MaxDimension: 64}},
		{"browse bad albumId empty", Request{Operation: BrowseAlbum, Kind: Photo, Limit: 1}},
		{"browse traversal albumId", Request{Operation: BrowseAlbum, AlbumID: "../secret", Kind: Photo, Limit: 1}},
		{"browse uri albumId", Request{Operation: BrowseAlbum, AlbumID: "content://media/external/images/media", Kind: Photo, Limit: 1}},
		{"browse asset prefix as albumId", Request{Operation: BrowseAlbum, AlbumID: validAssetID, Kind: Photo, Limit: 1}},
		{"browse uppercase hex", Request{Operation: BrowseAlbum, AlbumID: "album-0123456789ABCDEF0123456789abcdef", Kind: Photo, Limit: 1}},
		{"browse bad kind", Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: "raw", Limit: 1}},
		{"browse limit zero", Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 0}},
		{"browse limit over max", Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: MaxPageSize + 1}},
		{"browse negative offset", Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 1, Offset: -1}},
		{"browse offset over max", Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 1, Offset: MaxOffset + 1}},
		{"browse extra assetId", Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 1, AssetID: validAssetID}},
		{"browse extra maxBytes", Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 1, MaxBytes: 100}},
		{"thumb bad assetId", Request{Operation: ReadThumbnail, AssetID: "../photo.jpg", MaxDimension: 128, MaxBytes: 1024}},
		{"thumb albumId as assetId", Request{Operation: ReadThumbnail, AssetID: validAlbumID, MaxDimension: 128, MaxBytes: 1024}},
		{"thumb dim too small", Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: MinThumbnailDimension - 1, MaxBytes: 1024}},
		{"thumb dim too large", Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: MaxThumbnailDimension + 1, MaxBytes: 1024}},
		{"thumb maxBytes zero", Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 0}},
		{"thumb maxBytes over max", Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: MaxThumbnailBytes + 1}},
		{"thumb extra kind", Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024, Kind: Photo}},
		{"pick bad kind", Request{Operation: PickMedia, Kind: "gif", MaxItems: 1, MaxItemBytes: 10, MaxTotalBytes: 10}},
		{"pick zero items", Request{Operation: PickMedia, Kind: Photo, MaxItems: 0, MaxItemBytes: 10, MaxTotalBytes: 10}},
		{"pick over max items", Request{Operation: PickMedia, Kind: Photo, MaxItems: MaxItems + 1, MaxItemBytes: 10, MaxTotalBytes: 10}},
		{"pick zero item bytes", Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: 0, MaxTotalBytes: 10}},
		{"pick over max item bytes", Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: MaxItemBytes + 1, MaxTotalBytes: MaxItemBytes + 1}},
		{"pick total less than item", Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: 100, MaxTotalBytes: 99}},
		{"pick over max total", Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: 100, MaxTotalBytes: MaxTotalBytes + 1}},
		{"pick extra albumId", Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: 100, MaxTotalBytes: 100, AlbumID: validAlbumID}},
		{"pick extra maxDimension", Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: 100, MaxTotalBytes: 100, MaxDimension: 128}},
		{"release traversal assetId", Request{Operation: Release, AssetID: "../../etc/passwd"}},
		{"release extra kind", Request{Operation: Release, Kind: Photo}},
		{"release extra maxBytes", Request{Operation: Release, MaxBytes: 10}},
	}
	for _, tc := range invalidReqs {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.req.Validate(); err == nil {
				t.Fatalf("expected error for %+v", tc.req)
			}
			if _, err := Service(tc.req); err == nil {
				t.Fatalf("expected Service error for %+v", tc.req)
			}
		})
	}

	rawInvalidPayloads := []struct {
		name    string
		opName  string
		payload string
	}{
		{"wrong extension name", "other.ext/v1", `{"operation":"access-status","kind":"photo"}`},
		{"null payload", Name, `null`},
		{"array payload", Name, `[]`},
		{"unknown top-level key", Name, `{"operation":"access-status","kind":"photo","extra":true}`},
		{"forbidden zero-valued key", Name, `{"operation":"access-status","kind":"photo","maxAlbums":0}`},
		{"trailing json", Name, `{"operation":"access-status","kind":"photo"}{}`},
	}
	for _, tc := range rawInvalidPayloads {
		t.Run("raw/"+tc.name, func(t *testing.T) {
			if err := validateService(extension.ServiceOperation{Name: tc.opName, Payload: tc.payload}); err == nil {
				t.Fatalf("expected validateService error for %s", tc.payload)
			}
		})
	}
}

func TestAcceptAndDecodeResultGuards(t *testing.T) {
	if _, err := DecodeResult("null"); err == nil {
		t.Fatal("DecodeResult(null) succeeded")
	}
	if _, err := DecodeResult(`{"operation":"release","released":0,"extra":1}`); err == nil {
		t.Fatal("DecodeResult accepted unknown field")
	}
	if _, err := DecodeResult(`{"operation":"release","released":0}{}`); err == nil {
		t.Fatal("DecodeResult accepted trailing JSON")
	}

	jpegB64 := base64.StdEncoding.EncodeToString(sampleJPEG)
	pngB64 := base64.StdEncoding.EncodeToString(samplePNG)

	validCases := []struct {
		name string
		req  Request
		res  Result
	}{
		{
			"access-status",
			Request{Operation: AccessStatus, Kind: Mixed},
			Result{Operation: AccessStatus, Access: AccessPartial},
		},
		{
			"list-albums",
			Request{Operation: ListAlbums, Kind: Mixed, MaxAlbums: 4},
			Result{
				Operation: ListAlbums,
				Access:    AccessFull,
				Albums: []Album{
					{ID: validAlbumID, Title: "Camera", ItemCount: 12, Kind: Mixed},
				},
			},
		},
		{
			"browse-album",
			Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Mixed, Limit: 2, Offset: 0},
			Result{
				Operation: BrowseAlbum,
				Access:    AccessPartial,
				HasMore:   true,
				Items: []MediaItem{
					{
						ID:              validAssetID,
						Name:            "sunset.jpg",
						Kind:            Photo,
						MediaType:       "image/jpeg",
						SizeBytes:       2048,
						Width:           1600,
						Height:          1200,
						CreatedAtMillis: 1700000000000,
					},
					{
						ID:              validAssetID2,
						Name:            "clip.mp4",
						Kind:            Video,
						MediaType:       "video/mp4",
						SizeBytes:       8192,
						Width:           1920,
						Height:          1080,
						DurationMillis:  4200,
						CreatedAtMillis: 1700000001000,
					},
				},
			},
		},
		{
			"thumbnail jpeg",
			Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 256, MaxBytes: MaxThumbnailBytes},
			Result{
				Operation: ReadThumbnail,
				Thumbnail: &Thumbnail{
					AssetID:    validAssetID,
					MediaType:  "image/jpeg",
					Width:      256,
					Height:     192,
					SizeBytes:  len(sampleJPEG),
					DataBase64: jpegB64,
				},
			},
		},
		{
			"thumbnail png",
			Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024},
			Result{
				Operation: ReadThumbnail,
				Thumbnail: &Thumbnail{
					AssetID:    validAssetID,
					MediaType:  "image/png",
					Width:      64,
					Height:     64,
					SizeBytes:  len(samplePNG),
					DataBase64: pngB64,
				},
			},
		},
		{
			"pick-media",
			Request{Operation: PickMedia, Kind: Photo, MaxItems: 2, MaxItemBytes: 4096, MaxTotalBytes: 8192},
			Result{
				Operation: PickMedia,
				Items: []MediaItem{
					{ID: validAssetID, Name: "pic.png", Kind: Photo, MediaType: "image/png", SizeBytes: 1024, Width: 800, Height: 600},
				},
			},
		},
		{
			"release all",
			Request{Operation: Release},
			Result{Operation: Release, Released: 3},
		},
		{
			"release single",
			Request{Operation: Release, AssetID: validAssetID},
			Result{Operation: Release, Released: 1},
		},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			op, err := Service(tc.req)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(tc.res)
			if err != nil {
				t.Fatal(err)
			}
			if err := acceptService(*op, string(raw)); err != nil {
				t.Fatalf("acceptService failed: %v", err)
			}
		})
	}

	invalidAccepts := []struct {
		name string
		req  Request
		res  Result
	}{
		{
			"mismatched operation",
			Request{Operation: AccessStatus, Kind: Photo},
			Result{Operation: Release, Released: 0},
		},
		{
			"access bad level",
			Request{Operation: AccessStatus, Kind: Photo},
			Result{Operation: AccessStatus, Access: "authorized"},
		},
		{
			"access forbidden items",
			Request{Operation: AccessStatus, Kind: Photo},
			Result{Operation: AccessStatus, Access: AccessFull, Items: []MediaItem{{ID: validAssetID, Name: "a.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1}}},
		},
		{
			"list-albums requires full or partial",
			Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 5},
			Result{Operation: ListAlbums, Access: AccessDenied},
		},
		{
			"list-albums exceeds maxAlbums",
			Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 1},
			Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{
				{ID: validAlbumID, Title: "A", ItemCount: 1, Kind: Photo},
				{ID: "album-fedcba9876543210fedcba9876543210", Title: "B", ItemCount: 1, Kind: Photo},
			}},
		},
		{
			"list-albums duplicate id",
			Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 5},
			Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{
				{ID: validAlbumID, Title: "A", ItemCount: 1, Kind: Photo},
				{ID: validAlbumID, Title: "B", ItemCount: 2, Kind: Photo},
			}},
		},
		{
			"list-albums bad title traversal",
			Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 5},
			Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{
				{ID: validAlbumID, Title: "../DCIM", ItemCount: 1, Kind: Photo},
			}},
		},
		{
			"list-albums bad title uri",
			Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 5},
			Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{
				{ID: validAlbumID, Title: "content://album", ItemCount: 1, Kind: Photo},
			}},
		},
		{
			"list-albums bad title control char",
			Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 5},
			Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{
				{ID: validAlbumID, Title: "Camera\nInjected", ItemCount: 1, Kind: Photo},
			}},
		},
		{
			"list-albums oversized title",
			Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 5},
			Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{
				{ID: validAlbumID, Title: strings.Repeat("a", MaxTitleBytes+1), ItemCount: 1, Kind: Photo},
			}},
		},
		{
			"list-albums kind mismatch",
			Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 5},
			Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{
				{ID: validAlbumID, Title: "Movies", ItemCount: 1, Kind: Video},
			}},
		},
		{
			"browse hasMore with zero items",
			Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 5},
			Result{Operation: BrowseAlbum, Access: AccessFull, HasMore: true},
		},
		{
			"browse over limit",
			Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 1},
			Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{
				{ID: validAssetID, Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1},
				{ID: validAssetID2, Name: "2.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1},
			}},
		},
		{
			"browse raw content uri as ID",
			Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 2},
			Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{
				{ID: "content://media/external/images/media/42", Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1},
			}},
		},
		{
			"browse slash in name",
			Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 2},
			Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{
				{ID: validAssetID, Name: "DCIM/1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1},
			}},
		},
		{
			"browse traversal in name",
			Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 2},
			Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{
				{ID: validAssetID, Name: "..secret.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1},
			}},
		},
		{
			"browse photo with duration",
			Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 2},
			Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{
				{ID: validAssetID, Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1, DurationMillis: 500},
			}},
		},
		{
			"browse negative createdAtMillis",
			Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 2},
			Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{
				{ID: validAssetID, Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1, CreatedAtMillis: -1},
			}},
		},
		{
			"pick empty items",
			Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: 100, MaxTotalBytes: 100},
			Result{Operation: PickMedia},
		},
		{
			"pick exceeds maxItemBytes",
			Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: 100, MaxTotalBytes: 200},
			Result{Operation: PickMedia, Items: []MediaItem{
				{ID: validAssetID, Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 101},
			}},
		},
		{
			"pick exceeds maxTotalBytes",
			Request{Operation: PickMedia, Kind: Photo, MaxItems: 2, MaxItemBytes: 100, MaxTotalBytes: 150},
			Result{Operation: PickMedia, Items: []MediaItem{
				{ID: validAssetID, Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 80},
				{ID: validAssetID2, Name: "2.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 80},
			}},
		},
		{
			"pick disallowed mime",
			Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: 100, MaxTotalBytes: 100},
			Result{Operation: PickMedia, Items: []MediaItem{
				{ID: validAssetID, Name: "1.gif", Kind: Photo, MediaType: "image/gif", SizeBytes: 10},
			}},
		},
		{
			"thumbnail nil payload",
			Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024},
			Result{Operation: ReadThumbnail},
		},
		{
			"thumbnail wrong assetId",
			Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024},
			Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID2, MediaType: "image/jpeg", Width: 64, Height: 64, SizeBytes: len(sampleJPEG), DataBase64: jpegB64}},
		},
		{
			"thumbnail disallowed mime",
			Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024},
			Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/webp", Width: 64, Height: 64, SizeBytes: len(sampleJPEG), DataBase64: jpegB64}},
		},
		{
			"thumbnail width over maxDimension",
			Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024},
			Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/jpeg", Width: 129, Height: 64, SizeBytes: len(sampleJPEG), DataBase64: jpegB64}},
		},
		{
			"thumbnail sizeBytes over maxBytes",
			Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 8},
			Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/jpeg", Width: 64, Height: 64, SizeBytes: len(sampleJPEG), DataBase64: jpegB64}},
		},
		{
			"thumbnail sizeBytes mismatch",
			Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024},
			Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/jpeg", Width: 64, Height: 64, SizeBytes: len(sampleJPEG) + 1, DataBase64: jpegB64}},
		},
		{
			"thumbnail bad magic bytes",
			Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024},
			Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/jpeg", Width: 64, Height: 64, SizeBytes: len(samplePNG), DataBase64: pngB64}},
		},
		{
			"thumbnail newline in base64",
			Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024},
			Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/jpeg", Width: 64, Height: 64, SizeBytes: len(sampleJPEG), DataBase64: jpegB64 + "\n"}},
		},
		{
			"release negative count",
			Request{Operation: Release},
			Result{Operation: Release, Released: -1},
		},
		{
			"release single asset reports > 1",
			Request{Operation: Release, AssetID: validAssetID},
			Result{Operation: Release, Released: 2},
		},
	}
	for _, tc := range invalidAccepts {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if err := tc.req.Accept(tc.res); err == nil {
				t.Fatalf("expected Accept error for %s", tc.name)
			}
		})
	}

	// Unknown nested fields must be rejected by acceptService.
	op, err := Service(Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 5})
	if err != nil {
		t.Fatal(err)
	}
	nestedUnknown := `{"operation":"list-albums","access":"full","albums":[{"id":"` + validAlbumID + `","title":"Camera","itemCount":1,"kind":"photo","rawPath":"/storage/emulated/0/DCIM"}]}`
	if err := acceptService(*op, nestedUnknown); err == nil {
		t.Fatal("acceptService allowed unknown nested field in album")
	}
	forbiddenZeroKey := `{"operation":"list-albums","access":"full","albums":[],"released":0}`
	if err := acceptService(*op, forbiddenZeroKey); err == nil {
		t.Fatal("acceptService allowed forbidden zero-valued key")
	}
}

func TestNativeUIEndToEndAdmission(t *testing.T) {
	var lastResult Result
	var lastStatus nativeui.EffectStatus

	app, err := nativeui.NewWithExtensions("/", []extension.Definition{Definition()}, nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Library",
				Text:  "Inspect media",
				Actions: []nativeui.Action{
					{ID: "albums", Label: "Albums"},
					{ID: "thumb", Label: "Thumbnail"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"albums": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, opErr := Service(Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 8})
				if opErr != nil {
					return nativeui.Result{}, opErr
				}
				return nativeui.Result{
					Service: &nativeui.ServiceRequest{ID: "ml", Extension: op},
				}, nil
			},
			"thumb": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, opErr := Service(Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024})
				if opErr != nil {
					return nativeui.Result{}, opErr
				}
				return nativeui.Result{
					Service: &nativeui.ServiceRequest{ID: "ml", Extension: op},
				}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"ml": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
				lastStatus = result.Status
				if result.Status == nativeui.EffectCompleted {
					decoded, decErr := DecodeResult(result.Extension)
					if decErr != nil {
						return nativeui.Result{}, decErr
					}
					lastResult = decoded
				}
				return nativeui.Result{Announcement: "done"}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWithExtensions: %v", err)
	}

	session := nativeuitest.Open(t, app, "/", "android", Name)

	// 1. Valid albums result passes runtime AcceptService.
	issued := session.Action("albums", nil)
	if issued.Error != nil || issued.ServiceID == "" {
		t.Fatalf("albums action failed: %+v", issued)
	}
	goodAlbums := `{"operation":"list-albums","access":"partial","albums":[{"id":"` + validAlbumID + `","title":"Camera","itemCount":3,"kind":"photo"}]}`
	done := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: goodAlbums})
	if done.Error != nil {
		t.Fatalf("valid albums result rejected: %+v", done.Error)
	}
	if lastStatus != nativeui.EffectCompleted || len(lastResult.Albums) != 1 || lastResult.Albums[0].ID != validAlbumID {
		t.Fatalf("unexpected decoded albums result: status=%q res=%+v", lastStatus, lastResult)
	}

	// 2. Malicious albums result with raw OS path in ID is rejected with validation error,
	//    leaving the service task pending until settled cleanly with denied.
	issued2 := session.Action("albums", nil)
	badAlbums := `{"operation":"list-albums","access":"full","albums":[{"id":"/storage/emulated/0/DCIM","title":"Camera","itemCount":1,"kind":"photo"}]}`
	rejected := session.ServiceResult(issued2, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: badAlbums})
	if rejected.Error == nil || rejected.Error.Code != "validation" {
		t.Fatalf("expected validation rejection for raw path ID, got %+v", rejected)
	}
	denied := session.ServiceResult(issued2, nativeui.ServiceResult{Status: nativeui.EffectDenied, Message: "Media library read permission is not granted."})
	if denied.Error != nil || lastStatus != nativeui.EffectDenied {
		t.Fatalf("denied settlement failed: err=%+v status=%q", denied.Error, lastStatus)
	}

	// 3. Valid thumbnail result passes runtime AcceptService.
	issued3 := session.Action("thumb", nil)
	goodThumb := `{"operation":"thumbnail","thumbnail":{"assetId":"` + validAssetID + `","mediaType":"image/jpeg","width":64,"height":48,"sizeBytes":13,"dataBase64":"` + base64.StdEncoding.EncodeToString(sampleJPEG) + `"}}`
	doneThumb := session.ServiceResult(issued3, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: goodThumb})
	if doneThumb.Error != nil {
		t.Fatalf("valid thumbnail rejected: %+v", doneThumb.Error)
	}
	if lastResult.Thumbnail == nil || lastResult.Thumbnail.SizeBytes != len(sampleJPEG) {
		t.Fatalf("unexpected decoded thumbnail: %+v", lastResult)
	}
}
