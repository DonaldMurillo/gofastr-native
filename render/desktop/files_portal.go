package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"mime"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
)

const (
	portalBusName              = "org.freedesktop.portal.Desktop"
	portalObjectPath           = "/org/freedesktop/portal/desktop"
	portalFileChooserInterface = "org.freedesktop.portal.FileChooser"
	portalRequestInterface     = "org.freedesktop.portal.Request"
	portalRequestPathNamespace = "/org/freedesktop/portal/desktop/request"
	portalRequestPathPrefix    = portalRequestPathNamespace + "/"

	portalResponseSuccess   uint32 = 0
	portalResponseCancelled uint32 = 1
	portalResponseOther     uint32 = 2

	portalFilterGlob uint32 = 0
	portalFilterMIME uint32 = 1

	portalProbeTimeout   = 2 * time.Second
	portalConnectTimeout = 2 * time.Second
	portalCloseTimeout   = 2 * time.Second
)

// portalFilterRule is one rule in org.freedesktop.portal.FileChooser filters,
// D-Bus signature (us).
type portalFilterRule struct {
	Type    uint32
	Pattern string
}

// portalFilter is one entry in org.freedesktop.portal.FileChooser filters,
// D-Bus signature (sa(us)). A slice encodes as a(sa(us)).
type portalFilter struct {
	Name  string
	Rules []portalFilterRule
}

type portalOpenOptions struct {
	HandleToken string
	Modal       bool
	Multiple    bool
	Directory   bool
	Filters     []portalFilter
}

type portalSaveOptions struct {
	HandleToken string
	Modal       bool
	CurrentName string
	Filters     []portalFilter
}

type portalResponse struct {
	Path    string
	Code    uint32
	URIs    []string
	HasURIs bool
}

// portalProbeClient performs prompt-free session bus discovery for
// org.freedesktop.portal.Desktop and org.freedesktop.portal.FileChooser.
type portalProbeClient interface {
	NameHasOwner(ctx context.Context, name string) (bool, error)
	ListActivatableNames(ctx context.Context) ([]string, error)
	FileChooserVersion(ctx context.Context) (uint32, error)
	Close() error
}

// portalRequestClient runs one XDG Desktop Portal FileChooser request on a
// dedicated session bus connection.
type portalRequestClient interface {
	UniqueName() string
	SubscribeResponses(ctx context.Context, expectedPath string) (<-chan portalResponse, func(), error)
	OpenFile(ctx context.Context, parentWindow, title string, options portalOpenOptions) (string, error)
	SaveFile(ctx context.Context, parentWindow, title string, options portalSaveOptions) (string, error)
	CloseRequest(ctx context.Context, requestPath string) error
	Close() error
}

// portalFileChooserVersion checks the FileChooser version on a running or activatable
// portal frontend. Reading the property does not open a dialog.
func portalFileChooserVersion(ctx context.Context, connect func(context.Context) (portalProbeClient, error)) uint32 {
	if connect == nil || ctx == nil || ctx.Err() != nil {
		return 0
	}
	probeCtx, cancel := context.WithTimeout(ctx, portalProbeTimeout)
	defer cancel()
	client, err := connect(probeCtx)
	if err != nil || client == nil {
		return 0
	}
	defer client.Close()

	owned, err := client.NameHasOwner(probeCtx, portalBusName)
	if err != nil {
		return 0
	}
	if !owned {
		names, err := client.ListActivatableNames(probeCtx)
		if err != nil || !slices.Contains(names, portalBusName) {
			return 0
		}
	}
	version, err := client.FileChooserVersion(probeCtx)
	if err != nil || probeCtx.Err() != nil {
		return 0
	}
	return version
}

func buildPortalFileDialogs(ctx context.Context, version uint32, connect func(context.Context) (portalRequestClient, error)) fileDialogs {
	if version == 0 || connect == nil {
		return fileDialogs{}
	}
	return newPortalFileChooser(ctx, connect).dialogs(version)
}

