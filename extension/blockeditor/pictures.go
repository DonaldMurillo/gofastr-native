package blockeditor

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // Registers the GIF header reader for checkPicture.
	"image/jpeg"
	_ "image/png" // Registers the PNG header reader for checkPicture.
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	_ "golang.org/x/image/webp" // Registers the WebP header reader for checkPicture.
)

// Bounds of the pictures an editor loads and adds.
const (
	// MaxPictureBytes bounds the bytes a PictureLoader may return.
	MaxPictureBytes = 8 * 1024 * 1024
	// MaxPicturePixels bounds width times height of a loaded picture. Editors
	// decode a picture smaller than that, to about the width of the screen.
	MaxPicturePixels = 40_000_000
	// MaxPictureUploadBytes bounds the JPEG a PictureUploader gets.
	MaxPictureUploadBytes = 4 * 1024 * 1024
	// MaxPictureUploadDimension bounds either edge of an added picture, in
	// pixels. Editors shrink larger ones before they send them.
	MaxPictureUploadDimension = 2048
	// MaxPictureNameBytes bounds the file name of an added picture.
	MaxPictureNameBytes = 255
	// MaxActivePictureSessions bounds the picture sessions open at once.
	MaxActivePictureSessions = 64
	// MaxPictureLoads bounds the loads of one session that run at once. More
	// wait their turn.
	MaxPictureLoads = 6
	// MaxPictureUploads bounds the uploads of one session that run at once.
	// One more is refused.
	MaxPictureUploads = 4
	// MaxPictureLoadTime is how long a PictureLoader may take, its wait for a
	// turn included, before its context is cancelled.
	MaxPictureLoadTime = time.Minute
	// MaxPictureUploadTime is how long a PictureUploader may take before its
	// context is cancelled.
	MaxPictureUploadTime = 5 * time.Minute
)

// ErrNoPicture is what a PictureLoader returns for an address it does not
// serve. The editor then shows the alt text and offers no retry.
var ErrNoPicture = errors.New("blockeditor: no picture for this address")

// PictureRequest asks a PictureLoader for one picture.
type PictureRequest struct {
	Session    string
	DocumentID string
	// Address is the address in the Markdown, at most MaxPictureAddressBytes.
	// It comes from the document, so treat it as untrusted: check that the
	// signed-in person may read it before fetching anything.
	Address string
}

// PictureData is a picture as a PictureLoader returns it.
type PictureData struct {
	// Data is a PNG, JPEG, GIF or WebP file of at most MaxPictureBytes and
	// MaxPicturePixels.
	Data []byte
	// MediaType is optional. When set it must name the type of Data.
	MediaType string
}

// PictureLoader returns the bytes of a picture in a document. It runs in Go,
// so it can use the app's sign-in. Context is cancelled when the editor no
// longer needs the picture or the session closes. Return ErrNoPicture for an
// address the app does not serve.
type PictureLoader func(ctx context.Context, req PictureRequest) (PictureData, error)

// PictureUpload is a picture someone added in an editor.
type PictureUpload struct {
	Session    string
	DocumentID string
	// Name is a plain file name ending in ".jpg".
	Name string
	// MediaType is always "image/jpeg".
	MediaType string
	// Data is a JPEG of at most MaxPictureUploadBytes, turned the right way
	// up, without Exif, XMP, IPTC or comment segments.
	Data          []byte
	Width, Height int
}

// UploadedPicture tells the editor how to write an added picture.
type UploadedPicture struct {
	// Address goes into the Markdown. It must be one plain line of at most
	// MaxPictureAddressBytes.
	Address string
	// Alt is optional alt text, one plain line of at most MaxPictureAltBytes.
	Alt string
}

// PictureUploader stores a picture and returns its address. Context is
// cancelled when the person cancels, leaves the document or the session
// closes. The editor then drops the picture, so a handler that already stored
// it may want to remove it.
type PictureUploader func(ctx context.Context, upload PictureUpload) (UploadedPicture, error)

// Pictures holds the functions of one picture session. Without Load, editors
// show alt text only. Without Upload, they offer no way to add a picture.
type Pictures struct {
	Load   PictureLoader
	Upload PictureUploader
}

type pictureSession struct {
	documentID string
	pictures   Pictures
	// running holds the cancel functions of loads and uploads by request ID.
	running map[string]context.CancelFunc
	loads   chan struct{}
	uploads int
}

var pictureRegistry = struct {
	mu       sync.Mutex
	sessions map[string]*pictureSession
}{sessions: make(map[string]*pictureSession)}

