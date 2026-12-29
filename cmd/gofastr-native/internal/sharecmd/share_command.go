package sharecmd

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/provision"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/report"
	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

const shareUsage = `Usage:
  gofastr-native share --platform android|android-device|ios-device --out <dir>
  gofastr-native share --file <app.apk|app.ipa> [--host <ip>] [--port 8787]
                       [--token <value>] [--one-time]
                       [--for 30m] [--name <title>] [--qr-invert] [--dry-run]
  iOS also needs one of:
                       --tls-cert <cert.pem> --tls-key <key.pem>
                       --public-url https://<your HTTPS address>

share serves one built app on the local network and prints a URL and a QR
code. Open it on a phone on the same network to download and install.

Android: the phone downloads the APK and installs it once you allow installs
from the browser ("Install unknown apps"). A release build signed with your
own key is the right thing to hand to other people.

iOS: only ad hoc or development IPAs from build --platform ios-device, and
only on devices listed in the provisioning profile. iOS installs over the
air only from HTTPS with a certificate the phone already trusts, so pass
--tls-cert/--tls-key, or --public-url when your own HTTPS proxy or tunnel
forwards to this server. share never installs certificates on a phone.

  --out         build directory with one top-level APK or IPA for --platform
  --file        select one .apk or .ipa instead of --platform and --out
  --host        address to listen on and put in the URL (default: this
                computer's private network address; alias --bind)
  --public-url  HTTPS address of your proxy or tunnel (alias --base-url)
  --port        port (default 8787; 0 picks a free one)
  --token       set the URL token (16-128 letters A-Z, a-z, digits, - or _)
  --one-time    expire the link on the first download, even if interrupted
  --for         stop after this long (default 30m; 0 serves until Ctrl-C)
  --name        override the app name on the download page
  --qr-invert   print the QR code for a light terminal background
  --dry-run     print the URL and what would be served, then exit

By default a random token protects each share. Requests without it get 404.
Nothing else on this computer is served.
`

type shareMeta struct {
	Title, ID, Version, BuildNumber, FileName, SHA256 string
	Size                                              int64
	IOS                                               bool
}

type ShareServer struct {
	Meta        shareMeta
	File        string
	Token       string
	oneTime     bool
	base        string
	mount       string
	hostWarning string
	Downloads   atomic.Int64
	active      atomic.Int64
	logMu       sync.Mutex
	Log         io.Writer
}

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return ShareWithListener(ctx, args, stdout, stderr, net.Listen)
}