// portalFileChooser drives org.freedesktop.portal.FileChooser dialogs tied to
// a window's lifecycle context and tracks at most one unsettled multi-import
// ticket for that window.
type portalFileChooser struct {
	ctx         context.Context
	cancel      context.CancelFunc
	connect     func(context.Context) (portalRequestClient, error)
	newToken    func() (string, error)
	resolvePath func(string) string // test hook when running on non-POSIX hosts

	mu          sync.Mutex
	closed      bool
	multiTicket string
}

func newPortalFileChooser(ctx context.Context, connect func(context.Context) (portalRequestClient, error)) *portalFileChooser {
	if ctx == nil {
		ctx = context.Background()
	}
	child, cancel := context.WithCancel(ctx)
	return &portalFileChooser{
		ctx:      child,
		cancel:   cancel,
		connect:  connect,
		newToken: newPortalHandleToken,
	}
}

func (c *portalFileChooser) dialogs(version uint32) fileDialogs {
	dialogs := fileDialogs{
		choose:         c.choose,
		chooseStream:   c.chooseStream,
		chooseMultiple: c.chooseMultiple,
		async:          true,
		close:          c.close,
	}
	// FileChooser.OpenFile gained the directory option in version 3.
	if version >= 3 {
		dialogs.transferFolder = winhost.TransferPortalFolderImport
	}
	return dialogs
}

func (c *portalFileChooser) close() {
	c.mu.Lock()
	c.closed = true
	ticket := c.multiTicket
	c.multiTicket = ""
	c.mu.Unlock()
	c.cancel()
	if ticket != "" {
		filebridge.Release(ticket)
	}
}

func (c *portalFileChooser) trackMultiTicket(id string) bool {
	c.mu.Lock()
	if c.closed || filebridge.Check(id) != nil {
		c.mu.Unlock()
		return false
	}
	previous := c.multiTicket
	c.multiTicket = id
	c.mu.Unlock()
	if previous != "" && previous != id {
		filebridge.Release(previous)
	}
	return true
}

func (c *portalFileChooser) choose(request nativeui.FileRequest) (string, nativeui.EffectStatus) {
	if request.MultiPick != nil || request.FolderPick != nil {
		return "", nativeui.EffectFailed
	}
	paths, status := c.runDialog("", request)
	if status != nativeui.EffectCompleted {
		return "", status
	}
	return paths[0], status
}

func (c *portalFileChooser) chooseStream(id string, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
	if request.MultiPick != nil {
		return "", nativeui.EffectFailed
	}
	if request.FolderPick != nil {
		if request.FolderPick.Validate() != nil {
			return "", nativeui.EffectFailed
		}
		if !c.trackMultiTicket(id) {
			return "", nativeui.EffectCancelled
		}
	}
	paths, status := c.runDialog(id, request)
	if status != nativeui.EffectCompleted {
		return "", status
	}
	return paths[0], status
}

func (c *portalFileChooser) chooseMultiple(id string, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
	if request.MultiPick == nil || request.MultiPick.Validate() != nil {
		return nil, nativeui.EffectFailed
	}
	if !c.trackMultiTicket(id) {
		return nil, nativeui.EffectCancelled
	}
	return c.runDialog(id, request)
}

type portalDialogSpec struct {
	save     bool
	multiple bool
	maxFiles int
	title    string
	openOpts portalOpenOptions
	saveOpts portalSaveOptions
}

