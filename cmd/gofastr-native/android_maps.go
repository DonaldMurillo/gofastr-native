package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension/maps"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

type androidTileProvider struct {
	Tiles          string `json:"tiles"`
	MaxZoom        int    `json:"maxZoom"`
	Attribution    string `json:"attribution"`
	AttributionURL string `json:"attributionURL"`
}

func configureAndroidMaps(a app) (string, error) {
	if a.AndroidMapConfig == "" {
		return "", nil
	}
	if !slices.ContainsFunc(a.Extensions, func(e compiledExtension) bool { return e.manifest.Name == maps.Name }) {
		return "", errors.New("--android-map-config requires a Go package that imports extension/maps")
	}
	f, err := os.Open(a.AndroidMapConfig)
	if err != nil {
		return "", fmt.Errorf("open --android-map-config: %w", err)
	}
	defer f.Close()
	const maxConfig = 8192
	data, err := io.ReadAll(io.LimitReader(f, maxConfig+1))
	if err != nil || len(data) > maxConfig {
		return "", errors.New("--android-map-config must be a readable JSON file of at most 8 KiB")
	}
	config, err := parseAndroidTileProvider(data)
	if err != nil {
		return "", fmt.Errorf("--android-map-config: %w", err)
	}
	// The CLI logs its build steps. Pass the configuration only in generated
	// source. Base64 also keeps URL query and Unicode escaping out of Java.
	return base64.StdEncoding.EncodeToString(config), nil
}

func parseAndroidTileProvider(data []byte) ([]byte, error) {
	var config androidTileProvider
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&config) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected a JSON object with tiles, maxZoom, attribution and attributionURL")
	}
	if config.MaxZoom < 1 || config.MaxZoom > 22 {
		return nil, errors.New("maxZoom must be between 1 and 22")
	}
	if !uitext.Plain(config.Attribution, 256) || strings.TrimSpace(config.Attribution) == "" || !mapHTTPS(config.AttributionURL) {
		return nil, errors.New("attribution requires visible text and an absolute HTTPS attributionURL")
	}
	// The authority and query must be static. Substitute only whole path
	// segments so Android can expand coordinates without URL escaping.
	withoutScheme, _ := strings.CutPrefix(config.Tiles, "https://")
	withoutQuery, _, _ := strings.Cut(withoutScheme, "?")
	_, path, _ := strings.Cut(withoutQuery, "/")
	path = "/" + path
	for _, token := range []string{"{z}", "{x}", "{y}"} {
		if strings.Count(config.Tiles, token) != 1 || !strings.Contains(path, "/"+token+"/") &&
			!strings.HasSuffix(path, "/"+token) && !strings.HasSuffix(path, "/"+token+".png") {
			return nil, errors.New("tiles requires one {z}, {x} and {y} in the XYZ path")
		}
	}
	sample := strings.NewReplacer("{z}", "0", "{x}", "0", "{y}", "0").Replace(config.Tiles)
	if strings.ContainsAny(sample, "{}") || !mapHTTPS(sample) {
		return nil, errors.New("tiles must be an absolute HTTPS URL template")
	}
	return json.Marshal(config)
}

func mapHTTPS(value string) bool {
	u, err := url.Parse(value)
	return err == nil && uitext.Plain(value, 4096) && !strings.ContainsAny(value, " \\#") &&
		u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}
