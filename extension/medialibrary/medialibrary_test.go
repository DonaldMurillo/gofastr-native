//gofastr:test-reads render/ios/

package medialibrary

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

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
	if def.Manifest.Name != Name || def.Manifest.APIVersion() != extension.APIVersion || def.Manifest.Kind != extension.ServiceKind || def.Manifest.HasWebView() {
		t.Fatalf("unexpected manifest: %+v", def.Manifest)
	}
	ios := def.Manifest.IOS
	mustErrIf(t, !def.Manifest.HasIOS() || ios.Factory != "GofastrMediaLibrary" || !slices.Equal(ios.Sources, []string{"GofastrMediaLibrary.swift", "MediaLibraryPolicy.swift"}),
		"unexpected iOS adapter: %+v", ios)
	for _, source := range ios.Sources {
		if data, err := def.Assets.ReadFile(source); err != nil || len(data) == 0 {
			t.Errorf("embedded iOS source %q: %d bytes, %v", source, len(data), err)
		}
	}
	if def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrMediaLibrary" {
		t.Fatalf("unexpected android manifest: %+v", def.Manifest.Android)
	}
	for _, perm := range []string{
		"android.permission.READ_MEDIA_IMAGES", "android.permission.READ_MEDIA_VIDEO",
		"android.permission.READ_MEDIA_VISUAL_USER_SELECTED", "android.permission.READ_EXTERNAL_STORAGE",
	} {
		mustErrLogIf(t, !slices.Contains(def.Manifest.Android.Permissions, perm), "missing expected Android permission %q", perm)
	}
}

func TestRequestValidationAndMutationGuards(t *testing.T) {
	for _, req := range []Request{
		{Operation: AccessStatus, Kind: Photo}, {Operation: AccessStatus, Kind: Video}, {Operation: AccessStatus, Kind: Mixed},
		{Operation: ListAlbums, Kind: Photo, MaxAlbums: 1}, {Operation: ListAlbums, Kind: Mixed, MaxAlbums: MaxAlbums},
		{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Video, Limit: 1, Offset: 0},
		{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Mixed, Limit: MaxPageSize, Offset: MaxOffset},
		{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: MinThumbnailDimension, MaxBytes: 1},
		{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: MaxThumbnailDimension, MaxBytes: MaxThumbnailBytes},
		{Operation: PickMedia, Kind: Mixed, MaxItems: 1, MaxItemBytes: 1, MaxTotalBytes: 1},
		{Operation: PickMedia, Kind: Photo, MaxItems: MaxItems, MaxItemBytes: MaxItemBytes, MaxTotalBytes: MaxTotalBytes},
		{Operation: Release}, {Operation: Release, AssetID: validAssetID},
	} {
		op, err := Service(req)
		mustErrf(t, err, "Service(%+v) failed", req)
		mustErrf(t, validateService(*op), "validateService(%+v) failed", req)
	}
	for _, tc := range []struct {
		name string
		req  Request
	}{
		{"empty op", Request{}}, {"unknown op", Request{Operation: "delete-all"}},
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.req.Validate(); err == nil {
				t.Fatalf("expected error for %+v", tc.req)
			}
			if _, err := Service(tc.req); err == nil {
				t.Fatalf("expected Service error for %+v", tc.req)
			}
		})
	}
	for _, tc := range []struct{ name, opName, payload string }{
		{"wrong extension name", "other.ext/v1", `{"operation":"access-status","kind":"photo"}`},
		{"null payload", Name, `null`},
		{"array payload", Name, `[]`},
		{"unknown top-level key", Name, `{"operation":"access-status","kind":"photo","extra":true}`},
		{"forbidden zero-valued key", Name, `{"operation":"access-status","kind":"photo","maxAlbums":0}`},
		{"trailing json", Name, `{"operation":"access-status","kind":"photo"}{}`},
	} {
		t.Run("raw/"+tc.name, func(t *testing.T) {
			if err := validateService(extension.ServiceOperation{Name: tc.opName, Payload: tc.payload}); err == nil {
				t.Fatalf("expected validateService error for %s", tc.payload)
			}
		})
	}
}