func buildPortalDialogSpec(request nativeui.FileRequest, token string) (portalDialogSpec, bool) {
	switch {
	case request.Pick != nil:
		if request.Pick.Title == "" {
			return portalDialogSpec{}, false
		}
		return portalDialogSpec{
			maxFiles: 1,
			title:    request.Pick.Title,
			openOpts: portalOpenOptions{
				HandleToken: token,
				Modal:       true,
				Multiple:    false,
				Filters:     portalFiltersForExtensions(request.Pick.Extensions),
			},
		}, true
	case request.StreamPick != nil:
		if request.StreamPick.Title == "" {
			return portalDialogSpec{}, false
		}
		return portalDialogSpec{
			maxFiles: 1,
			title:    request.StreamPick.Title,
			openOpts: portalOpenOptions{
				HandleToken: token,
				Modal:       true,
				Multiple:    false,
				Filters:     portalFiltersForExtensions(request.StreamPick.Extensions),
			},
		}, true
	case request.FolderPick != nil:
		if request.FolderPick.Validate() != nil {
			return portalDialogSpec{}, false
		}
		return portalDialogSpec{
			title:    request.FolderPick.Title,
			maxFiles: 1,
			openOpts: portalOpenOptions{HandleToken: token, Modal: true, Directory: true},
		}, true
	case request.MultiPick != nil:
		if request.MultiPick.Validate() != nil {
			return portalDialogSpec{}, false
		}
		return portalDialogSpec{
			multiple: true,
			maxFiles: request.MultiPick.MaxFiles,
			title:    request.MultiPick.Title,
			openOpts: portalOpenOptions{
				HandleToken: token,
				Modal:       true,
				Multiple:    true,
				Filters:     portalFiltersForExtensions(request.MultiPick.Extensions),
			},
		}, true
	case request.Export != nil:
		name := sanitizePortalFileName(request.Export.Name)
		return portalDialogSpec{
			save:     true,
			maxFiles: 1,
			title:    "Save file",
			saveOpts: portalSaveOptions{
				HandleToken: token,
				Modal:       true,
				CurrentName: name,
				Filters:     portalFiltersForSave(name, request.Export.MediaType),
			},
		}, true
	case request.StreamExport != nil:
		name := sanitizePortalFileName(request.StreamExport.Name)
		return portalDialogSpec{
			save:     true,
			maxFiles: 1,
			title:    "Save file",
			saveOpts: portalSaveOptions{
				HandleToken: token,
				Modal:       true,
				CurrentName: name,
				Filters:     portalFiltersForSave(name, request.StreamExport.MediaType),
			},
		}, true
	default:
		return portalDialogSpec{}, false
	}
}

func (c *portalFileChooser) runDialog(id string, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
	var ticketDone <-chan struct{}
	if id != "" {
		ticketDone = filebridge.Done(id)
	}
	if c.ctx.Err() != nil || ticketCancelled(ticketDone) {
		return nil, nativeui.EffectCancelled
	}

	tokenFn := c.newToken
	if tokenFn == nil {
		tokenFn = newPortalHandleToken
	}
	token, err := tokenFn()
	if err != nil || !isValidPortalToken(token) {
		return nil, nativeui.EffectFailed
	}

	spec, ok := buildPortalDialogSpec(request, token)
	if !ok {
		return nil, nativeui.EffectFailed
	}

	callCtx, cancelCall := context.WithCancel(c.ctx)
	defer cancelCall()
	if ticketDone != nil {
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			select {
			case <-ticketDone:
				cancelCall()
			case <-stop:
			}
		}()
	}

	client, err := c.connect(callCtx)
	if err != nil || client == nil {
		if c.ctx.Err() != nil || ticketCancelled(ticketDone) {
			return nil, nativeui.EffectCancelled
		}
		return nil, nativeui.EffectFailed
	}
	defer client.Close()

	expectedPath, ok := portalRequestPath(client.UniqueName(), token)
	if !ok {
		return nil, nativeui.EffectFailed
	}

	// Subscribe to org.freedesktop.portal.Request.Response before calling
	// OpenFile or SaveFile so a fast portal response cannot race the wait.
	responses, unsubscribe, err := client.SubscribeResponses(callCtx, expectedPath)
	if err != nil || responses == nil {
		if c.ctx.Err() != nil || ticketCancelled(ticketDone) {
			return nil, nativeui.EffectCancelled
		}
		return nil, nativeui.EffectFailed
	}
	if unsubscribe != nil {
		defer unsubscribe()
	}

	var requestPath string
	if spec.save {
		requestPath, err = client.SaveFile(callCtx, "", spec.title, spec.saveOpts)
	} else {
		requestPath, err = client.OpenFile(callCtx, "", spec.title, spec.openOpts)
	}
	if err != nil {
		if c.ctx.Err() != nil || ticketCancelled(ticketDone) {
			closePortalRequest(client, expectedPath)
			return nil, nativeui.EffectCancelled
		}
		return nil, nativeui.EffectFailed
	}
	if !isValidPortalObjectPath(requestPath) {
		return nil, nativeui.EffectFailed
	}

	for {
		select {
		case resp, open := <-responses:
			if !open {
				if c.ctx.Err() != nil || ticketCancelled(ticketDone) {
					return nil, nativeui.EffectCancelled
				}
				return nil, nativeui.EffectFailed
			}
			if resp.Path != requestPath {
				continue
			}
			if c.ctx.Err() != nil || ticketCancelled(ticketDone) {
				return nil, nativeui.EffectCancelled
			}
			return c.parseResponse(resp, spec)
		case <-c.ctx.Done():
			closePortalRequest(client, requestPath)
			return nil, nativeui.EffectCancelled
		case <-ticketDone:
			closePortalRequest(client, requestPath)
			return nil, nativeui.EffectCancelled
		}
	}
}