// RegisterPictures binds picture functions to documentID and returns an opaque
// token for Document.PictureSession, with a close function that cancels what
// is running and unregisters the session. Renderers get only the token:
// addresses are resolved, and credentials used, in Go. The token starts with
// "blu-" when pictures.Upload is set and with "blp-" otherwise.
func RegisterPictures(documentID string, pictures Pictures) (session string, close func(), err error) {
	if !behavior.SafeToken(documentID) || len(documentID) > MaxIDBytes {
		return "", nil, errors.New("blockeditor: invalid document id")
	}
	if pictures.Load == nil && pictures.Upload == nil {
		return "", nil, errors.New("blockeditor: nil picture functions")
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", nil, err
	}
	prefix := "blp-"
	if pictures.Upload != nil {
		prefix = "blu-"
	}
	id := prefix + hex.EncodeToString(token[:])
	entry := &pictureSession{
		documentID: documentID,
		pictures:   pictures,
		running:    make(map[string]context.CancelFunc),
		loads:      make(chan struct{}, MaxPictureLoads),
	}
	pictureRegistry.mu.Lock()
	defer pictureRegistry.mu.Unlock()
	if len(pictureRegistry.sessions) >= MaxActivePictureSessions {
		return "", nil, errors.New("blockeditor: too many active picture sessions")
	}
	pictureRegistry.sessions[id] = entry
	return id, func() {
		pictureRegistry.mu.Lock()
		var cancels []context.CancelFunc
		if pictureRegistry.sessions[id] == entry {
			delete(pictureRegistry.sessions, id)
			for _, cancel := range entry.running {
				cancels = append(cancels, cancel)
			}
			entry.running = make(map[string]context.CancelFunc)
		}
		pictureRegistry.mu.Unlock()
		for _, cancel := range cancels {
			cancel()
		}
	}, nil
}

func validPictureSession(session string) bool {
	return (strings.HasPrefix(session, "blp-") || strings.HasPrefix(session, "blu-")) && len(session) > 4 && behavior.SafeToken(session)
}

// pictureFailure is why a picture could not be loaded or added. status is the
// answer of WebViewPictureHandler.
type pictureFailure struct {
	status  int
	message string
}

func (f *pictureFailure) Error() string { return "blockeditor: " + f.message }

func pictureFailed(status int, message string) error {
	return &pictureFailure{status: status, message: message}
}