func ShareWithListener(ctx context.Context, args []string, stdout, stderr io.Writer, listenTCP func(string, string) (net.Listener, error)) int {
	if cmdflags.IsHelpArg(args) {
		fmt.Fprint(stdout, shareUsage)
		return 0
	}
	fs := cmdflags.NewCmdFlagSet("share", shareUsage, stderr)
	var opts ShareOptions
	fs.StringVar(&opts.File, "file", "", "the .apk or .ipa to serve")
	fs.StringVar(&opts.Platform, "platform", "", "android, android-device or ios-device")
	fs.StringVar(&opts.Out, "out", "", "directory containing the built app")
	fs.StringVar(&opts.Host, "host", "", "address to listen on and advertise")
	fs.StringVar(&opts.Host, "bind", "", "alias for --host")
	fs.StringVar(&opts.Token, "token", "", "URL token (random by default)")
	fs.BoolVar(&opts.OneTime, "one-time", false, "expire the URL on the first download")
	fs.IntVar(&opts.Port, "port", 8787, "port; 0 picks a free one")
	fs.DurationVar(&opts.ServeFor, "for", 30*time.Minute, "stop after this long; 0 serves until Ctrl-C")
	fs.StringVar(&opts.Name, "name", "", "title on the download page")
	fs.StringVar(&opts.Cert, "tls-cert", "", "TLS certificate (PEM) the phone trusts")
	fs.StringVar(&opts.Key, "tls-key", "", "TLS private key (PEM)")
	fs.StringVar(&opts.BaseURL, "base-url", "", "HTTPS address your own proxy or tunnel forwards here")
	fs.StringVar(&opts.BaseURL, "public-url", "", "alias for --base-url")
	invert := fs.Bool("qr-invert", false, "QR code for a light terminal background")
	dry := fs.Bool("dry-run", false, "print the plan only")
	if code, done := cmdflags.ParseCmdFlags(fs, args, stderr, true); done {
		return code
	}
	srv, listen, err := PrepareShare(opts, systemInterfaces)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	srv.Log = stdout
	if *dry {
		PrintShare(stdout, srv, *invert, opts)
		fmt.Fprintf(stdout, "\n(dry run: would listen on %s; nothing was served)\n", listen)
		return 0
	}
	ln, err := listenTCP("tcp", listen)
	if err != nil {
		fmt.Fprintf(stderr, "listen on %s: %v (pick another --port or --host)\n", listen, err)
		return 1
	}
	remove, err := srv.Snapshot(ctx)
	if err != nil {
		ln.Close()
		if ctx.Err() != nil {
			fmt.Fprintln(stderr, "share stopped before it started serving")
			return 130
		}
		fmt.Fprintln(stderr, err)
		return 1
	}
	var removeOnce sync.Once
	removeCopy := func() { removeOnce.Do(remove) }
	defer removeCopy()
	signal.Ignore(syscall.SIGPIPE)
	ctx, stopServing := context.WithCancel(ctx)
	defer stopServing()
	out := &shareOutput{w: stdout, ctx: ctx, stop: stopServing}
	stdout, srv.Log = out, out
	if opts.Port == 0 && opts.BaseURL == "" {
		srv.base = shareBase(opts.Cert != "", ln.Addr().String(), srv.Token)
	}
	if opts.BaseURL != "" {
		fmt.Fprintf(stdout, "Forward your HTTPS proxy to http://%s\n", ln.Addr())
	}
	PrintShare(stdout, srv, *invert, opts)
	if opts.ServeFor > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.ServeFor)
		defer cancel()
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		if n := srv.active.Load(); n > 0 {
			srv.logf("\nStopping: letting %d download(s) in progress finish (up to %s)\n", n, shareGrace)
		}
		grace, cancel := context.WithTimeout(context.Background(), shareGrace)
		defer cancel()
		if hs.Shutdown(grace) != nil {
			_ = hs.Close()
		}
	}()
	if opts.Cert != "" {
		err = hs.ServeTLS(ln, opts.Cert, opts.Key)
	} else {
		err = hs.Serve(ln)
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(stderr, err)
		return 1
	}
	<-stopped
	removeCopy()
	fmt.Fprintf(stdout, "\nStopped after %d download(s).\n", srv.Downloads.Load())
	if err := out.closedErr(); err != nil {
		fmt.Fprintf(stderr, "share stopped: its output could not be written (%v)\n", err)
		return 1
	}
	return 0
}

type shareOutput struct {
	w    io.Writer
	ctx  context.Context
	stop context.CancelFunc
	mu   sync.Mutex
	err  error
}

func (o *shareOutput) Write(p []byte) (int, error) {
	n, err := o.w.Write(p)
	if err != nil {
		o.mu.Lock()
		if o.err == nil && o.ctx.Err() == nil {
			o.err = err
		}
		o.mu.Unlock()
		o.stop()
	}
	return n, err
}

func (o *shareOutput) closedErr() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.err
}

const shareGrace = 10 * time.Second

func (s *ShareServer) logf(format string, args ...any) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	fmt.Fprintf(s.Log, format, args...)
}

type ShareOptions struct {
	File, Host, Name, Cert, Key, BaseURL string
	Platform, Out, Token                 string
	OneTime                              bool
	Port                                 int
	ServeFor                             time.Duration
}