func (c *portalFileChooser) parseResponse(resp portalResponse, spec portalDialogSpec) ([]string, nativeui.EffectStatus) {
	switch resp.Code {
	case portalResponseCancelled:
		return nil, nativeui.EffectCancelled
	case portalResponseSuccess:
		if !resp.HasURIs || len(resp.URIs) == 0 {
			return nil, nativeui.EffectFailed
		}
		if !spec.multiple && len(resp.URIs) != 1 {
			return nil, nativeui.EffectFailed
		}
		if spec.multiple && len(resp.URIs) > spec.maxFiles {
			return nil, nativeui.EffectFailed
		}
		paths := make([]string, 0, len(resp.URIs))
		for _, raw := range resp.URIs {
			decoded, err := decodePortalFileURI(raw)
			if err != nil {
				return nil, nativeui.EffectFailed
			}
			if c.resolvePath != nil {
				decoded = c.resolvePath(decoded)
			}
			paths = append(paths, decoded)
		}
		return paths, nativeui.EffectCompleted
	default:
		return nil, nativeui.EffectFailed
	}
}

func closePortalRequest(client portalRequestClient, requestPath string) {
	if client == nil || !isValidPortalObjectPath(requestPath) {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), portalCloseTimeout)
	defer cancel()
	_ = client.CloseRequest(closeCtx, requestPath)
}

func ticketCancelled(done <-chan struct{}) bool {
	if done == nil {
		return false
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func newPortalHandleToken() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "gofastr_" + hex.EncodeToString(raw[:]), nil
}

// portalSenderSegment converts a D-Bus unique name such as ":1.42" into the
// XDG Desktop Portal request path segment "1_42".
func portalSenderSegment(uniqueName string) (string, bool) {
	trimmed := strings.TrimPrefix(uniqueName, ":")
	if trimmed == "" || trimmed == uniqueName {
		return "", false
	}
	cleaned := strings.ReplaceAll(trimmed, ".", "_")
	if !isValidPortalToken(cleaned) {
		return "", false
	}
	return cleaned, true
}

func portalRequestPath(uniqueName, token string) (string, bool) {
	sender, ok := portalSenderSegment(uniqueName)
	if !ok || !isValidPortalToken(token) {
		return "", false
	}
	return portalRequestPathPrefix + sender + "/" + token, true
}

func isValidPortalToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_') {
			return false
		}
	}
	return true
}

func isValidPortalObjectPath(p string) bool {
	if p == "" || p[0] != '/' {
		return false
	}
	if p == "/" {
		return true
	}
	if strings.HasSuffix(p, "/") {
		return false
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if !isValidPortalToken(seg) {
			return false
		}
	}
	return true
}

