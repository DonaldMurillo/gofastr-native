package main

import (
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/androidcfg"
)

type androidOAuthRedirect struct {
	URI, Scheme, Host, Path string
}

var androidOAuthPath = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)+$`)

func parseAndroidOAuthRedirect(value, navigationScheme string) (androidOAuthRedirect, error) {
	if value == "" {
		return androidOAuthRedirect{}, nil
	}
	invalid := errors.New("--android-oauth-redirect-uri expects an app-specific lowercase scheme, a lowercase host and a literal path, without a port, query or fragment")
	u, err := url.Parse(value)
	if err != nil || len(value) > 512 || u.Scheme == "" || validateURLScheme(u.Scheme) != nil ||
		u.Host == "" || len(u.Host) > 253 || !androidOAuthPath.MatchString(u.Path) || value != u.Scheme+"://"+u.Host+u.Path {
		return androidOAuthRedirect{}, invalid
	}
	for _, label := range strings.Split(u.Host, ".") {
		if !androidcfg.AppLinkLabel.MatchString(label) {
			return androidOAuthRedirect{}, invalid
		}
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return androidOAuthRedirect{}, invalid
		}
	}
	if u.Scheme == navigationScheme {
		return androidOAuthRedirect{}, errors.New("--android-oauth-redirect-uri must use a different scheme from --url-scheme")
	}
	return androidOAuthRedirect{URI: value, Scheme: u.Scheme, Host: u.Host, Path: u.Path}, nil
}
