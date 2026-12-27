package photos

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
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

func TestRequestChecksRealBoundedJPEG(t *testing.T) {
	var encoded bytes.Buffer
	mustErr(t, jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil))
	document := files.Document{Name: "photo.JPG", MediaType: "image/jpeg", Data: encoded.Bytes()}
	request := Request{Title: "Choose photo", Source: Library, MaxBytes: files.MaxBytes, MaxDimension: 16}
	mustErr(t, request.Accept(document))
	for _, source := range []Source{Library, Camera} {
		request.Source = source
		mustErrf(t, request.Validate(), "valid source %q", source)
	}
	for _, invalid := range []files.Document{
		{Name: "photo.jpg", MediaType: "image/jpeg", Data: []byte("not an image")},
		{Name: "photo.png", MediaType: "image/jpeg", Data: encoded.Bytes()},
		{Name: "photo.jpg", MediaType: "text/plain", Data: encoded.Bytes()},
		{Name: "../photo.jpg", MediaType: "image/jpeg", Data: encoded.Bytes()},
		{Name: "photo.jpg", MediaType: "image/jpeg", Data: encoded.Bytes()[:encoded.Len()/2]},
	} {
		if err := request.Accept(invalid); err == nil {
			t.Fatalf("accepted invalid document %q", invalid.Name)
		}
	}
	request.MaxDimension = 15
	if err := request.Accept(document); err == nil {
		t.Fatal("accepted pixels beyond the requested dimension")
	}
	request.MaxDimension, request.MaxBytes = 16, encoded.Len()-1
	if err := request.Accept(document); err == nil {
		t.Fatal("accepted bytes beyond the requested bound")
	}
}

func TestRequestRejectsInvalidLimits(t *testing.T) {
	valid := Request{Title: "Take photo", Source: Camera, MaxBytes: files.MaxBytes, MaxDimension: MaxDimension}
	for _, change := range []func(*Request){
		func(request *Request) { request.Source = "video" },
		func(request *Request) { request.Title = "" },
		func(request *Request) { request.MaxBytes = 0 },
		func(request *Request) { request.MaxBytes++ },
		func(request *Request) { request.MaxDimension = 0 },
		func(request *Request) { request.MaxDimension++ },
	} {
		invalid := valid
		change(&invalid)
		if err := invalid.Validate(); err == nil {
			t.Fatalf("accepted invalid request: %+v", invalid)
		}
	}
}

