package photos

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func testEncodedJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testEncodedPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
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
	body := []byte{
		0x42, 0x86, 0x81, 0x01, // EBMLVersion = 1
		0x42, 0xF7, 0x81, 0x01, // EBMLReadVersion = 1
		0x42, 0xF2, 0x81, 0x04, // EBMLMaxIDLength = 4
		0x42, 0xF3, 0x81, 0x08, // EBMLMaxSizeLength = 8
		0x42, 0x82, byte(0x80 | len(docType)),
	}
	body = append(body, []byte(docType)...)
	body = append(body,
		0x42, 0x87, 0x81, 0x04, // DocTypeVersion = 4
		0x42, 0x85, 0x81, 0x02, // DocTypeReadVersion = 2
	)
	out := []byte{0x1A, 0x45, 0xDF, 0xA3, byte(0x80 | len(body))}
	return append(out, body...)
}

func testWebMBytes() []byte {
	return testEBMLHeaderBytes("webm")
}

func testJPEGSOFBytes(w, h int) []byte {
	return []byte{
		0xFF, 0xD8, // SOI
		0xFF, 0xC0, 0x00, 0x0B, 0x08, // SOF0, len=11, 8-bit
		byte(h >> 8), byte(h),
		byte(w >> 8), byte(w),
		0x01, 0x01, 0x11, 0x00, // 1 component
		0xFF, 0xD9, // EOI
	}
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
		if err := filebridge.BeginImport(id, dir, entry.name, entry.mediaType); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(id, entry.data); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishImport(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := filebridge.FinishMultiImport(id); err != nil {
		t.Fatal(err)
	}
	handles := transfer.BorrowMultiImport()
	if len(handles) != len(entries) {
		t.Fatalf("borrowed %d handles, want %d", len(handles), len(entries))
	}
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
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid mixed request rejected: %v", err)
	}
	if err := (MediaPickRequest{
		Title: "Videos", Kinds: []MediaKind{MediaVideo}, MaxItems: 1, MaxItemBytes: 1024, MaxTotalBytes: 1024,
	}).Validate(); err != nil {
		t.Fatalf("valid video-only request rejected: %v", err)
	}
	if (MediaPickRequest{
		Title: "Photos", Kinds: []MediaKind{MediaPhoto}, MaxItems: 4, MaxItemBytes: 1024, MaxTotalBytes: 4096,
	}).Validate() != nil {
		t.Fatal("valid photo-only request without MaxImageDimension rejected")
	}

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

	// AcceptFile checks allowlist, plain names, and extension consistency.
	photoOnly := MediaPickRequest{Title: "Photos", Kinds: []MediaKind{MediaPhoto}, MaxItems: 2, MaxItemBytes: 1024, MaxTotalBytes: 2048}
	for _, ok := range [][2]string{
		{"a.jpg", "image/jpeg"},
		{"a.JPEG", "image/jpeg"},
		{"b.png", "image/png"},
		{"c.webp", "image/webp"},
	} {
		if err := photoOnly.AcceptFile(ok[0], ok[1]); err != nil {
			t.Fatalf("photo-only rejected %v: %v", ok, err)
		}
	}
	for _, bad := range [][2]string{
		{"clip.mp4", "video/mp4"},
		{"a.png", "image/jpeg"},
		{"../a.jpg", "image/jpeg"},
		{"dir/a.jpg", "image/jpeg"},
		{".jpg", "image/jpeg"},
		{"a.gif", "image/gif"},
	} {
		if photoOnly.AcceptFile(bad[0], bad[1]) == nil {
			t.Fatalf("photo-only accepted invalid file %v", bad)
		}
	}

	mixed := MediaPickRequest{Title: "Mixed", Kinds: []MediaKind{MediaPhoto, MediaVideo}, MaxItems: 3, MaxItemBytes: 1024, MaxTotalBytes: 2048}
	for _, ok := range [][2]string{
		{"clip.mp4", "video/mp4"},
		{"clip.m4v", "video/mp4"},
		{"movie.mov", "video/quicktime"},
		{"stream.webm", "video/webm"},
	} {
		if err := mixed.AcceptFile(ok[0], ok[1]); err != nil {
			t.Fatalf("mixed rejected %v: %v", ok, err)
		}
	}

	// Strict JSON decoding must reject path / URI fields.
	for _, raw := range []string{
		`{"title":"Pick","kinds":["photo"],"maxItems":1,"maxItemBytes":10,"maxTotalBytes":10,"path":"/sdcard/DCIM"}`,
		`{"title":"Pick","kinds":["photo"],"maxItems":1,"maxItemBytes":10,"maxTotalBytes":10,"uri":"content://media/1"}`,
	} {
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(new(MediaPickRequest)) == nil {
			t.Fatalf("accepted unknown field in MediaPickRequest JSON: %s", raw)
		}
	}
	for _, raw := range []string{
		`{"items":[{"kind":"photo","name":"a.jpg","mediaType":"image/jpeg","size":10,"path":"/tmp/a.jpg"}]}`,
		`{"items":[{"kind":"photo","name":"a.jpg","mediaType":"image/jpeg","size":10,"uri":"content://media/1"}]}`,
	} {
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(new(MediaPickResult)) == nil {
			t.Fatalf("accepted unknown field in MediaPickResult JSON: %s", raw)
		}
	}
}

