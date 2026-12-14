package qr_test

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/qr"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

func TestLibraryContract(t *testing.T) {
	def := qr.Definition()
	extensiontest.Check(t, def)
	if problems := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets)); len(problems) != 0 {
		t.Fatalf("extensionlint errors: %v", problems)
	}
	m := def.Manifest
	if m.Name != qr.Name || m.Kind != extension.ComponentKind || m.API != extension.APIVersion {
		t.Fatalf("manifest identity = %q kind=%q api=%d", m.Name, m.Kind, m.API)
	}
	if m.IOS.Factory != "GofastrQRComponent" || m.Android == nil || m.Android.Factory != "GofastrQR" || m.WebView.Script != "qr.js" {
		t.Fatalf("unexpected adapters: ios=%+v android=%+v webview=%+v", m.IOS, m.Android, m.WebView)
	}
}

func decodePayload(t *testing.T, component extension.Component) qr.Payload {
	t.Helper()
	var p qr.Payload
	if err := json.Unmarshal([]byte(component.Payload), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// scan paints the matrix the way the adapters do and decodes it with an
// independent QR reader.
func scan(t *testing.T, p qr.Payload) string {
	t.Helper()
	const scale, margin = 4, 4
	side := (p.MatrixSize + 2*margin) * scale
	img := image.NewGray(image.Rect(0, 0, side, side))
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	for row := 0; row < p.MatrixSize; row++ {
		for column := 0; column < p.MatrixSize; column++ {
			if p.Matrix[row*p.MatrixSize+column] != '1' {
				continue
			}
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					img.SetGray((column+margin)*scale+dx, (row+margin)*scale+dy, color.Gray{})
				}
			}
		}
	}
	bitmap, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		t.Fatal(err)
	}
	result, err := qrcode.NewQRCodeReader().Decode(bitmap, map[gozxing.DecodeHintType]interface{}{gozxing.DecodeHintType_PURE_BARCODE: true})
	if err != nil {
		t.Fatalf("matrix does not scan: %v", err)
	}
	return result.GetText()
}

func TestBlockDefaultsAndScan(t *testing.T) {
	registry, err := extension.New(qr.Definition())
	if err != nil {
		t.Fatal(err)
	}
	block, err := qr.Block("pairing", qr.Payload{Data: "https://example.com/pair?code=42", MatrixSize: 99, Matrix: "forged"})
	if err != nil {
		t.Fatal(err)
	}
	if block.ID != "pairing" || block.Name != qr.Name || len(block.Destinations) != 0 {
		t.Fatalf("unexpected component %+v", block)
	}
	if err := registry.ValidateComponent(block); err != nil {
		t.Fatal(err)
	}
	p := decodePayload(t, block)
	if p.Size != qr.DefaultSize || p.QuietZone != qr.DefaultQuietZone || p.Correction != qr.CorrectionM ||
		p.DarkHex != qr.DefaultDarkHex || p.LightHex != qr.DefaultLightHex {
		t.Fatalf("defaults not applied: %+v", p)
	}
	if p.MatrixSize == 99 || len(p.Matrix) != p.MatrixSize*p.MatrixSize || strings.Trim(p.Matrix, "01") != "" {
		t.Fatalf("matrix not computed: size=%d len=%d", p.MatrixSize, len(p.Matrix))
	}
	if got := scan(t, p); got != "https://example.com/pair?code=42" {
		t.Fatalf("scanned %q", got)
	}
	again, err := qr.Block("pairing", qr.Payload{Data: "https://example.com/pair?code=42"})
	if err != nil || again.Payload != block.Payload {
		t.Fatalf("Block is not deterministic: %v", err)
	}
}

func TestEncodeLevelsAndText(t *testing.T) {
	for _, data := range []string{"12345678901234567890", "HELLO WORLD $%*+-./:", "Café ☕ 日本語", "WIFI:S:Home;T:WPA;P:secret;;", "line one\r\nline two", strings.Repeat("a", 1200)} {
		for _, level := range []qr.Correction{qr.CorrectionL, qr.CorrectionM, qr.CorrectionQ, qr.CorrectionH} {
			block, err := qr.Block("code", qr.Payload{Data: data, Correction: level})
			if err != nil {
				t.Fatalf("Block(%q, %s): %v", data[:min(len(data), 20)], level, err)
			}
			p := decodePayload(t, block)
			if got := scan(t, p); got != data {
				t.Fatalf("level %s scanned %q, want %q", level, got, data)
			}
		}
	}
	size, matrix, err := qr.Encode("A", qr.CorrectionL)
	if err != nil || size != 21 || len(matrix) != 21*21 {
		t.Fatalf("Encode(A) = %d, %d, %v", size, len(matrix), err)
	}
	// The three finder patterns sit at the corners of every QR symbol.
	for _, corner := range [][2]int{{0, 0}, {0, size - 7}, {size - 7, 0}} {
		for i := 0; i < 7; i++ {
			if matrix[(corner[0])*size+corner[1]+i] != '1' {
				t.Fatalf("finder pattern missing at %v", corner)
			}
		}
	}
	block, err := qr.Block("max", qr.Payload{Data: strings.Repeat("x", qr.MaxDataBytes), Correction: qr.CorrectionL})
	if err != nil {
		t.Fatal(err)
	}
	if p := decodePayload(t, block); p.MatrixSize > 177 {
		t.Fatalf("matrix size %d", p.MatrixSize)
	}
}