func TestAcceptAndDecodeResultGuards(t *testing.T) {
	for _, raw := range []string{"null", `{"operation":"release","released":0,"extra":1}`, `{"operation":"release","released":0}{}`} {
		if _, err := DecodeResult(raw); err == nil {
			t.Fatalf("DecodeResult accepted %s", raw)
		}
	}
	jpegB64 := base64.StdEncoding.EncodeToString(sampleJPEG)
	pngB64 := base64.StdEncoding.EncodeToString(samplePNG)
	thumbReq := Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024}
	listReq := Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 5}
	browseReq := Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 2}
	for _, tc := range []struct {
		name string
		req  Request
		res  Result
	}{
		{"access-status", Request{Operation: AccessStatus, Kind: Mixed}, Result{Operation: AccessStatus, Access: AccessPartial}},
		{"list-albums", Request{Operation: ListAlbums, Kind: Mixed, MaxAlbums: 4}, Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{{ID: validAlbumID, Title: "Camera", ItemCount: 12, Kind: Mixed}}}},
		{"browse-album", Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Mixed, Limit: 2}, Result{Operation: BrowseAlbum, Access: AccessPartial, HasMore: true, Items: []MediaItem{
			{ID: validAssetID, Name: "sunset.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 2048, Width: 1600, Height: 1200, CreatedAtMillis: 1700000000000},
			{ID: validAssetID2, Name: "clip.mp4", Kind: Video, MediaType: "video/mp4", SizeBytes: 8192, Width: 1920, Height: 1080, DurationMillis: 4200, CreatedAtMillis: 1700000001000},
		}}},
		{"thumbnail jpeg", Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 256, MaxBytes: MaxThumbnailBytes}, Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/jpeg", Width: 256, Height: 192, SizeBytes: len(sampleJPEG), DataBase64: jpegB64}}},
		{"thumbnail png", thumbReq, Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/png", Width: 64, Height: 64, SizeBytes: len(samplePNG), DataBase64: pngB64}}},
		{"pick-media", Request{Operation: PickMedia, Kind: Photo, MaxItems: 2, MaxItemBytes: 4096, MaxTotalBytes: 8192}, Result{Operation: PickMedia, Items: []MediaItem{{ID: validAssetID, Name: "pic.png", Kind: Photo, MediaType: "image/png", SizeBytes: 1024, Width: 800, Height: 600}}}},
		{"release all", Request{Operation: Release}, Result{Operation: Release, Released: 3}},
		{"release single", Request{Operation: Release, AssetID: validAssetID}, Result{Operation: Release, Released: 1}},
	} {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			op, err := Service(tc.req)
			mustErr(t, err)
			raw, err := json.Marshal(tc.res)
			mustErr(t, err)
			mustErrf(t, acceptService(*op, string(raw)), "acceptService failed")
		})
	}
	for _, tc := range []struct {
		name string
		req  Request
		res  Result
	}{
		{"mismatched operation", Request{Operation: AccessStatus, Kind: Photo}, Result{Operation: Release}},
		{"access bad level", Request{Operation: AccessStatus, Kind: Photo}, Result{Operation: AccessStatus, Access: "authorized"}},
		{"access forbidden items", Request{Operation: AccessStatus, Kind: Photo}, Result{Operation: AccessStatus, Access: AccessFull, Items: []MediaItem{{ID: validAssetID, Name: "a.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1}}}},
		{"list-albums requires full or partial", listReq, Result{Operation: ListAlbums, Access: AccessDenied}},
		{"list-albums exceeds maxAlbums", Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 1}, Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{{ID: validAlbumID, Title: "A", ItemCount: 1, Kind: Photo}, {ID: "album-fedcba9876543210fedcba9876543210", Title: "B", ItemCount: 1, Kind: Photo}}}},
		{"list-albums duplicate id", listReq, Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{{ID: validAlbumID, Title: "A", ItemCount: 1, Kind: Photo}, {ID: validAlbumID, Title: "B", ItemCount: 2, Kind: Photo}}}},
		{"list-albums bad title traversal", listReq, Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{{ID: validAlbumID, Title: "../DCIM", ItemCount: 1, Kind: Photo}}}},
		{"list-albums bad title uri", listReq, Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{{ID: validAlbumID, Title: "content://album", ItemCount: 1, Kind: Photo}}}},
		{"list-albums bad title control char", listReq, Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{{ID: validAlbumID, Title: "Camera\nInjected", ItemCount: 1, Kind: Photo}}}},
		{"list-albums oversized title", listReq, Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{{ID: validAlbumID, Title: strings.Repeat("a", MaxTitleBytes+1), ItemCount: 1, Kind: Photo}}}},
		{"list-albums kind mismatch", listReq, Result{Operation: ListAlbums, Access: AccessFull, Albums: []Album{{ID: validAlbumID, Title: "Movies", ItemCount: 1, Kind: Video}}}},
		{"browse hasMore with zero items", Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 5}, Result{Operation: BrowseAlbum, Access: AccessFull, HasMore: true}},
		{"browse over limit", Request{Operation: BrowseAlbum, AlbumID: validAlbumID, Kind: Photo, Limit: 1}, Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{{ID: validAssetID, Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1}, {ID: validAssetID2, Name: "2.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1}}}},
		{"browse raw content uri as ID", browseReq, Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{{ID: "content://media/external/images/media/42", Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1}}}},
		{"browse slash in name", browseReq, Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{{ID: validAssetID, Name: "DCIM/1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1}}}},
		{"browse traversal in name", browseReq, Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{{ID: validAssetID, Name: "..secret.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1}}}},
		{"browse photo with duration", browseReq, Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{{ID: validAssetID, Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1, DurationMillis: 500}}}},
		{"browse negative createdAtMillis", browseReq, Result{Operation: BrowseAlbum, Access: AccessFull, Items: []MediaItem{{ID: validAssetID, Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 1, CreatedAtMillis: -1}}}},
		{"pick empty items", Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: 100, MaxTotalBytes: 100}, Result{Operation: PickMedia}},
		{"pick exceeds maxItemBytes", Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: 100, MaxTotalBytes: 200}, Result{Operation: PickMedia, Items: []MediaItem{{ID: validAssetID, Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 101}}}},
		{"pick exceeds maxTotalBytes", Request{Operation: PickMedia, Kind: Photo, MaxItems: 2, MaxItemBytes: 100, MaxTotalBytes: 150}, Result{Operation: PickMedia, Items: []MediaItem{{ID: validAssetID, Name: "1.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 80}, {ID: validAssetID2, Name: "2.jpg", Kind: Photo, MediaType: "image/jpeg", SizeBytes: 80}}}},
		{"pick disallowed mime", Request{Operation: PickMedia, Kind: Photo, MaxItems: 1, MaxItemBytes: 100, MaxTotalBytes: 100}, Result{Operation: PickMedia, Items: []MediaItem{{ID: validAssetID, Name: "1.gif", Kind: Photo, MediaType: "image/gif", SizeBytes: 10}}}},
		{"thumbnail nil payload", thumbReq, Result{Operation: ReadThumbnail}},
		{"thumbnail wrong assetId", thumbReq, Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID2, MediaType: "image/jpeg", Width: 64, Height: 64, SizeBytes: len(sampleJPEG), DataBase64: jpegB64}}},
		{"thumbnail disallowed mime", thumbReq, Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/webp", Width: 64, Height: 64, SizeBytes: len(sampleJPEG), DataBase64: jpegB64}}},
		{"thumbnail width over maxDimension", thumbReq, Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/jpeg", Width: 129, Height: 64, SizeBytes: len(sampleJPEG), DataBase64: jpegB64}}},
		{"thumbnail sizeBytes over maxBytes", Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 8}, Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/jpeg", Width: 64, Height: 64, SizeBytes: len(sampleJPEG), DataBase64: jpegB64}}},
		{"thumbnail sizeBytes mismatch", thumbReq, Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/jpeg", Width: 64, Height: 64, SizeBytes: len(sampleJPEG) + 1, DataBase64: jpegB64}}},
		{"thumbnail bad magic bytes", thumbReq, Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/jpeg", Width: 64, Height: 64, SizeBytes: len(samplePNG), DataBase64: pngB64}}},
		{"thumbnail newline in base64", thumbReq, Result{Operation: ReadThumbnail, Thumbnail: &Thumbnail{AssetID: validAssetID, MediaType: "image/jpeg", Width: 64, Height: 64, SizeBytes: len(sampleJPEG), DataBase64: jpegB64 + "\n"}}},
		{"release negative count", Request{Operation: Release}, Result{Operation: Release, Released: -1}},
		{"release single asset reports > 1", Request{Operation: Release, AssetID: validAssetID}, Result{Operation: Release, Released: 2}},
	} {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if err := tc.req.Accept(tc.res); err == nil {
				t.Fatalf("expected Accept error for %s", tc.name)
			}
		})
	}
	op, err := Service(listReq)
	mustErr(t, err)
	for _, raw := range []string{
		`{"operation":"list-albums","access":"full","albums":[{"id":"` + validAlbumID + `","title":"Camera","itemCount":1,"kind":"photo","rawPath":"/storage/emulated/0/DCIM"}]}`,
		`{"operation":"list-albums","access":"full","albums":[],"released":0}`,
	} {
		if err := acceptService(*op, raw); err == nil {
			t.Fatalf("acceptService allowed %s", raw)
		}
	}
}

func TestNativeUIEndToEndAdmission(t *testing.T) {
	var lastResult Result
	var lastStatus nativeui.EffectStatus
	handleReq := func(req Request) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			op, err := Service(req)
			if err != nil {
				return nativeui.Result{}, err
			}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "ml", Extension: op}}, nil
		}
	}
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{Definition()}, nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Library", Text: "Inspect media", Actions: []nativeui.Action{{ID: "albums", Label: "Albums"}, {ID: "thumb", Label: "Thumbnail"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"albums": handleReq(Request{Operation: ListAlbums, Kind: Photo, MaxAlbums: 8}),
			"thumb":  handleReq(Request{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: 128, MaxBytes: 1024}),
		},
		Services: map[string]nativeui.ServiceRespond{"ml": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			lastStatus = result.Status
			if result.Status == nativeui.EffectCompleted {
				decoded, err := DecodeResult(result.Extension)
				if err != nil {
					return nativeui.Result{}, err
				}
				lastResult = decoded
			}
			return nativeui.Result{Announcement: "done"}, nil
		}},
	})
	mustErrf(t, err, "NewWithExtensions")
	session := nativeuitest.Open(t, app, "/", "android", Name)
	issued := session.Action("albums", nil)
	mustErrIf(t, issued.Error != nil || issued.ServiceID == "", "albums action failed: %+v", issued)
	if done := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"list-albums","access":"partial","albums":[{"id":"` + validAlbumID + `","title":"Camera","itemCount":3,"kind":"photo"}]}`}); done.Error != nil || lastStatus != nativeui.EffectCompleted || len(lastResult.Albums) != 1 || lastResult.Albums[0].ID != validAlbumID {
		t.Fatalf("valid albums result failed: reply=%+v status=%q res=%+v", done, lastStatus, lastResult)
	}
	issued2 := session.Action("albums", nil)
	if rejected := session.ServiceResult(issued2, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"list-albums","access":"full","albums":[{"id":"/storage/emulated/0/DCIM","title":"Camera","itemCount":1,"kind":"photo"}]}`}); rejected.Error == nil || rejected.Error.Code != "validation" {
		t.Fatalf("expected validation rejection for raw path ID, got %+v", rejected)
	}
	if denied := session.ServiceResult(issued2, nativeui.ServiceResult{Status: nativeui.EffectDenied, Message: "Media library read permission is not granted."}); denied.Error != nil || lastStatus != nativeui.EffectDenied {
		t.Fatalf("denied settlement failed: err=%+v status=%q", denied.Error, lastStatus)
	}
	issued3 := session.Action("thumb", nil)
	goodThumb := `{"operation":"thumbnail","thumbnail":{"assetId":"` + validAssetID + `","mediaType":"image/jpeg","width":64,"height":48,"sizeBytes":13,"dataBase64":"` + base64.StdEncoding.EncodeToString(sampleJPEG) + `"}}`
	if done := session.ServiceResult(issued3, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: goodThumb}); done.Error != nil || lastResult.Thumbnail == nil || lastResult.Thumbnail.SizeBytes != len(sampleJPEG) {
		t.Fatalf("valid thumbnail failed: reply=%+v res=%+v", done, lastResult)
	}
}

