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

func testMP4Bytes(brand string) []byte {
	buf := make([]byte, 24)
	binary.BigEndian.PutUint32(buf[0:4], 24)
	copy(buf[4:8], "ftyp")
	copy(buf[8:12], brand)
	copy(buf[16:20], "isom")
	return buf
}

func testWebMBytes() []byte {
	return []byte{0x1A, 0x45, 0xDF, 0xA3, 0x8B, 0x42, 0x86, 0x81, 0x01, 0x42, 0x82, 0x84, 'w', 'e', 'b', 'm'}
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

	noDimensionCap := req
	noDimensionCap.MaxImageDimension = 0
	if noDimensionCap.Accept(MediaPickResult{Items: []MediaItem{wrongDims}}) == nil {
		t.Fatal("accepted a photo with false dimensions and no application dimension cap")
	}
	oversizedWebP := testVP8XWebP(MaxMediaDimension+1, 128)
	matroska := []byte{0x1A, 0x45, 0xDF, 0xA3, 0x8B, 0x42, 0x82, 0x88, 'm', 'a', 't', 'r', 'o', 's', 'k', 'a'}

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
		{"heic as mp4", MediaVideo, "fake.mp4", "video/mp4", testMP4Bytes("heic")},
		{"avif as mp4", MediaVideo, "fake.mp4", "video/mp4", testMP4Bytes("avif")},
		{"m4a as mp4", MediaVideo, "fake.mp4", "video/mp4", testMP4Bytes("M4A ")},
		{"mp4 as mov", MediaVideo, "fake.mov", "video/quicktime", mp4Bytes},
		{"jpeg as webm", MediaVideo, "fake.webm", "video/webm", jpgBytes},
		{"mp4 as webp", MediaPhoto, "fake.webp", "image/webp", mp4Bytes},
		{"matroska as webm", MediaVideo, "fake.webm", "video/webm", matroska},
		{"truncated webm", MediaVideo, "fake.webm", "video/webm", webmBytes[:4]},
		{"truncated jpeg", MediaPhoto, "fake.jpg", "image/jpeg", jpgBytes[:3]},
		{"chunkless webp", MediaPhoto, "fake.webp", "image/webp", webpBytes[:12]},
		{"huge webp", MediaPhoto, "fake.webp", "image/webp", oversizedWebP},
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
			if noDimensionCap.Accept(MediaPickResult{Items: []MediaItem{item}}) == nil {
				t.Fatalf("accepted spoofed media %s", spoof.name)
			}
		})
	}
}