func TestPresentationFields(t *testing.T) {
	block, err := qr.Block("styled", qr.Payload{
		Data: "hello", Caption: "Scan to join", DarkHex: "#1e3a8a", LightHex: "#fefce8",
		Size: qr.MaxSize, QuietZone: qr.NoQuietZone, Correction: qr.CorrectionH,
	})
	if err != nil {
		t.Fatal(err)
	}
	p := decodePayload(t, block)
	if p.DarkHex != "#1E3A8A" || p.LightHex != "#FEFCE8" || p.QuietZone != 0 || p.Size != qr.MaxSize || p.Caption != "Scan to join" {
		t.Fatalf("presentation fields = %+v", p)
	}
	for _, quiet := range []int{1, qr.MaxQuietZone} {
		block, err := qr.Block("q", qr.Payload{Data: "x", QuietZone: quiet, Size: qr.MinSize})
		if err != nil || decodePayload(t, block).QuietZone != quiet {
			t.Fatalf("quiet zone %d: %v", quiet, err)
		}
	}
}

func TestInvalidPayloadsRejected(t *testing.T) {
	for name, p := range map[string]qr.Payload{
		"empty-data":      {},
		"oversized-data":  {Data: strings.Repeat("x", qr.MaxDataBytes+1)},
		"nul-data":        {Data: "a\x00b"},
		"invalid-utf8":    {Data: "\xff\xfe"},
		"too-long-for-h":  {Data: strings.Repeat("x", qr.MaxDataBytes), Correction: qr.CorrectionH},
		"caption-control": {Data: "x", Caption: "two\nlines"},
		"caption-long":    {Data: "x", Caption: strings.Repeat("c", qr.MaxCaptionBytes+1)},
		"size-small":      {Data: "x", Size: qr.MinSize - 1},
		"size-large":      {Data: "x", Size: qr.MaxSize + 1},
		"size-negative":   {Data: "x", Size: -1},
		"quiet-large":     {Data: "x", QuietZone: qr.MaxQuietZone + 1},
		"quiet-negative":  {Data: "x", QuietZone: -2},
		"correction":      {Data: "x", Correction: "X"},
		"correction-case": {Data: "x", Correction: "m"},
		"dark-name":       {Data: "x", DarkHex: "black"},
		"dark-short":      {Data: "x", DarkHex: "#000"},
		"light-alpha":     {Data: "x", LightHex: "#FFFFFFFF"},
		"low-contrast":    {Data: "x", DarkHex: "#777777", LightHex: "#888888"},
		"inverted":        {Data: "x", DarkHex: "#FFFFFF", LightHex: "#000000"},
		"same-color":      {Data: "x", DarkHex: "#000000", LightHex: "#000000"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := qr.Block("code", p); err == nil {
				t.Fatalf("Block accepted %+v", p)
			}
		})
	}
	for _, id := range []string{"", "../x", "a b"} {
		if _, err := qr.Block(id, qr.Payload{Data: "x"}); err == nil {
			t.Fatalf("Block accepted identity %q", id)
		}
	}
}

func TestValidateRejectsTampering(t *testing.T) {
	registry, err := extension.New(qr.Definition())
	if err != nil {
		t.Fatal(err)
	}
	block, err := qr.Block("code", qr.Payload{Data: "tamper check", Caption: "Ticket"})
	if err != nil {
		t.Fatal(err)
	}
	p := decodePayload(t, block)
	mutate := func(change func(map[string]any)) extension.Component {
		var raw map[string]any
		if err := json.Unmarshal([]byte(block.Payload), &raw); err != nil {
			t.Fatal(err)
		}
		change(raw)
		data, _ := json.Marshal(raw)
		return extension.Component{ID: block.ID, Name: block.Name, Payload: string(data)}
	}
	flipped := []byte(p.Matrix)
	flipped[len(flipped)/2] ^= 1
	for name, component := range map[string]extension.Component{
		"flipped-module":   mutate(func(m map[string]any) { m["matrix"] = string(flipped) }),
		"short-matrix":     mutate(func(m map[string]any) { m["matrix"] = p.Matrix[1:] }),
		"wrong-size":       mutate(func(m map[string]any) { m["matrixSize"] = p.MatrixSize + 4 }),
		"changed-data":     mutate(func(m map[string]any) { m["data"] = "tamper check!" }),
		"changed-level":    mutate(func(m map[string]any) { m["correction"] = "H" }),
		"lowercase-color":  mutate(func(m map[string]any) { m["darkHex"] = "#00000a" }),
		"unknown-field":    mutate(func(m map[string]any) { m["extra"] = true }),
		"missing-matrix":   mutate(func(m map[string]any) { delete(m, "matrix") }),
		"zero-size":        mutate(func(m map[string]any) { m["size"] = 0 }),
		"wrong-name":       {ID: block.ID, Name: "gofastr.maps/v1", Payload: block.Payload},
		"unsafe-id":        {ID: "../x", Name: block.Name, Payload: block.Payload},
		"with-destination": {ID: block.ID, Name: block.Name, Payload: block.Payload, Destinations: map[string]string{"tap": "/x"}},
		"trailing-json":    {ID: block.ID, Name: block.Name, Payload: block.Payload + " {}"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := registry.ValidateComponent(component); err == nil {
				t.Fatal("tampered component accepted")
			}
		})
	}
}