func TestIOSMediaLibraryCompile(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit compilation requires Xcode on macOS")
	}
	if _, err := swiftcheck.SDKPath("iphoneos"); err != nil {
		t.Skipf("no iOS SDK: %v", err)
	}
	dir := t.TempDir()
	host := swiftcheck.SourcesFromGlob(t, filepath.Join("..", "..", "render", "ios", "*.swift"))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSDeviceSpec(host))
	mustErrf(t, err, "compile media library with UIKit")
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, Definition().Manifest.IOS.Sources...); err != nil {
		t.Fatalf("compile media library with UIKit: %v", err)
	}
}

func TestIOSMediaLibraryPolicy(t *testing.T) {
	t.Parallel()
	swift, err := exec.LookPath("swiftc")
	if err != nil || runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Swift policy checks require a macOS or Linux Swift toolchain")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "policy")
	if output, err := exec.Command(swift, "MediaLibraryPolicy.swift", filepath.Join("testdata", "main.swift"), "-o", binary).CombinedOutput(); err != nil {
		t.Fatalf("compile Swift media policy: %v\n%s", err, output)
	}
	pick := Request{Operation: PickMedia, Kind: Mixed, MaxItems: MaxItems, MaxItemBytes: MaxItemBytes, MaxTotalBytes: MaxTotalBytes}
	args := []string{dir}
	for _, req := range []Request{
		pick, {Operation: AccessStatus, Kind: Mixed}, {Operation: ListAlbums, Kind: Video, MaxAlbums: MaxAlbums},
		{Operation: BrowseAlbum, Kind: Photo, AlbumID: validAlbumID, Limit: 1},
		{Operation: BrowseAlbum, Kind: Mixed, AlbumID: validAlbumID, Limit: MaxPageSize, Offset: MaxOffset},
		{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: MaxThumbnailDimension, MaxBytes: MaxThumbnailBytes},
		{Operation: Release}, {Operation: Release, AssetID: validAssetID},
	} {
		op, err := Service(req)
		mustErr(t, err)
		args = append(args, op.Payload)
	}
	output, err := exec.Command(binary, args...).CombinedOutput()
	mustErrIf(t, err != nil, "run Swift media policy: %v\n%s", err, output)
	op, _ := Service(pick)
	if err := Definition().AcceptService(*op, strings.TrimSpace(string(output))); err != nil {
		t.Fatalf("Swift picker result rejected: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dir, "gofastr-medialibrary")); !os.IsNotExist(err) {
		t.Fatalf("snapshot directory survived cleanup: %v", err)
	}
}

func swiftBody(t *testing.T, source, header, indent string) string {
	t.Helper()
	re := regexp.MustCompile(`(?s)` + header + `[^{]*\{\n(.*?)\n` + indent + `\}\n`)
	matches := re.FindAllStringSubmatch(source, -1)
	mustErrIf(t, len(matches) != 1, "want one function matching %q, found %d", header, len(matches))
	return matches[0][1]
}

func ordered(t *testing.T, what, text string, parts ...string) {
	t.Helper()
	at := -1
	for _, part := range parts {
		if n := strings.Count(text, part); n != 1 {
			t.Fatalf("%s: want %q once, found %d", what, part, n)
		}
		i := strings.Index(text, part)
		mustErrIf(t, i < at, "%s: %q is out of order", what, part)
		at = i
	}
}

func TestIOSMediaLibraryAdmittedActionGate(t *testing.T) {
	t.Parallel()
	data, err := Definition().Assets.ReadFile("GofastrMediaLibrary.swift")
	mustErr(t, err)
	source := string(data)
	policy, err := Definition().Assets.ReadFile("MediaLibraryPolicy.swift")
	mustErr(t, err)
	direct := swiftBody(t, source, `static func perform\(payload: String, presenter: UIViewController\?,\s+respond:`, "    ")
	mustErrIf(t, strings.TrimSpace(direct) != "perform(payload: payload, presenter: presenter, context: .unadmitted, respond: respond)",
		"perform without a context must forward as not admitted:\n%s", direct)
	withContext := swiftBody(t, source, `static func perform\(payload: String, presenter: UIViewController\?, context: MobileServiceExtensionContext,\s+respond:`, "    ")
	ordered(t, "perform", withContext, "try? MediaLibraryRequest(payload)", "guard request.mayStart(admittedAction: context.admittedAction) else { respond(.cancelled); return }",
		"guard active == nil else",
		"UIApplication.shared.applicationState == .active",
		"MediaLibraryTask(request, context: context, respond: respond)",
		"task.start(presenter)")
	mayStart := swiftBody(t, string(policy), `func mayStart\(admittedAction: Bool\) -> Bool`, "    ")
	if want := "if case .pick = self { return admittedAction }\n        return true"; strings.TrimSpace(mayStart) != want {
		t.Fatalf("mayStart must refuse only pick-media without admission:\n%s", mayStart)
	}
	start := swiftBody(t, source, `func start\(_ presenter: UIViewController\?\)`, "    ")
	ordered(t, "list-albums prompt", start, "case .albums:\n            if MediaLibraryAccess.current == .none {", `finish(.unsupported("Photo library access is not configured."))`,
		"guard context.canPresent else { finish(.cancelled); return }\n                PHPhotoLibrary.requestAuthorization(",
		"} else { readLibrary() }",
		"case .browse:")
	ordered(t, "pick-media picker", start, "case let .pick(kind, count, _, _):", "guard context.canPresent, let presenter,", "presenter.present(controller, animated: true)",
		"case let .release(id):")
	for _, call := range []string{"requestAuthorization(", ".present(", "PHPickerViewController(configuration",
		"context.admittedAction"} {
		if n := strings.Count(source, call); n != 1 {
			t.Fatalf("want one %s call behind the gate, found %d", call, n)
		}
	}
	if n := strings.Count(source, "context.canPresent"); n != 2 {
		t.Fatalf("want context.canPresent only before the prompt and the picker, found %d", n)
	}
}