// begin registers a load or upload under its request ID. The returned function
// ends it.
func beginPicture(session, request string, upload bool) (*pictureSession, context.Context, func(), error) {
	limit := MaxPictureLoadTime
	if upload {
		limit = MaxPictureUploadTime
	}
	if !validPictureSession(session) || !validRevision(request) {
		return nil, nil, nil, pictureFailed(http.StatusBadRequest, "invalid picture request")
	}
	pictureRegistry.mu.Lock()
	defer pictureRegistry.mu.Unlock()
	entry, ok := pictureRegistry.sessions[session]
	if !ok {
		return nil, nil, nil, pictureFailed(http.StatusNotFound, "unknown picture session")
	}
	if _, busy := entry.running[request]; busy {
		return nil, nil, nil, pictureFailed(http.StatusConflict, "picture request already running")
	}
	if upload {
		if entry.pictures.Upload == nil {
			return nil, nil, nil, pictureFailed(http.StatusForbidden, "this document takes no pictures")
		}
		if entry.uploads >= MaxPictureUploads {
			return nil, nil, nil, pictureFailed(http.StatusTooManyRequests, "too many pictures are being added")
		}
		entry.uploads++
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	entry.running[request] = cancel
	return entry, ctx, func() {
		cancel()
		pictureRegistry.mu.Lock()
		defer pictureRegistry.mu.Unlock()
		if upload {
			entry.uploads--
		}
		if pictureRegistry.sessions[session] == entry {
			delete(entry.running, request)
		}
	}, nil
}

// LoadPicture asks the PictureLoader of session for address and checks what it
// returns: a PNG, JPEG, GIF or WebP file within MaxPictureBytes and
// MaxPicturePixels. request names the load for CancelPicture and must be
// unique among the running requests of the session. The renderers call it
// through blockeditorbind and WebViewPictureHandler. It returns ErrNoPicture
// when the session has no loader or the loader does not serve the address.
func LoadPicture(session, request, address string) (PictureData, error) {
	entry, ctx, end, err := beginPicture(session, request, false)
	if err != nil {
		return PictureData{}, err
	}
	defer end()
	if entry.pictures.Load == nil {
		return PictureData{}, ErrNoPicture
	}
	if address == "" || len(address) > MaxPictureAddressBytes || !plainLine(address, MaxPictureAddressBytes) {
		return PictureData{}, pictureFailed(http.StatusBadRequest, "invalid picture address")
	}
	select {
	case entry.loads <- struct{}{}:
		defer func() { <-entry.loads }()
	case <-ctx.Done():
		return PictureData{}, pictureFailed(http.StatusRequestTimeout, "picture cancelled")
	}
	data, err := entry.pictures.Load(ctx, PictureRequest{Session: session, DocumentID: entry.documentID, Address: address})
	if ctx.Err() != nil {
		return PictureData{}, pictureFailed(http.StatusRequestTimeout, "picture cancelled")
	}
	if errors.Is(err, ErrNoPicture) {
		return PictureData{}, ErrNoPicture
	}
	if err != nil {
		return PictureData{}, pictureFailed(http.StatusBadGateway, "picture could not be loaded")
	}
	mediaType, _, _, err := checkPicture(data.Data, MaxPictureBytes)
	if err != nil {
		return PictureData{}, err
	}
	if data.MediaType != "" && data.MediaType != mediaType {
		return PictureData{}, pictureFailed(http.StatusUnsupportedMediaType, "picture is not of its media type")
	}
	return PictureData{Data: data.Data, MediaType: mediaType}, nil
}

// checkPicture returns the media type and size of a raster picture. It reads
// the header only and goes by the bytes, never by a name or a declared type.
func checkPicture(data []byte, limit int) (mediaType string, width, height int, err error) {
	if len(data) == 0 {
		return "", 0, 0, pictureFailed(http.StatusUnsupportedMediaType, "picture is empty")
	}
	if len(data) > limit {
		return "", 0, 0, pictureFailed(http.StatusRequestEntityTooLarge, "picture is too large")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", 0, 0, pictureFailed(http.StatusUnsupportedMediaType, "picture is not a PNG, JPEG, GIF or WebP file")
	}
	switch format {
	case "png", "jpeg", "gif", "webp":
	default:
		return "", 0, 0, pictureFailed(http.StatusUnsupportedMediaType, "picture is not a PNG, JPEG, GIF or WebP file")
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > MaxPicturePixels/config.Height {
		return "", 0, 0, pictureFailed(http.StatusRequestEntityTooLarge, "picture has too many pixels")
	}
	return "image/" + format, config.Width, config.Height, nil
}

type uploadResult struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Address string `json:"address,omitempty"`
	Alt     string `json:"alt,omitempty"`
}

func marshalUpload(res uploadResult) string {
	encoded, err := json.Marshal(res)
	if err != nil {
		return `{"ok":false,"error":"picture could not be added"}`
	}
	return string(encoded)
}

// UploadPicture hands a picture someone added to the PictureUploader of
// session and returns compact JSON: {"ok":true,"address":"...","alt":"..."} or
// {"ok":false,"error":"..."}. data must be a JPEG within
// MaxPictureUploadBytes and MaxPictureUploadDimension that decodes completely.
// Its Exif, XMP, IPTC and comment segments are dropped first, which removes
// location data. request names the upload for CancelPicture.
func UploadPicture(session, request, name string, data []byte) string {
	res, err := uploadPicture(session, request, name, data)
	if err != nil {
		var failure *pictureFailure
		message := "picture could not be added"
		if errors.As(err, &failure) {
			message = failure.message
		}
		return marshalUpload(uploadResult{Error: sanitizeSaveError(message)})
	}
	return marshalUpload(uploadResult{OK: true, Address: res.Address, Alt: res.Alt})
}

func uploadPicture(session, request, name string, data []byte) (UploadedPicture, error) {
	entry, ctx, end, err := beginPicture(session, request, true)
	if err != nil {
		return UploadedPicture{}, err
	}
	defer end()
	if !validPictureName(name) {
		return UploadedPicture{}, pictureFailed(http.StatusBadRequest, "invalid picture name")
	}
	mediaType, width, height, err := checkPicture(data, MaxPictureUploadBytes)
	if err != nil {
		return UploadedPicture{}, err
	}
	if mediaType != "image/jpeg" {
		return UploadedPicture{}, pictureFailed(http.StatusUnsupportedMediaType, "picture is not a JPEG file")
	}
	// The header tells the size, so a picture over the bound is never decoded.
	if width > MaxPictureUploadDimension || height > MaxPictureUploadDimension {
		return UploadedPicture{}, pictureFailed(http.StatusRequestEntityTooLarge, "picture is too large")
	}
	clean, err := stripJPEGMetadata(data)
	if err != nil {
		return UploadedPicture{}, pictureFailed(http.StatusUnsupportedMediaType, "picture is not a JPEG file")
	}
	decoded, err := jpeg.Decode(bytes.NewReader(clean))
	if err != nil {
		return UploadedPicture{}, pictureFailed(http.StatusUnsupportedMediaType, "picture is not a JPEG file")
	}
	size := decoded.Bounds().Size()
	if size.X > MaxPictureUploadDimension || size.Y > MaxPictureUploadDimension {
		return UploadedPicture{}, pictureFailed(http.StatusRequestEntityTooLarge, "picture is too large")
	}
	stored, err := entry.pictures.Upload(ctx, PictureUpload{
		Session: session, DocumentID: entry.documentID, Name: name, MediaType: "image/jpeg",
		Data: clean, Width: size.X, Height: size.Y,
	})
	if ctx.Err() != nil {
		return UploadedPicture{}, pictureFailed(http.StatusRequestTimeout, "picture cancelled")
	}
	if err != nil {
		return UploadedPicture{}, pictureFailed(http.StatusBadGateway, "picture could not be added")
	}
	if strings.TrimSpace(stored.Address) == "" || !plainLine(stored.Address, MaxPictureAddressBytes) || !plainLine(stored.Alt, MaxPictureAltBytes) {
		return UploadedPicture{}, pictureFailed(http.StatusBadGateway, "the app returned no usable address")
	}
	return stored, nil
}

// validPictureName accepts a plain file name ending in ".jpg" or ".jpeg".
func validPictureName(name string) bool {
	lower := strings.ToLower(name)
	return name != "" && plainLine(name, MaxPictureNameBytes) && !strings.ContainsAny(name, `/\:`) &&
		!strings.HasPrefix(name, ".") && (strings.HasSuffix(lower, ".jpg") || strings.HasSuffix(lower, ".jpeg"))
}

// stripJPEGMetadata drops the segments that describe a photo instead of
// drawing it: Exif and XMP (APP1), IPTC (APP13), the other application
// segments except JFIF, ICC and Adobe color data, and comments.
func stripJPEGMetadata(data []byte) ([]byte, error) {
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return nil, errors.New("not a JPEG")
	}
	out := make([]byte, 0, len(data))
	out = append(out, 0xff, 0xd8)
	for i := 2; ; {
		if i+2 > len(data) || data[i] != 0xff {
			return nil, errors.New("broken JPEG segment")
		}
		marker := data[i+1]
		if marker == 0xff {
			i++
			continue
		}
		if marker == 0xd9 {
			// Nothing after the end of the picture is kept.
			return append(out, 0xff, 0xd9), nil
		}
		if i+4 > len(data) {
			return nil, errors.New("broken JPEG segment")
		}
		length := int(data[i+2])<<8 | int(data[i+3])
		if length < 2 || i+2+length > len(data) {
			return nil, errors.New("broken JPEG segment")
		}
		if marker == 0xda {
			// Picture data follows the header of a scan, up to the next marker
			// that is neither a stuffed byte nor a restart. Segments between
			// the scans of a progressive picture are checked like the others.
			end := i + 2 + length
			for end+1 < len(data) && !(data[end] == 0xff && data[end+1] != 0x00 && (data[end+1] < 0xd0 || data[end+1] > 0xd7)) {
				end++
			}
			if end+1 >= len(data) {
				return nil, errors.New("broken JPEG scan")
			}
			out = append(out, data[i:end]...)
			i = end
			continue
		}
		keep := marker != 0xfe && (marker < 0xe0 || marker > 0xef || marker == 0xe0 || marker == 0xe2 || marker == 0xee)
		if keep {
			out = append(out, data[i:i+2+length]...)
		}
		i += 2 + length
	}
}