func TestSaveRequestValidationAndResultAcceptance(t *testing.T) {
	var jpegBuf, pngBuf, widePngBuf, wideJpegBuf, tallJpegBuf, patternedJpegBuf bytes.Buffer
	mustErr(t, jpeg.Encode(&jpegBuf, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil))
	mustErr(t, png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 16, 12))))
	mustErr(t, png.Encode(&widePngBuf, image.NewRGBA(image.Rect(0, 0, MaxDimension+1, 1))))
	mustErr(t, jpeg.Encode(&wideJpegBuf, image.NewRGBA(image.Rect(0, 0, MaxDimension+1, 1)), nil))
	mustErr(t, jpeg.Encode(&tallJpegBuf, image.NewRGBA(image.Rect(0, 0, 1, MaxDimension+1)), nil))
	if wideJpegBuf.Len() > files.MaxBytes || tallJpegBuf.Len() > files.MaxBytes {
		t.Fatalf("oversized-dimension JPEG fixtures must stay under MaxBytes: wide=%d tall=%d", wideJpegBuf.Len(), tallJpegBuf.Len())
	}
	patterned := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			patterned.SetRGBA(x, y, color.RGBA{R: uint8((x * 7) ^ (y * 13)), G: uint8(x * 4), B: uint8(y * 4), A: 255})
		}
	}
	mustErr(t, jpeg.Encode(&patternedJpegBuf, patterned, &jpeg.Options{Quality: 90}))
	truncScanJpeg := append([]byte(nil), patternedJpegBuf.Bytes()[:patternedJpegBuf.Len()-32]...)
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(truncScanJpeg)); err != nil || cfg.Width != 64 || cfg.Height != 64 {
		t.Fatalf("truncated-scan JPEG fixture must pass DecodeConfig: cfg=%+v err=%v", cfg, err)
	}
	validJPEG := SaveRequest{Name: "sunset.JPG", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}
	validJPEGAlt := SaveRequest{Name: "sunset.jpeg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}
	validPNG := SaveRequest{Name: "diagram.png", MediaType: "image/png", Data: pngBuf.Bytes()}
	for _, valid := range []SaveRequest{validJPEG, validJPEGAlt, validPNG} {
		if err := valid.Validate(); err != nil {
			t.Fatalf("rejected valid save request %q: %v", valid.Name, err)
		}
		if err := valid.Accept(SaveResult{Saved: true}); err != nil {
			t.Fatalf("rejected valid save result for %q: %v", valid.Name, err)
		}
		if err := valid.Accept(SaveResult{Saved: false}); err == nil {
			t.Fatalf("accepted unsaved result for %q", valid.Name)
		}
	}
	oversized := make([]byte, files.MaxBytes+1)
	copy(oversized, jpegBuf.Bytes())
	for _, tc := range []struct {
		name    string
		request SaveRequest
	}{
		{"empty data", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg"}},
		{"oversized bytes", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg", Data: oversized}},
		{"oversized dimension png", SaveRequest{Name: "wide.png", MediaType: "image/png", Data: widePngBuf.Bytes()}},
		{"oversized width jpeg", SaveRequest{Name: "wide.jpg", MediaType: "image/jpeg", Data: wideJpegBuf.Bytes()}},
		{"oversized height jpeg", SaveRequest{Name: "tall.jpg", MediaType: "image/jpeg", Data: tallJpegBuf.Bytes()}},
		{"corrupt jpeg", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg", Data: []byte("not a jpeg")}},
		{"truncated jpeg", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()[:jpegBuf.Len()/2]}},
		{"truncated jpeg inside scan data", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg", Data: truncScanJpeg}},
		{"corrupt png", SaveRequest{Name: "photo.png", MediaType: "image/png", Data: []byte("not a png")}},
		{"truncated png", SaveRequest{Name: "photo.png", MediaType: "image/png", Data: pngBuf.Bytes()[:pngBuf.Len()/2]}},
		{"png bytes as jpeg", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg", Data: pngBuf.Bytes()}},
		{"jpeg bytes as png", SaveRequest{Name: "photo.png", MediaType: "image/png", Data: jpegBuf.Bytes()}},
		{"jpeg mime with png ext", SaveRequest{Name: "photo.png", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"png mime with jpg ext", SaveRequest{Name: "photo.jpg", MediaType: "image/png", Data: pngBuf.Bytes()}},
		{"unsupported media type", SaveRequest{Name: "photo.gif", MediaType: "image/gif", Data: jpegBuf.Bytes()}},
		{"empty name", SaveRequest{Name: "", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"hidden extension only", SaveRequest{Name: ".jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"leading dot", SaveRequest{Name: ".secret.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"forward slash", SaveRequest{Name: "dir/photo.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"backslash", SaveRequest{Name: `dir\photo.jpg`, MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"traversal prefix", SaveRequest{Name: "../photo.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"double dot inside", SaveRequest{Name: "a..b.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"colon in name", SaveRequest{Name: "c:photo.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"nul byte", SaveRequest{Name: "photo\x00.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"control char", SaveRequest{Name: "photo\n.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"leading space", SaveRequest{Name: " photo.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"invalid utf8", SaveRequest{Name: string([]byte{0xff}) + ".jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"too long name", SaveRequest{Name: strings.Repeat("a", 200) + ".jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.request.Validate(); err == nil {
				t.Fatalf("accepted invalid SaveRequest (%s)", tc.name)
			}
			if err := tc.request.Accept(SaveResult{Saved: true}); err == nil {
				t.Fatalf("Accept succeeded for invalid SaveRequest (%s)", tc.name)
			}
		})
	}
	for _, raw := range []string{
		`{"path":"/sdcard/DCIM/photo.jpg"}`,
		`{"name":"a.jpg","mediaType":"image/jpeg","data":"","uri":"content://media/1"}`,
	} {
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		mustErrIf(t, dec.Decode(new(SaveRequest)) == nil, "accepted unknown field in SaveRequest JSON: %s", raw)
	}
	for _, raw := range []string{
		`{"saved":true,"path":"/sdcard/DCIM/photo.jpg"}`,
		`{"saved":true,"uri":"content://media/external/images/media/42"}`,
	} {
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		mustErrIf(t, dec.Decode(new(SaveResult)) == nil, "accepted unknown field in SaveResult JSON: %s", raw)
	}
}

func testEncodedJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	mustErr(t, jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil))
	return buf.Bytes()
}

func testEncodedPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	mustErr(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))))
	return buf.Bytes()
}

func testVP8XWebP(w, h int) []byte {
	buf := make([]byte, 30)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 22)
	copy(buf[8:12], "WEBP")
	copy(buf[12:16], "VP8X")
	binary.LittleEndian.PutUint32(buf[16:20], 10)
	wm1 := w - 1
	hm1 := h - 1
	buf[24] = byte(wm1)
	buf[25] = byte(wm1 >> 8)
	buf[26] = byte(wm1 >> 16)
	buf[27] = byte(hm1)
	buf[28] = byte(hm1 >> 8)
	buf[29] = byte(hm1 >> 16)
	return buf
}

func testFTYPBytes(major string, compat ...string) []byte {
	size := 16 + 4*len(compat)
	buf := make([]byte, size)
	binary.BigEndian.PutUint32(buf[0:4], uint32(size))
	copy(buf[4:8], "ftyp")
	copy(buf[8:12], major)
	for i, brand := range compat {
		copy(buf[16+4*i:20+4*i], brand)
	}
	return buf
}

func testMP4Bytes(brand string) []byte {
	if brand == "qt  " {
		return testFTYPBytes("qt  ", "qt  ")
	}
	return testFTYPBytes(brand, "isom", "mp42")
}

func testEBMLHeaderBytes(docType string) []byte {
	body := []byte{0x42, 0x86, 0x81, 0x01, 0x42, 0xF7, 0x81, 0x01, 0x42, 0xF2, 0x81, 0x04, 0x42, 0xF3, 0x81, 0x08, 0x42, 0x82, byte(0x80 | len(docType))}
	body = append(body, []byte(docType)...)
	body = append(body, 0x42, 0x87, 0x81, 0x04, 0x42, 0x85, 0x81, 0x02)
	out := []byte{0x1A, 0x45, 0xDF, 0xA3, byte(0x80 | len(body))}
	return append(out, body...)
}

func testWebMBytes() []byte { return testEBMLHeaderBytes("webm") }

func testJPEGSOFBytes(w, h int) []byte {
	return []byte{0xFF, 0xD8, 0xFF, 0xC0, 0x00, 0x0B, 0x08, byte(h >> 8), byte(h), byte(w >> 8), byte(w), 0x01, 0x01, 0x11, 0x00, 0xFF, 0xD9}
}

func stageTestMediaHandles(t *testing.T, req MediaPickRequest, entries []struct {
	name      string
	mediaType string
	data      []byte
}) (string, []*files.Handle) {
	t.Helper()
	dir := t.TempDir()
	id := "test-media-" + t.Name()
	transfer := filebridge.ClaimMultiImport(id, req.MaxItems, req.MaxItemBytes, req.MaxTotalBytes, func(string, string) error { return nil })
	t.Cleanup(func() { filebridge.Release(id) })
	for _, entry := range entries {
		mustErr(t, filebridge.BeginImport(id, dir, entry.name, entry.mediaType))
		mustErr(t, filebridge.WriteImport(id, entry.data))
		mustErr(t, filebridge.FinishImport(id))
	}
	mustErr(t, filebridge.FinishMultiImport(id))
	handles := transfer.BorrowMultiImport()
	mustErrIf(t, len(handles) != len(entries), "borrowed %d handles, want %d", len(handles), len(entries))
	return id, handles
}

func TestMediaPickRequestValidation(t *testing.T) {
	valid := MediaPickRequest{
		Title:             "Choose media",
		Kinds:             []MediaKind{MediaPhoto, MediaVideo},
		MaxItems:          MaxMediaItems,
		MaxItemBytes:      MaxMediaItemBytes,
		MaxTotalBytes:     MaxMediaTotalBytes,
		MaxImageDimension: MaxDimension,
	}
	mustErrf(t, valid.Validate(), "valid mixed request rejected")
	mustErrf(t, (MediaPickRequest{
		Title: "Videos", Kinds: []MediaKind{MediaVideo}, MaxItems: 1, MaxItemBytes: 1024, MaxTotalBytes: 1024,
	}).Validate(), "valid video-only request rejected")
	mustErrIf(t, (MediaPickRequest{
		Title: "Photos", Kinds: []MediaKind{MediaPhoto}, MaxItems: 4, MaxItemBytes: 1024, MaxTotalBytes: 4096,
	}).Validate() != nil,
		"valid photo-only request without MaxImageDimension rejected")
	for _, tc := range []struct {
		name   string
		mutate func(*MediaPickRequest)
	}{
		{"empty title", func(r *MediaPickRequest) { r.Title = "" }},
		{"whitespace title", func(r *MediaPickRequest) { r.Title = "   " }},
		{"control char title", func(r *MediaPickRequest) { r.Title = "Pick\nmedia" }},
		{"too long title", func(r *MediaPickRequest) { r.Title = strings.Repeat("a", 201) }},
		{"empty kinds", func(r *MediaPickRequest) { r.Kinds = nil }},
		{"duplicate photo kind", func(r *MediaPickRequest) { r.Kinds = []MediaKind{MediaPhoto, MediaPhoto} }},
		{"duplicate video kind", func(r *MediaPickRequest) { r.Kinds = []MediaKind{MediaVideo, MediaVideo} }},
		{"unknown kind", func(r *MediaPickRequest) { r.Kinds = []MediaKind{"audio"} }},
		{"too many kinds", func(r *MediaPickRequest) { r.Kinds = []MediaKind{MediaPhoto, MediaVideo, MediaPhoto} }},
		{"zero maxItems", func(r *MediaPickRequest) { r.MaxItems = 0 }},
		{"maxItems over cap", func(r *MediaPickRequest) { r.MaxItems = MaxMediaItems + 1 }},
		{"zero maxItemBytes", func(r *MediaPickRequest) { r.MaxItemBytes = 0 }},
		{"maxItemBytes over cap", func(r *MediaPickRequest) { r.MaxItemBytes = MaxMediaItemBytes + 1 }},
		{"maxTotalBytes below maxItemBytes", func(r *MediaPickRequest) { r.MaxTotalBytes = r.MaxItemBytes - 1 }},
		{"maxTotalBytes over cap", func(r *MediaPickRequest) { r.MaxTotalBytes = MaxMediaTotalBytes + 1 }},
		{"negative maxImageDimension", func(r *MediaPickRequest) { r.MaxImageDimension = -1 }},
		{"maxImageDimension over cap", func(r *MediaPickRequest) { r.MaxImageDimension = MaxDimension + 1 }},
		{"maxImageDimension on video-only", func(r *MediaPickRequest) { r.Kinds = []MediaKind{MediaVideo}; r.MaxImageDimension = 1024 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := valid
			req.Kinds = append([]MediaKind(nil), valid.Kinds...)
			tc.mutate(&req)
			if req.Validate() == nil {
				t.Fatalf("accepted invalid MediaPickRequest (%s): %+v", tc.name, req)
			}
		})
	}
	photoOnly := MediaPickRequest{Title: "Photos", Kinds: []MediaKind{MediaPhoto}, MaxItems: 2, MaxItemBytes: 1024, MaxTotalBytes: 2048}
	for _, ok := range [][2]string{
		{"a.jpg", "image/jpeg"},
		{"a.JPEG", "image/jpeg"},
		{"b.png", "image/png"},
		{"c.webp", "image/webp"},
	} {
		mustErrf(t, photoOnly.AcceptFile(ok[0], ok[1]), "photo-only rejected %v", ok)
	}
	for _, bad := range [][2]string{
		{"clip.mp4", "video/mp4"},
		{"a.png", "image/jpeg"},
		{"../a.jpg", "image/jpeg"},
		{"dir/a.jpg", "image/jpeg"},
		{".jpg", "image/jpeg"},
		{"a.gif", "image/gif"},
	} {
		mustErrIf(t, photoOnly.AcceptFile(bad[0], bad[1]) == nil, "photo-only accepted invalid file %v", bad)
	}
	mixed := MediaPickRequest{Title: "Mixed", Kinds: []MediaKind{MediaPhoto, MediaVideo}, MaxItems: 3, MaxItemBytes: 1024, MaxTotalBytes: 2048}
	for _, ok := range [][2]string{
		{"clip.mp4", "video/mp4"},
		{"clip.m4v", "video/mp4"},
		{"movie.mov", "video/quicktime"},
		{"stream.webm", "video/webm"},
	} {
		mustErrf(t, mixed.AcceptFile(ok[0], ok[1]), "mixed rejected %v", ok)
	}
	for _, raw := range []string{
		`{"title":"Pick","kinds":["photo"],"maxItems":1,"maxItemBytes":10,"maxTotalBytes":10,"path":"/sdcard/DCIM"}`,
		`{"title":"Pick","kinds":["photo"],"maxItems":1,"maxItemBytes":10,"maxTotalBytes":10,"uri":"content://media/1"}`,
	} {
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		mustErrIf(t, dec.Decode(new(MediaPickRequest)) == nil, "accepted unknown field in MediaPickRequest JSON: %s", raw)
	}
	for _, raw := range []string{
		`{"items":[{"kind":"photo","name":"a.jpg","mediaType":"image/jpeg","size":10,"path":"/tmp/a.jpg"}]}`,
		`{"items":[{"kind":"photo","name":"a.jpg","mediaType":"image/jpeg","size":10,"uri":"content://media/1"}]}`,
	} {
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		mustErrIf(t, dec.Decode(new(MediaPickResult)) == nil, "accepted unknown field in MediaPickResult JSON: %s", raw)
	}
}

func TestMediaPickResultAndHandleAcceptance(t *testing.T) {
	jpgBytes := testEncodedJPEG(t, 16, 12)
	pngBytes := testEncodedPNG(t, 14, 10)
	webpBytes := testVP8XWebP(256, 128)
	mp4Bytes := testMP4Bytes("isom")
	movBytes := testMP4Bytes("qt  ")
	webmBytes := testWebMBytes()
	req := MediaPickRequest{
		Title:             "Choose photos and videos",
		Kinds:             []MediaKind{MediaPhoto, MediaVideo},
		MaxItems:          6,
		MaxItemBytes:      1 << 20,
		MaxTotalBytes:     4 << 20,
		MaxImageDimension: 256,
	}
	_, handles := stageTestMediaHandles(t, req, []struct {
		name      string
		mediaType string
		data      []byte
	}{
		{"one.jpg", "image/jpeg", jpgBytes},
		{"two.png", "image/png", pngBytes},
		{"three.webp", "image/webp", webpBytes},
		{"four.mp4", "video/mp4", mp4Bytes},
		{"five.mov", "video/quicktime", movBytes},
		{"six.webm", "video/webm", webmBytes},
	})
	result := MediaPickResult{
		Items: []MediaItem{
			{Kind: MediaPhoto, Handle: handles[0], Name: "one.jpg", MediaType: "image/jpeg", Size: int64(len(jpgBytes)), Width: 16, Height: 12},
			{Kind: MediaPhoto, Handle: handles[1], Name: "two.png", MediaType: "image/png", Size: int64(len(pngBytes)), Width: 14, Height: 10},
			{Kind: MediaPhoto, Handle: handles[2], Name: "three.webp", MediaType: "image/webp", Size: int64(len(webpBytes)), Width: 256, Height: 128},
			{Kind: MediaVideo, Handle: handles[3], Name: "four.mp4", MediaType: "video/mp4", Size: int64(len(mp4Bytes)), Width: 1920, Height: 1080, DurationMillis: 4500},
			{Kind: MediaVideo, Handle: handles[4], Name: "five.mov", MediaType: "video/quicktime", Size: int64(len(movBytes)), DurationMillis: 1200},
			{Kind: MediaVideo, Handle: handles[5], Name: "six.webm", MediaType: "video/webm", Size: int64(len(webmBytes))},
		},
	}
	mustErrf(t, req.Accept(result), "valid mixed MediaPickResult rejected")
	rc, err := handles[0].Open()
	mustErr(t, err)
	readBack, err := io.ReadAll(rc)
	rc.Close()
	mustErrIf(t, err != nil || !bytes.Equal(readBack, jpgBytes), "streamed JPEG handle content mismatch")
	photoOnly := MediaPickRequest{Title: "Photos", Kinds: []MediaKind{MediaPhoto}, MaxItems: 2, MaxItemBytes: 1 << 20, MaxTotalBytes: 2 << 20}
	mustErrIf(t, photoOnly.Accept(MediaPickResult{Items: []MediaItem{result.Items[3]}}) == nil, "photo-only request accepted video item")
	maxTwo := req
	maxTwo.MaxItems = 2
	mustErrIf(t, maxTwo.Accept(result) == nil, "accepted more items than MaxItems")
	tightItem := req
	tightItem.MaxItemBytes = int64(len(jpgBytes) - 1)
	mustErrIf(t, tightItem.Accept(MediaPickResult{Items: []MediaItem{result.Items[0]}}) == nil, "accepted item exceeding MaxItemBytes")
	tightTotal := req
	tightTotal.MaxTotalBytes = int64(len(jpgBytes) + len(pngBytes) - 1)
	tightTotal.MaxItemBytes = int64(len(jpgBytes))
	mustErrIf(t, tightTotal.Accept(MediaPickResult{Items: []MediaItem{result.Items[0], result.Items[1]}}) == nil, "accepted batch exceeding MaxTotalBytes")
	noHandle := result.Items[0]
	noHandle.Handle = nil
	mustErrIf(t, req.Accept(MediaPickResult{Items: []MediaItem{noHandle}}) == nil, "accepted item without Handle")
	photoDuration := result.Items[0]
	photoDuration.DurationMillis = 100
	mustErrIf(t, req.Accept(MediaPickResult{Items: []MediaItem{photoDuration}}) == nil, "accepted photo with non-zero DurationMillis")
	halfDims := result.Items[0]
	halfDims.Height = 0
	mustErrIf(t, req.Accept(MediaPickResult{Items: []MediaItem{halfDims}}) == nil, "accepted item with Width>0 and Height==0")
	wrongDims := result.Items[0]
	wrongDims.Width, wrongDims.Height = 8, 8
	mustErrIf(t, req.Accept(MediaPickResult{Items: []MediaItem{wrongDims}}) == nil, "accepted photo whose reported dimensions did not match actual image")
	smallDimCap := req
	smallDimCap.MaxImageDimension = 100
	mustErrIf(t, smallDimCap.Accept(MediaPickResult{Items: []MediaItem{result.Items[2]}}) == nil, "accepted 256x128 WebP exceeding MaxImageDimension=100")
	for _, spoof := range []struct {
		name      string
		kind      MediaKind
		file      string
		mediaType string
		data      []byte
	}{
		{"text as jpeg", MediaPhoto, "fake.jpg", "image/jpeg", []byte("not a real jpeg file at all")},
		{"png as mp4", MediaVideo, "fake.mp4", "video/mp4", pngBytes},
		{"mov as mp4", MediaVideo, "fake.mp4", "video/mp4", movBytes},
		{"mp4 as mov", MediaVideo, "fake.mov", "video/quicktime", mp4Bytes},
		{"jpeg as webm", MediaVideo, "fake.webm", "video/webm", jpgBytes},
		{"mp4 as webp", MediaPhoto, "fake.webp", "image/webp", mp4Bytes},
	} {
		t.Run("spoof/"+spoof.name, func(t *testing.T) {
			_, spoofHandles := stageTestMediaHandles(t, req, []struct {
				name      string
				mediaType string
				data      []byte
			}{{spoof.file, spoof.mediaType, spoof.data}})
			item := MediaItem{Kind: spoof.kind, Handle: spoofHandles[0], Name: spoof.file, MediaType: spoof.mediaType, Size: int64(len(spoof.data))}
			if req.Accept(MediaPickResult{Items: []MediaItem{item}}) == nil {
				t.Fatalf("accepted spoofed media %s", spoof.name)
			}
		})
	}
}

func TestMediaContainerAllowlistAndEBMLStrictness(t *testing.T) {
	req := MediaPickRequest{Title: "Choose media", Kinds: []MediaKind{MediaPhoto, MediaVideo}, MaxItems: 2, MaxItemBytes: 1 << 20, MaxTotalBytes: 2 << 20}
	webm8ByteVint := []byte{0x1A, 0x45, 0xDF, 0xA3, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0B, 0x42, 0x86, 0x81, 0x01, 0x42, 0x82, 0x84, 'w', 'e', 'b', 'm'}
	for _, valid := range []struct {
		name      string
		file      string
		mediaType string
		data      []byte
	}{
		{"mp4 isom", "a.mp4", "video/mp4", testFTYPBytes("isom", "isom", "iso2")},
		{"mp4 mp42", "b.mp4", "video/mp4", testFTYPBytes("mp42", "isom", "mp42")},
		{"mp4 avc1", "c.mp4", "video/mp4", testFTYPBytes("avc1", "isom")},
		{"mp4 M4V ", "d.m4v", "video/mp4", testFTYPBytes("M4V ", "M4V ", "isom")},
		{"mov qt  ", "e.mov", "video/quicktime", testFTYPBytes("qt  ", "qt  ")},
		{"webm 1-byte vint", "f.webm", "video/webm", testWebMBytes()},
		{"webm 8-byte vint", "g.webm", "video/webm", webm8ByteVint},
	} {
		t.Run("accept/"+valid.name, func(t *testing.T) {
			_, handles := stageTestMediaHandles(t, req, []struct {
				name      string
				mediaType string
				data      []byte
			}{{valid.file, valid.mediaType, valid.data}})
			item := MediaItem{Kind: MediaVideo, Handle: handles[0], Name: valid.file, MediaType: valid.mediaType, Size: int64(len(valid.data))}
			if err := req.Accept(MediaPickResult{Items: []MediaItem{item}}); err != nil {
				t.Fatalf("valid %s rejected: %v", valid.name, err)
			}
		})
	}
	truncatedFtyp := testFTYPBytes("isom", "mp42")
	binary.BigEndian.PutUint32(truncatedFtyp[0:4], 32)
	truncatedEBML := []byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42, 0x86, 0x81, 0x01, 0x42, 0x82, 0x84, 'w', 'e', 'b', 'm'}
	noDocTypeEBML := []byte{0x1A, 0x45, 0xDF, 0xA3, 0x84, 0x42, 0x86, 0x81, 0x01}
	for _, bad := range []struct {
		name      string
		file      string
		mediaType string
		data      []byte
	}{
		{"ftypheic as mp4", "a.mp4", "video/mp4", testFTYPBytes("heic", "mif1", "heic")},
		{"ftypmif1 as mp4", "b.mp4", "video/mp4", testFTYPBytes("mif1", "heic")},
		{"ftypavif as mp4", "c.mp4", "video/mp4", testFTYPBytes("avif", "mif1", "avif")},
		{"ftypM4A  as mp4", "d.mp4", "video/mp4", testFTYPBytes("M4A ", "M4A ", "isom")},
		{"ftypXXXX as mp4", "e.mp4", "video/mp4", testFTYPBytes("XXXX", "isom")},
		{"isom with heic compat as mp4", "f.mp4", "video/mp4", testFTYPBytes("isom", "heic")},
		{"isom with avif compat as mp4", "g.mp4", "video/mp4", testFTYPBytes("isom", "avif")},
		{"isom with mif1 compat as mp4", "h.mp4", "video/mp4", testFTYPBytes("isom", "mif1")},
		{"isom with M4A compat as mp4", "i.mp4", "video/mp4", testFTYPBytes("isom", "M4A ")},
		{"truncated ftyp box", "j.mp4", "video/mp4", truncatedFtyp},
		{"short 12-byte ftyp", "k.mp4", "video/mp4", []byte{0, 0, 0, 12, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}},
		{"matroska as webm", "l.webm", "video/webm", testEBMLHeaderBytes("matroska")},
		{"4-byte ebml stub as webm", "m.webm", "video/webm", []byte{0x1A, 0x45, 0xDF, 0xA3}},
		{"truncated ebml header as webm", "n.webm", "video/webm", truncatedEBML},
		{"ebml without doctype as webm", "o.webm", "video/webm", noDocTypeEBML},
	} {
		t.Run("reject/"+bad.name, func(t *testing.T) {
			_, handles := stageTestMediaHandles(t, req, []struct {
				name      string
				mediaType string
				data      []byte
			}{{bad.file, bad.mediaType, bad.data}})
			item := MediaItem{Kind: MediaVideo, Handle: handles[0], Name: bad.file, MediaType: bad.mediaType, Size: int64(len(bad.data))}
			if req.Accept(MediaPickResult{Items: []MediaItem{item}}) == nil {
				t.Fatalf("accepted invalid container %s", bad.name)
			}
		})
	}
}

func TestMediaPhotoHeaderValidationWhenMaxImageDimensionZero(t *testing.T) {
	req := MediaPickRequest{
		Title:             "Photos without dim cap",
		Kinds:             []MediaKind{MediaPhoto},
		MaxItems:          2,
		MaxItemBytes:      1 << 20,
		MaxTotalBytes:     2 << 20,
		MaxImageDimension: 0,
	}
	validJPG := testEncodedJPEG(t, 16, 12)
	truncatedJPG := []byte{0xFF, 0xD8, 0xFF}
	chunklessWebP := []byte{'R', 'I', 'F', 'F', 0x04, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P'}
	corruptPNG := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x00, 'B', 'A', 'D', '!'}
	oversizedWebP := testVP8XWebP(MaxMediaDimension+1, 16)
	oversizedJPG := testJPEGSOFBytes(MaxMediaDimension+1, 16)
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{"valid_with_dims", 16, 12},
		{"valid_omitted_dims", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, handles := stageTestMediaHandles(t, req, []struct {
				name      string
				mediaType string
				data      []byte
			}{{"ok.jpg", "image/jpeg", validJPG}})
			item := MediaItem{Kind: MediaPhoto, Handle: handles[0], Name: "ok.jpg", MediaType: "image/jpeg", Size: int64(len(validJPG)), Width: tc.w, Height: tc.h}
			if err := req.Accept(MediaPickResult{Items: []MediaItem{item}}); err != nil {
				t.Fatalf("valid photo (%s) rejected with MaxImageDimension=0: %v", tc.name, err)
			}
		})
	}
	for _, tc := range []struct {
		name      string
		file      string
		mediaType string
		data      []byte
		width     int
		height    int
	}{
		{"truncated 3-byte jpeg", "trunc.jpg", "image/jpeg", truncatedJPG, 1920, 1080},
		{"truncated 3-byte jpeg omitted dims", "trunc0.jpg", "image/jpeg", truncatedJPG, 0, 0},
		{"12-byte chunkless webp", "empty.webp", "image/webp", chunklessWebP, 0, 0},
		{"corrupt png", "bad.png", "image/png", corruptPNG, 0, 0},
		{"forged 1920x1080 on 16x12 jpeg", "forged.jpg", "image/jpeg", validJPG, 1920, 1080},
		{"webp over 16384 dimension", "huge.webp", "image/webp", oversizedWebP, 0, 0},
		{"jpeg over 16384 dimension", "huge.jpg", "image/jpeg", oversizedJPG, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, handles := stageTestMediaHandles(t, req, []struct {
				name      string
				mediaType string
				data      []byte
			}{{tc.file, tc.mediaType, tc.data}})
			item := MediaItem{
				Kind:      MediaPhoto,
				Handle:    handles[0],
				Name:      tc.file,
				MediaType: tc.mediaType,
				Size:      int64(len(tc.data)),
				Width:     tc.width,
				Height:    tc.height,
			}
			if req.Accept(MediaPickResult{Items: []MediaItem{item}}) == nil {
				t.Fatalf("accepted invalid photo %s when MaxImageDimension == 0", tc.name)
			}
		})
	}
}