// sanitizePortalFileName extracts a safe basename for SaveFile current_name
// with no path separators, NULs, or control characters.
func sanitizePortalFileName(name string) string {
	if name == "" {
		return ""
	}
	// Take only the final segment across both POSIX and Windows separators.
	if idx := strings.LastIndexAny(name, `/\`); idx >= 0 {
		name = name[idx+1:]
	}
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if r == 0 || unicode.IsControl(r) || r == '/' || r == '\\' {
			continue
		}
		if b.Len()+len(string(r)) > 200 {
			break
		}
		b.WriteRune(r)
	}
	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return ""
	}
	return cleaned
}

func validPortalExtension(ext string) bool {
	if len(ext) < 2 || len(ext) > 16 || ext[0] != '.' {
		return false
	}
	if strings.ContainsAny(ext[1:], `./\,;*?[] `) || strings.ContainsFunc(ext, unicode.IsControl) {
		return false
	}
	return true
}

func portalFiltersForExtensions(extensions []string) []portalFilter {
	if len(extensions) == 0 {
		return nil
	}
	var labels []string
	var rules []portalFilterRule
	seenLabel := map[string]bool{}
	seenRule := map[portalFilterRule]bool{}
	addGlob := func(pattern string) {
		rule := portalFilterRule{Type: portalFilterGlob, Pattern: pattern}
		if !seenRule[rule] {
			seenRule[rule] = true
			rules = append(rules, rule)
		}
	}
	for _, ext := range extensions {
		if !validPortalExtension(ext) {
			continue
		}
		lower := strings.ToLower(ext)
		if !seenLabel[lower] {
			seenLabel[lower] = true
			labels = append(labels, "*"+lower)
		}
		addGlob("*" + lower)
		if upper := strings.ToUpper(ext); upper != lower {
			addGlob("*" + upper)
		}
		if ext != lower && ext != strings.ToUpper(ext) {
			addGlob("*" + ext)
		}
	}
	if len(rules) == 0 {
		return nil
	}
	return []portalFilter{{Name: strings.Join(labels, ", "), Rules: rules}}
}

func portalFiltersForSave(name, mediaType string) []portalFilter {
	var rules []portalFilterRule
	seen := map[portalFilterRule]bool{}
	add := func(rule portalFilterRule) {
		if !seen[rule] {
			seen[rule] = true
			rules = append(rules, rule)
		}
	}
	label := ""
	if ext := path.Ext(name); validPortalExtension(ext) {
		lower := strings.ToLower(ext)
		label = "*" + lower
		add(portalFilterRule{Type: portalFilterGlob, Pattern: "*" + lower})
		if upper := strings.ToUpper(ext); upper != lower {
			add(portalFilterRule{Type: portalFilterGlob, Pattern: "*" + upper})
		}
	}
	if mediaType != "" {
		if kind, _, err := mime.ParseMediaType(mediaType); err == nil && strings.Contains(kind, "/") && kind != "application/octet-stream" {
			add(portalFilterRule{Type: portalFilterMIME, Pattern: kind})
			if label == "" {
				label = kind
			}
		}
	}
	if len(rules) == 0 {
		return nil
	}
	return []portalFilter{{Name: label, Rules: rules}}
}

// decodePortalFileURI strictly validates and decodes a local file:// URI into
// an absolute POSIX filesystem path.
func decodePortalFileURI(raw string) (string, error) {
	if raw == "" || strings.ContainsRune(raw, '\x00') {
		return "", errors.New("portal: empty or NUL file URI")
	}
	authorityAndPath, ok := strings.CutPrefix(raw, "file://")
	if !ok {
		return "", errors.New("portal: non-file URI")
	}
	if strings.ContainsAny(raw, "?#") {
		return "", errors.New("portal: file URI contains a query or fragment delimiter")
	}
	authority, rawPath, _ := strings.Cut(authorityAndPath, "/")
	// Check the raw authority before percent decoding or Unicode case mapping.
	if strings.ContainsFunc(authority, func(r rune) bool { return r > unicode.MaxASCII }) ||
		(authority != "" && strings.ToLower(authority) != "localhost") {
		return "", errors.New("portal: remote file URI host is not allowed")
	}
	// RFC 8089 uses RFC 3986 path characters. Parse validates the percent escapes.
	if strings.ContainsFunc(rawPath, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			strings.ContainsRune("-._~!$&'()*+,;=:@/%", r))
	}) {
		return "", errors.New("portal: invalid unescaped character in file URI path")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("portal: malformed file URI")
	}
	lowerEscaped := strings.ToLower(u.EscapedPath())
	if strings.Contains(lowerEscaped, "%00") || strings.Contains(lowerEscaped, "%2f") {
		return "", errors.New("portal: invalid escape in file URI path")
	}
	decoded := u.Path
	if !strings.HasPrefix(decoded, "/") || strings.HasPrefix(decoded, "//") ||
		path.Clean(decoded) != decoded || decoded == "/" || strings.ContainsRune(decoded, '\x00') {
		return "", errors.New("portal: file URI must decode to an absolute local file path")
	}
	return decoded, nil
}