func TestNegotiation(t *testing.T) {
	block, err := qr.Block("code", qr.Payload{Data: "https://example.com", Caption: "Open the site"})
	if err != nil {
		t.Fatal(err)
	}
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{qr.Definition()}, nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Share", Components: []extension.Component{block}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		renderer  string
		available bool
	}{{"uikit", true}, {"android", true}, {"webview", true}, {"android", false}} {
		capabilities := map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
		}
		if test.available {
			capabilities[qr.Name] = nativeui.SupportAvailable
		}
		hello := runtime.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "hello", Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: test.renderer, Capabilities: capabilities,
		}})
		if hello.Error != nil {
			t.Fatal(hello.Error)
		}
		opened := runtime.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"})
		if !test.available {
			if opened.Error == nil {
				t.Fatalf("%s without %s opened the screen", test.renderer, qr.Name)
			}
			continue
		}
		if opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1 || opened.Screen.Components[0].Payload != block.Payload {
			t.Fatalf("%s: %+v", test.renderer, opened)
		}
	}
}

// TestWebViewAdapter mounts qr.js in Node with a recording DOM stub and checks
// that its SVG path covers exactly the dark modules of the Go matrix.
func TestWebViewAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable: WebView adapter NOT RUN")
	}
	script, err := os.ReadFile("qr.js")
	if err != nil {
		t.Fatal(err)
	}
	block, err := qr.Block("code", qr.Payload{Data: "Café ☕ parity", Caption: "Menu", Size: 300, Correction: qr.CorrectionQ})
	if err != nil {
		t.Fatal(err)
	}
	p := decodePayload(t, block)
	harness := `'use strict';
const vm = require('node:vm');
const assert = require('node:assert');
const element = tag => ({ tag, attrs: {}, style: {}, children: [], textContent: '', hidden: false,
  setAttribute(key, value) { this.attrs[key] = value; }, append(...nodes) { this.children.push(...nodes); },
  replaceChildren(...nodes) { this.children = nodes; }, remove() { this.removed = true; } });
const window = {};
const document = { createElement: element, createElementNS: (_, tag) => element(tag) };
vm.runInNewContext(process.argv[2], { window, document, TextEncoder });
const [adapter] = window.__gofastr_component_extension_definitions;
assert.strictEqual(adapter.name, 'gofastr.qr/v1');
const payload = JSON.parse(process.argv[3]);
const container = element('div');
const mounted = adapter.mount(container, { payload: process.argv[3] });
const [figure] = container.children;
const [svg, caption] = figure.children;
const [background, path] = svg.children;
const total = payload.matrixSize + 2 * payload.quietZone;
assert.strictEqual(svg.attrs.viewBox, '0 0 ' + total + ' ' + total);
assert.strictEqual(svg.attrs['shape-rendering'], 'crispEdges');
assert.strictEqual(Number(svg.attrs.width) % total, 0);
assert.strictEqual(background.attrs.fill, payload.lightHex);
assert.strictEqual(path.attrs.fill, payload.darkHex);
assert.strictEqual(caption.textContent, 'Menu');
const painted = new Set();
for (const [, x, y, w] of path.attrs.d.matchAll(/M(\d+) (\d+)h(\d+)v1h-\d+z/g)) {
  for (let i = 0; i < Number(w); i++) painted.add((Number(y) - payload.quietZone) * payload.matrixSize + Number(x) - payload.quietZone + i);
}
for (let i = 0; i < payload.matrix.length; i++) assert.strictEqual(painted.has(i), payload.matrix[i] === '1', 'module ' + i);
assert.throws(() => mounted.update({ payload: JSON.stringify({ ...payload, matrix: payload.matrix.slice(1) }) }));
assert.throws(() => mounted.update({ payload: JSON.stringify({ ...payload, extra: 1 }) }));
mounted.update({ payload: JSON.stringify({ ...payload, caption: '' }) });
assert.strictEqual(caption.hidden, true);
mounted.dispose();
assert.strictEqual(figure.removed, true);
`
	path := filepath.Join(t.TempDir(), "harness.cjs")
	if err := os.WriteFile(path, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(node, path, string(script), block.Payload).CombinedOutput(); err != nil {
		t.Fatalf("WebView adapter: %v\n%s\npayload size=%d", err, output, p.MatrixSize)
	}
}