func TestMediaPickResultAndHandleAcceptance(t *testing.T) {
	jpgBytes := testEncodedJPEG(t, 16, 12)
	pngBytes := testEncodedPNG(t, 14, 10)
	webpBytes := testVP8XWebP(256, 128) // exercises byte 0xFF + 1 precedence edge!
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
	if err := req.Accept(result); err != nil {
		t.Fatalf("valid mixed MediaPickResult rejected: %v", err)
	}
	// Verify handle remains readable after Accept.
	rc, err := handles[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	readBack, err := io.ReadAll(rc)
	rc.Close()
	if err != nil || !bytes.Equal(readBack, jpgBytes) {
		t.Fatalf("streamed JPEG handle content mismatch")
	}

	// Disallowed kind: video item in photo-only request.
	photoOnly := MediaPickRequest{Title: "Photos", Kinds: []MediaKind{MediaPhoto}, MaxItems: 2, MaxItemBytes: 1 << 20, MaxTotalBytes: 2 << 20}
	if photoOnly.Accept(MediaPickResult{Items: []MediaItem{result.Items[3]}}) == nil {
		t.Fatal("photo-only request accepted video item")
	}

	// Over MaxItems.
	maxTwo := req
	maxTwo.MaxItems = 2
	if maxTwo.Accept(result) == nil {
		t.Fatal("accepted more items than MaxItems")
	}

	// Over MaxItemBytes and MaxTotalBytes.
	tightItem := req
	tightItem.MaxItemBytes = int64(len(jpgBytes) - 1)
	if tightItem.Accept(MediaPickResult{Items: []MediaItem{result.Items[0]}}) == nil {
		t.Fatal("accepted item exceeding MaxItemBytes")
	}
	tightTotal := req
	tightTotal.MaxTotalBytes = int64(len(jpgBytes) + len(pngBytes) - 1)
	tightTotal.MaxItemBytes = int64(len(jpgBytes))
	if tightTotal.Accept(MediaPickResult{Items: []MediaItem{result.Items[0], result.Items[1]}}) == nil {
		t.Fatal("accepted batch exceeding MaxTotalBytes")
	}

	// Missing handle.
	noHandle := result.Items[0]
	noHandle.Handle = nil
	if req.Accept(MediaPickResult{Items: []MediaItem{noHandle}}) == nil {
		t.Fatal("accepted item without Handle")
	}

	// Photo with duration or half-zero dimensions or mismatched actual dimensions.
	photoDuration := result.Items[0]
	photoDuration.DurationMillis = 100
	if req.Accept(MediaPickResult{Items: []MediaItem{photoDuration}}) == nil {
		t.Fatal("accepted photo with non-zero DurationMillis")
	}
	halfDims := result.Items[0]
	halfDims.Height = 0
	if req.Accept(MediaPickResult{Items: []MediaItem{halfDims}}) == nil {
		t.Fatal("accepted item with Width>0 and Height==0")
	}
	wrongDims := result.Items[0]
	wrongDims.Width, wrongDims.Height = 8, 8
	if req.Accept(MediaPickResult{Items: []MediaItem{wrongDims}}) == nil {
		t.Fatal("accepted photo whose reported dimensions did not match actual image")
	}
	smallDimCap := req
	smallDimCap.MaxImageDimension = 100
	if smallDimCap.Accept(MediaPickResult{Items: []MediaItem{result.Items[2]}}) == nil {
		t.Fatal("accepted 256x128 WebP exceeding MaxImageDimension=100")
	}

	// Spoofed container magic bytes rejected by Accept.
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
			item := MediaItem{
				Kind:      spoof.kind,
				Handle:    spoofHandles[0],
				Name:      spoof.file,
				MediaType: spoof.mediaType,
				Size:      int64(len(spoof.data)),
			}
			if req.Accept(MediaPickResult{Items: []MediaItem{item}}) == nil {
				t.Fatalf("accepted spoofed media %s", spoof.name)
			}
		})
	}
}

func TestMediaContainerAllowlistAndEBMLStrictness(t *testing.T) {
	req := MediaPickRequest{
		Title:         "Choose media",
		Kinds:         []MediaKind{MediaPhoto, MediaVideo},
		MaxItems:      2,
		MaxItemBytes:  1 << 20,
		MaxTotalBytes: 2 << 20,
	}

	// Valid MP4 major brands, QuickTime, and WebM (both 1-byte and 8-byte VINT sizes).
	webm8ByteVint := []byte{
		0x1A, 0x45, 0xDF, 0xA3,
		0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0B, // 8-byte VINT size = 11
		0x42, 0x86, 0x81, 0x01, // EBMLVersion = 1
		0x42, 0x82, 0x84, 'w', 'e', 'b', 'm', // DocType = "webm"
	}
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
			item := MediaItem{
				Kind:      MediaVideo,
				Handle:    handles[0],
				Name:      valid.file,
				MediaType: valid.mediaType,
				Size:      int64(len(valid.data)),
			}
			if err := req.Accept(MediaPickResult{Items: []MediaItem{item}}); err != nil {
				t.Fatalf("valid %s rejected: %v", valid.name, err)
			}
		})
	}

	// Non-video ISO-BMFF brands, unknown ftyp brands, malformed ftyp boxes, Matroska, and truncated EBML rejected.
	truncatedFtyp := testFTYPBytes("isom", "mp42")
	binary.BigEndian.PutUint32(truncatedFtyp[0:4], 32) // claims 32 bytes in a 20-byte buffer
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
			item := MediaItem{
				Kind:      MediaVideo,
				Handle:    handles[0],
				Name:      bad.file,
				MediaType: bad.mediaType,
				Size:      int64(len(bad.data)),
			}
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

	// Valid photo with MaxImageDimension == 0 is accepted (both with accurate dims and omitted dims).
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
			item := MediaItem{
				Kind:      MediaPhoto,
				Handle:    handles[0],
				Name:      "ok.jpg",
				MediaType: "image/jpeg",
				Size:      int64(len(validJPG)),
				Width:     tc.w,
				Height:    tc.h,
			}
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