// CancelPicture cancels the load or upload of session that request names.
func CancelPicture(session, request string) {
	cancelPicture(session, request)
}

func cancelPicture(session, request string) bool {
	if !validPictureSession(session) {
		return false
	}
	pictureRegistry.mu.Lock()
	entry, ok := pictureRegistry.sessions[session]
	var cancel context.CancelFunc
	if ok {
		cancel = entry.running[request]
	}
	pictureRegistry.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return ok
}

// WebViewPicturePath is where the WebView adapter asks Go for pictures and
// sends the ones someone adds. Mount WebViewPictureHandler there for POST:
//
//	app.Router().Post(blockeditor.WebViewPicturePath, blockeditor.WebViewPictureHandler())
const WebViewPicturePath = "/_blockeditor/picture"

// Headers of an upload to WebViewPictureHandler. The body is the JPEG.
const (
	webViewPictureSession = "Gofastr-Picture-Session"
	webViewPictureRequest = "Gofastr-Picture-Request"
	webViewPictureName    = "Gofastr-Picture-Name"
)

type webViewPictureRequestBody struct {
	Session string `json:"session"`
	Request string `json:"request"`
	Address string `json:"address,omitempty"`
	Cancel  bool   `json:"cancel,omitempty"`
}

// WebViewPictureHandler serves the pictures of the WebView adapter. A JSON
// body {session, request, address} is answered with the bytes of the picture,
// {session, request, cancel: true} cancels a request, and a body of type
// image/jpeg with the Gofastr-Picture-Session, Gofastr-Picture-Request and
// Gofastr-Picture-Name headers adds a picture.
//
// It accepts only POST, refuses requests a browser marks as coming from
// another site, caps bodies, sets Cache-Control: no-store and
// X-Content-Type-Options: nosniff on every answer and serves only PNG, JPEG,
// GIF and WebP. Like WebViewHandler it does not check who is signed in:
// whoever has a session token can load what its PictureLoader returns. Register
// one session per signed-in person and document, and close it when access
// ends.
func WebViewPictureHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set(webViewSaveHeader, "picture")
		fail := func(status int, message string) {
			h.Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, marshalUpload(uploadResult{Error: sanitizeSaveError(message)}))
		}
		failWith := func(err error) {
			var failure *pictureFailure
			switch {
			case errors.Is(err, ErrNoPicture):
				// The page shows the alt text and offers no retry.
				h.Set(webViewSaveHeader, "no-picture")
				fail(http.StatusNotFound, "no picture for this address")
			case errors.As(err, &failure):
				fail(failure.status, failure.message)
			default:
				fail(http.StatusInternalServerError, "picture failed")
			}
		}
		if r.Method != http.MethodPost {
			h.Set("Allow", http.MethodPost)
			fail(http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			fail(http.StatusForbidden, "pictures are served to this app only")
			return
		}
		contentType, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
		switch strings.TrimSpace(strings.ToLower(contentType)) {
		case "image/jpeg":
			body, err := io.ReadAll(io.LimitReader(r.Body, MaxPictureUploadBytes+1))
			if err != nil {
				fail(http.StatusBadRequest, "invalid picture request")
				return
			}
			if len(body) > MaxPictureUploadBytes {
				fail(http.StatusRequestEntityTooLarge, "picture is too large")
				return
			}
			name, err := url.PathUnescape(r.Header.Get(webViewPictureName))
			if err != nil {
				fail(http.StatusBadRequest, "invalid picture name")
				return
			}
			session, request := r.Header.Get(webViewPictureSession), r.Header.Get(webViewPictureRequest)
			// A page that goes away cancels what it asked for.
			defer context.AfterFunc(r.Context(), func() { cancelPicture(session, request) })()
			stored, err := uploadPicture(session, request, name, body)
			if err != nil {
				failWith(err)
				return
			}
			h.Set("Content-Type", "application/json; charset=utf-8")
			_, _ = io.WriteString(w, marshalUpload(uploadResult{OK: true, Address: stored.Address, Alt: stored.Alt}))
		case "application/json":
			body, err := io.ReadAll(io.LimitReader(r.Body, 16*1024+1))
			if err != nil || len(body) > 16*1024 {
				fail(http.StatusBadRequest, "invalid picture request")
				return
			}
			dec := json.NewDecoder(bytes.NewReader(body))
			dec.DisallowUnknownFields()
			var req webViewPictureRequestBody
			var trailing any
			if dec.Decode(&req) != nil || dec.Decode(&trailing) != io.EOF {
				fail(http.StatusBadRequest, "invalid picture request")
				return
			}
			if req.Cancel {
				if !cancelPicture(req.Session, req.Request) {
					fail(http.StatusNotFound, "unknown picture session")
					return
				}
				h.Set("Content-Type", "application/json; charset=utf-8")
				_, _ = io.WriteString(w, marshalUpload(uploadResult{OK: true}))
				return
			}
			defer context.AfterFunc(r.Context(), func() { cancelPicture(req.Session, req.Request) })()
			picture, err := LoadPicture(req.Session, req.Request, req.Address)
			if err != nil {
				failWith(err)
				return
			}
			h.Set("Content-Type", picture.MediaType)
			h.Set("Content-Length", fmt.Sprint(len(picture.Data)))
			h.Set("Content-Disposition", "inline")
			_, _ = w.Write(picture.Data)
		default:
			fail(http.StatusUnsupportedMediaType, "invalid picture request")
		}
	})
}