func (o ShareOptions) Artifact() (string, error) {
	if o.File != "" {
		if o.Platform != "" || o.Out != "" {
			return "", errors.New("choose either --file or --platform with --out")
		}
		return o.File, nil
	}
	if o.Platform == "" || o.Out == "" {
		return "", errors.New("--file is required unless both --platform and --out are given")
	}
	ext := map[string]string{"android": ".apk", "android-device": ".apk", "ios-device": ".ipa"}[o.Platform]
	if ext == "" {
		return "", errors.New("--platform must be android, android-device or ios-device")
	}
	entries, err := os.ReadDir(o.Out)
	if err != nil {
		return "", fmt.Errorf("--out: %w", err)
	}
	var file string
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.EqualFold(filepath.Ext(entry.Name()), ext) {
			continue
		}
		if file != "" {
			return "", fmt.Errorf("multiple %s files in --out %s: select one with --file", ext, o.Out)
		}
		file = filepath.Join(o.Out, entry.Name())
	}
	if file == "" {
		return "", fmt.Errorf("no %s file in --out %s", ext, o.Out)
	}
	return file, nil
}

var shareTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

func PrepareShare(o ShareOptions, interfaces func() ([]ShareIface, error)) (*ShareServer, string, error) {
	file, err := o.Artifact()
	if err != nil {
		return nil, "", err
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, "", err
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return nil, "", fmt.Errorf("%s is not a readable file (symlinks are not supported)", file)
	}
	ext := strings.ToLower(filepath.Ext(abs))
	if err := cmdflags.FirstCheckErr(
		cmdflags.CheckRule{Bad: ext != ".apk" && ext != ".ipa", Msg: "--file must be an .apk or an .ipa"},
		cmdflags.CheckRule{Bad: o.Port < 0 || o.Port > 65535, Msg: "--port must be 0-65535"},
		cmdflags.CheckRule{Bad: o.ServeFor < 0, Msg: "--for must not be negative"},
		cmdflags.CheckRule{Bad: (o.Cert == "") != (o.Key == ""), Msg: "--tls-cert and --tls-key go together"},
		cmdflags.CheckRule{Bad: o.Cert != "" && o.BaseURL != "", Msg: "use --tls-cert/--tls-key or --public-url (--base-url), not both"},
	); err != nil {
		return nil, "", err
	}
	var publicURL *url.URL
	if o.BaseURL != "" {
		publicURL, err = url.Parse(o.BaseURL)
		if err != nil || publicURL.Scheme != "https" || publicURL.Hostname() == "" ||
			publicURL.ForceQuery || publicURL.RawQuery != "" || strings.Contains(o.BaseURL, "#") || publicURL.User != nil {
			return nil, "", errors.New("--public-url (--base-url) must be an https:// address with no query, fragment or user info")
		}
		for _, part := range strings.Split(publicURL.Path, "/") {
			if part == ".." || part == "." || strings.Contains(part, `\`) {
				return nil, "", errors.New("--public-url must not contain dot segments or backslashes")
			}
		}
	}
	meta := shareMeta{FileName: filepath.Base(abs), Size: info.Size(), IOS: ext == ".ipa"}
	if meta.SHA256, err = FileSHA256(abs); err != nil {
		return nil, "", err
	}
	if meta.IOS {
		if o.Cert == "" && o.BaseURL == "" {
			return nil, "", errors.New("iOS installs over the air only from HTTPS with a certificate the phone trusts: pass --tls-cert and --tls-key, or --public-url (--base-url) for your own HTTPS proxy or tunnel. share never installs certificates on a phone")
		}
		plist, err := IpaInfoPlist(abs)
		if err != nil {
			return nil, "", err
		}
		meta.ID, meta.Version, meta.BuildNumber = plist["CFBundleIdentifier"], plist["CFBundleShortVersionString"], plist["CFBundleVersion"]
		meta.Title = cmdflags.FirstNonEmpty(plist["CFBundleDisplayName"], plist["CFBundleName"])
	} else if rep, ok := readShareReport(filepath.Join(filepath.Dir(abs), report.ReportName), meta.SHA256); ok {
		meta.Title, meta.ID, meta.Version = rep.Name, rep.ID, rep.Version
		if rep.BuildNumber > 0 {
			meta.BuildNumber = strconv.Itoa(rep.BuildNumber)
		}
	} else {
		path, _ := buildhistory.DefaultPath()
		records, _ := buildhistory.Load(path)
		for _, rec := range records {
			if rec.SHA256 == meta.SHA256 && report.NormalizePlatform(rec.Platform) == "android-emu" {
				meta.Title, meta.ID, meta.Version, meta.BuildNumber = rec.Name, rec.ID, rec.Version, strconv.Itoa(rec.Build)
				break
			}
		}
	}
	// The title comes from the file or the command line and is printed to
	// the terminal: drop control characters such as escape sequences, and
	// skip a value that had nothing else.
	meta.Title = cmdflags.FirstNonEmpty(printable(o.Name), printable(meta.Title), printable(strings.TrimSuffix(meta.FileName, filepath.Ext(meta.FileName))), "app")

	host, hostWarning := o.Host, ""
	if host == "" {
		addrs, err := LanAddresses(interfaces)
		if err != nil {
			return nil, "", err
		}
		if len(addrs) == 0 {
			return nil, "", errors.New("found no private network address (192.168.x, 10.x, 172.16-31.x) on this computer: connect to the phone's Wi-Fi network, or pass --host")
		}
		host = addrs[0].IP.String()
	} else if ip := net.ParseIP(host); ip == nil {
		return nil, "", errors.New("--host must be an IP address")
	} else if ip.IsUnspecified() || ip.IsMulticast() {
		return nil, "", fmt.Errorf("--host %s is not one address a phone can open: pass this computer's address on the phone's network", host)
	} else if !ip.IsPrivate() && !ip.IsLoopback() {
		hostWarning = host + " is not a private network address: anyone who can reach it and knows the link can download the app while share runs"
	}
	token := o.Token
	if token == "" {
		if token, err = shareToken(); err != nil {
			return nil, "", err
		}
	} else if !shareTokenPattern.MatchString(token) {
		return nil, "", errors.New("--token must be 16-128 characters from A-Z, a-z, 0-9, - and _")
	}
	listen := net.JoinHostPort(host, strconv.Itoa(o.Port))
	srv := &ShareServer{Meta: meta, File: abs, Token: token, oneTime: o.OneTime, hostWarning: hostWarning, Log: io.Discard}
	if publicURL != nil {
		srv.mount = strings.TrimSuffix(publicURL.Path, "/")
		publicURL.Path = srv.mount + "/" + token + "/"
		srv.base = publicURL.String()
	} else {
		srv.base = shareBase(o.Cert != "", listen, token)
	}
	return srv, listen, nil
}

// printable drops control characters and trims spaces.
func printable(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}

// snapshot copies the file into a new private directory and serves the
// copy from then on, so a rebuild of --file while share runs cannot send
// bytes that differ from the SHA-256 on the page. The copy must hash to
// that SHA-256. remove deletes the directory.
// A stop (Ctrl-C, SIGTERM) during the copy ends it at once.
func (s *ShareServer) Snapshot(ctx context.Context) (remove func(), err error) {
	dir, err := os.MkdirTemp("", "gofastr-share-")
	if err != nil {
		return nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	defer func() {
		if err != nil {
			cleanup()
		}
	}()
	src, err := os.Open(s.File)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	copyPath := filepath.Join(dir, s.Meta.FileName)
	dst, err := os.OpenFile(copyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), ctxReader{ctx, src})
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("copy %s: %w", s.Meta.FileName, err)
	}
	// The size is checked too: the page shows a size read before the hash.
	if n != s.Meta.Size || hex.EncodeToString(h.Sum(nil)) != s.Meta.SHA256 {
		return nil, fmt.Errorf("%s changed while share was reading it; run share again once the build has finished", s.Meta.FileName)
	}
	s.File = copyPath
	return cleanup, nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func shareBase(tls bool, hostPort, token string) string {
	scheme := map[bool]string{true: "https", false: "http"}[tls]
	return scheme + "://" + hostPort + "/" + token + "/"
}

func shareToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func FileSHA256(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readShareReport(name, sum string) (report.ReleaseReport, bool) {
	var rep report.ReleaseReport
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return rep, false
	}
	f, err := os.Open(name)
	if err != nil {
		return rep, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if err != nil || len(b) > 4<<20 || json.Unmarshal(b, &rep) != nil {
		return rep, false
	}
	for _, a := range rep.Artifacts {
		if strings.EqualFold(a.SHA256, sum) {
			return rep, true
		}
	}
	return rep, false
}

func IpaInfoPlist(ipa string) (map[string]string, error) {
	zr, err := zip.OpenReader(ipa)
	if err != nil {
		return nil, fmt.Errorf("read the IPA: %w", err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		parts := strings.Split(f.Name, "/")
		if len(parts) != 3 || parts[0] != "Payload" || !strings.HasSuffix(parts[1], ".app") || parts[2] != "Info.plist" {
			continue
		}
		if f.UncompressedSize64 > 1<<20 {
			return nil, errors.New("the IPA's Info.plist is over 1 MiB")
		}
		b, err := projectfs.ReadZipEntryLimited(f, 1<<20)
		if err != nil {
			return nil, err
		}
		if bytes.HasPrefix(b, []byte("bplist")) {
			return nil, errors.New("the IPA's Info.plist is a binary plist; share reads the XML plists build --platform ios-device writes")
		}
		plist, err := plistStrings(b)
		if err != nil {
			return nil, err
		}
		if plist["CFBundleIdentifier"] == "" || plist["CFBundleShortVersionString"] == "" {
			return nil, errors.New("the IPA's Info.plist has no CFBundleIdentifier or CFBundleShortVersionString")
		}
		if err := checkShareProfile(zr, "Payload/"+parts[1]+"/embedded.mobileprovision", plist["CFBundleIdentifier"]); err != nil {
			return nil, err
		}
		return plist, nil
	}
	return nil, errors.New("the IPA has no Payload/<App>.app/Info.plist")
}

func checkShareProfile(zr *zip.ReadCloser, name, bundleID string) error {
	f, err := zr.Open(name)
	if err != nil {
		return errors.New("the IPA needs an embedded ad hoc or development provisioning profile")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if err != nil || len(b) > 4<<20 {
		return errors.New("the IPA's provisioning profile is unreadable or over 4 MiB")
	}
	start := bytes.Index(b, []byte("<plist"))
	if start < 0 {
		return errors.New("the IPA's provisioning profile has no XML plist")
	}
	p, err := provision.ParseProvisioningProfile(b[start:])
	if err != nil {
		return fmt.Errorf("the IPA's provisioning profile: %w", err)
	}
	if p.Kind() != provision.ProfileDevelopment && p.Kind() != provision.ProfileAdHoc {
		return fmt.Errorf("cannot share a %s IPA: use an ad hoc or development profile", p.Kind())
	}
	if !provision.PatternMatches(p.AppIdentifier, p.Prefix+"."+bundleID) || !time.Now().Before(p.Expiry) {
		return errors.New("the IPA's provisioning profile has expired or does not cover this app")
	}
	return nil
}

func plistStrings(b []byte) (map[string]string, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	out := map[string]string{}
	depth, key := 0, ""
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read Info.plist: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 3 && (t.Name.Local == "key" || t.Name.Local == "string") {
				var v string
				if err := d.DecodeElement(&v, &t); err != nil {
					return nil, fmt.Errorf("read Info.plist: %w", err)
				}
				depth--
				if t.Name.Local == "key" {
					key = v
				} else if key != "" {
					out[key], key = v, ""
				}
			} else if depth == 3 {
				key = ""
			}
		case xml.EndElement:
			depth--
		}
	}
}

type ShareIface struct {
	Name  string
	Flags net.Flags
	Addrs []net.Addr
}

func systemInterfaces() ([]ShareIface, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]ShareIface, 0, len(ifs))
	for _, ifc := range ifs {
		if addrs, err := ifc.Addrs(); err == nil {
			out = append(out, ShareIface{Name: ifc.Name, Flags: ifc.Flags, Addrs: addrs})
		}
	}
	return out, nil
}

type LANAddr struct {
	Iface string
	IP    net.IP
}

func LanAddresses(interfaces func() ([]ShareIface, error)) ([]LANAddr, error) {
	ifs, err := interfaces()
	if err != nil {
		return nil, err
	}
	var out []LANAddr
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		for _, a := range ifc.Addrs {
			if n, ok := a.(*net.IPNet); ok {
				if ip4 := n.IP.To4(); ip4 != nil && ip4.IsPrivate() {
					out = append(out, LANAddr{Iface: ifc.Name, IP: ip4})
				}
			}
		}
	}
	SortLANAddresses(out)
	return out, nil
}

func SortLANAddresses(addrs []LANAddr) {
	rank := func(a LANAddr) int {
		r, name := 0, strings.ToLower(a.Iface)
		for _, virtual := range []string{"docker", "br-", "veth", "virbr", "vmnet", "vboxnet", "utun", "tailscale", "zt", "wg", "vethernet"} {
			if strings.HasPrefix(name, virtual) {
				r += 10
			}
		}
		if a.IP[0] == 10 {
			r++
		} else if a.IP[0] != 192 || a.IP[1] != 168 {
			r += 2
		}
		return r
	}
	sort.SliceStable(addrs, func(i, j int) bool { return rank(addrs[i]) < rank(addrs[j]) })
}

func (s *ShareServer) PageURL() string { return s.base }

func (s *ShareServer) FileURL() string { return s.base + url.PathEscape(s.Meta.FileName) }

func (s *ShareServer) ManifestURL() string { return s.base + "manifest.plist" }

func (s *ShareServer) installURL() string {
	if s.Meta.IOS {
		return "itms-services://?action=download-manifest&url=" + url.QueryEscape(s.ManifestURL())
	}
	return s.FileURL()
}

func (s *ShareServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	p := r.URL.Path
	if s.mount != "" && strings.HasPrefix(p, s.mount+"/") {
		p = strings.TrimPrefix(p, s.mount)
	}
	token, rest, ok := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	if !ok || subtle.ConstantTimeCompare([]byte(token), []byte(s.Token)) != 1 ||
		(s.oneTime && s.Downloads.Load() != 0) || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	switch {
	case rest == "":
		s.page(w)
	case rest == s.Meta.FileName:
		s.serveFile(w, r)
	case rest == "manifest.plist" && s.Meta.IOS:
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, s.manifest())
	default:
		http.NotFound(w, r)
	}
}

func (s *ShareServer) serveFile(w http.ResponseWriter, r *http.Request) {
	f, err := os.Open(s.File)
	if err != nil {
		http.Error(w, "the file is no longer available", http.StatusGone)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "the file is no longer available", http.StatusGone)
		return
	}
	if s.oneTime && r.Method == http.MethodGet && !s.Downloads.CompareAndSwap(0, 1) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", map[bool]string{true: "application/octet-stream", false: "application/vnd.android.package-archive"}[s.Meta.IOS])
	w.Header().Set("Content-Disposition", "attachment; filename=\""+strings.NewReplacer(`"`, "", `\`, "").Replace(s.Meta.FileName)+"\"")
	if r.Method == http.MethodGet && (s.oneTime || r.Header.Get("Range") == "") {
		n := int64(1)
		if !s.oneTime {
			n = s.Downloads.Add(1)
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		s.logf("download %d: %s to %s\n", n, printable(s.Meta.FileName), host)
	}
	s.active.Add(1)
	defer s.active.Add(-1)
	if s.oneTime {
		w.Header().Set("Accept-Ranges", "none")
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		if r.Method == http.MethodGet {
			_, _ = io.Copy(w, f)
		}
		return
	}
	http.ServeContent(w, r, s.Meta.FileName, info.ModTime(), f)
}

var sharePage = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Install {{.Meta.Title}}</title>
<style>
:root{color-scheme:light dark}
body{font:16px/1.5 system-ui,sans-serif;margin:0 auto;max-width:32rem;padding:1.5rem}
a.install{display:block;text-align:center;padding:1rem;border-radius:.75rem;background:#1a56db;color:#fff;font-weight:600;text-decoration:none;margin:1.5rem 0}
dl{display:grid;grid-template-columns:auto 1fr;gap:.25rem 1rem;font-size:.875rem}
dd{margin:0;overflow-wrap:anywhere}
</style></head><body>
<h1>{{.Meta.Title}}</h1>
<a class="install" href="{{.Install}}">{{if .Meta.IOS}}Install on this iPhone{{else}}Download for Android{{end}}</a>
{{if .Meta.IOS}}<p>This works only on devices listed in the app's provisioning profile. After installing, a development build may need Settings &gt; Privacy &amp; Security &gt; Developer Mode.</p>
{{else}}<p>When the download finishes, open it. The first time, Android asks you to allow installs from this browser ("Install unknown apps").</p>
{{end}}<dl>
{{if .Meta.ID}}<dt>App ID</dt><dd>{{.Meta.ID}}</dd>{{end}}
{{if .Meta.Version}}<dt>Version</dt><dd>{{.Meta.Version}}{{if .Meta.BuildNumber}} ({{.Meta.BuildNumber}}){{end}}</dd>{{end}}
<dt>File</dt><dd>{{.Meta.FileName}}, {{.Size}}</dd>
<dt>SHA-256</dt><dd>{{.Meta.SHA256}}</dd>
</dl></body></html>
`))

func (s *ShareServer) page(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'")
	// html/template refuses itms-services as an unsafe URL scheme; it is
	// built here from fixed text and a query-escaped URL.
	install := template.URL(s.installURL())
	_ = sharePage.Execute(w, struct {
		Meta    shareMeta
		Install template.URL
		Size    string
	}{s.Meta, install, humanSize(s.Meta.Size)})
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

func (s *ShareServer) manifest() string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>items</key>
	<array>
		<dict>
			<key>assets</key>
			<array>
				<dict>
					<key>kind</key>
					<string>software-package</string>
					<key>url</key>
					<string>` + provision.XmlEscapeString(s.FileURL()) + `</string>
				</dict>
			</array>
			<key>metadata</key>
			<dict>
				<key>bundle-identifier</key>
				<string>` + provision.XmlEscapeString(s.Meta.ID) + `</string>
				<key>bundle-version</key>
				<string>` + provision.XmlEscapeString(s.Meta.Version) + `</string>
				<key>kind</key>
				<string>software</string>
				<key>title</key>
				<string>` + provision.XmlEscapeString(s.Meta.Title) + `</string>
			</dict>
		</dict>
	</array>
</dict>
</plist>
`
}

func PrintShare(w io.Writer, s *ShareServer, invert bool, o ShareOptions) {
	fmt.Fprintf(w, "Sharing %s (%s, %s, SHA-256 %s)\n", s.Meta.Title, printable(s.Meta.FileName), humanSize(s.Meta.Size), s.Meta.SHA256)
	if qr, err := TerminalQR(s.PageURL(), invert); err == nil {
		fmt.Fprintf(w, "\n%s\n", qr)
	}
	fmt.Fprintf(w, "Open on a phone on the same network:\n  %s\n", s.PageURL())
	if s.oneTime {
		fmt.Fprintln(w, "One download only. The link expires when the download starts.")
	}
	if s.hostWarning != "" {
		fmt.Fprintf(w, "Warning: %s.\n", s.hostWarning)
	}
	if s.Meta.IOS {
		fmt.Fprintln(w, "Only devices in the provisioning profile can install it.")
	} else {
		fmt.Fprintln(w, "The phone must allow installs from its browser (Install unknown apps).")
	}
	if o.ServeFor > 0 {
		fmt.Fprintf(w, "Stops after %s or on Ctrl-C.\n", o.ServeFor)
	} else {
		fmt.Fprintln(w, "Stops on Ctrl-C.")
	}
}

func TerminalQR(text string, invert bool) (string, error) {
	m, err := qrcode.NewQRCodeWriter().Encode(text, gozxing.BarcodeFormat_QR_CODE, 0, 0, map[gozxing.EncodeHintType]any{gozxing.EncodeHintType_MARGIN: 2})
	if err != nil {
		return "", err
	}
	w, h := m.GetWidth(), m.GetHeight()
	ink := func(x, y int) int {
		if y >= h {
			if !invert {
				return 1
			}
			return 0
		}
		if m.Get(x, y) == invert {
			return 1
		}
		return 0
	}
	blocks := [4]string{" ", "▄", "▀", "█"}
	var b strings.Builder
	for y := 0; y < h; y += 2 {
		for x := 0; x < w; x++ {
			b.WriteString(blocks[ink(x, y)<<1|ink(x, y+1)])
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}
