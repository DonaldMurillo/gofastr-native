package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidOAuthActionWiring(t *testing.T) {
	for file, guards := range map[string][]string{
		"GofastrActivity.java": {
			`boolean admittedAction = f==current && actionGeneration==foregroundGeneration;`,
			`services.run(response.optJSONObject("service"),admittedAction,`,
			`if (services.isOAuthCallback(intent)) return;`,
			`services.cancelOAuth();`,
		},
		"Services.java": {
			`oauth.open(authentication, admittedAction && foreground, taskCallback(this::finish));`,
		},
	} {
		source, err := renderandroid.Sources.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, guard := range guards {
			if !bytes.Contains(source, []byte(guard)) {
				t.Errorf("%s is missing OAuth wiring %q", file, guard)
			}
		}
	}
}

const testAndroidOAuthRedirect = "dev.example.login://signin/return"

func TestAndroidOAuthRedirectFlag(t *testing.T) {
	redirect, err := parseAndroidOAuthRedirect(testAndroidOAuthRedirect, "example-nav")
	if err != nil || redirect != (androidOAuthRedirect{testAndroidOAuthRedirect, "dev.example.login", "signin", "/return"}) {
		t.Fatalf("valid redirect: %+v, %v", redirect, err)
	}
	for _, invalid := range []string{
		"https://signin/return", "file://signin/return", "dev.example.login:/return", "dev.example.login:///return",
		"dev.example.login://signin", "DEV.example.login://signin/return", "dev.example.login://SIGNIN/return",
		"dev.example.login://signin:123/return", "dev.example.login://user@signin/return", "dev.example.login://*/return",
		"dev.example.login://signin/return?", "dev.example.login://signin/return#", "dev.example.login://signin/%72eturn",
		"dev.example.login://signin/a/../return", "dev.example.login://signin/a//return", "example-nav://signin/return",
	} {
		if _, err := parseAndroidOAuthRedirect(invalid, "example-nav"); err == nil {
			t.Errorf("accepted invalid redirect %q", invalid)
		}
	}
	for _, args := range [][]string{
		{"doctor", "--platform", "android"},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "unused"},
		{"build", "--platform", "android", "--renderer", "webview", "--pkg", "unused"},
		{"build", "--platform", "windows", "--renderer", "native", "--pkg", "unused"},
		{"build", "--platform", "android", "--renderer", "native", "--pkg", "unused", "--url-scheme", "dev.example.login"},
	} {
		args = append(args, "--android-oauth-redirect-uri", testAndroidOAuthRedirect)
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "--android-oauth-redirect-uri") {
			t.Errorf("expected flag error for %v, got %d, %s", args, code, stderr.String())
		}
	}
}

func TestAndroidOAuthManifestOptIn(t *testing.T) {
	for _, test := range []struct {
		name, renderer, redirect string
		want                     bool
	}{
		{"default", "native", "", false},
		{"opt-in", "native", testAndroidOAuthRedirect, true},
		{"webview", "webview", testAndroidOAuthRedirect, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer, a.URLScheme = test.renderer, "example-nav"
			a.OAuthRedirect, _ = parseAndroidOAuthRedirect(test.redirect, a.URLScheme)
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, test.name+" Android manifest", manifest)
			main, receiver, found := bytes.Cut(manifest, []byte(`android:name="dev.gofastr.nativeui.OAuthCallbackActivity"`))
			if found != test.want || bytes.Contains(main, []byte(`android:scheme="dev.example.login"`)) ||
				!bytes.Contains(main, []byte(`android:scheme="example-nav"`)) {
				t.Fatal("OAuth receiver opt-in or ordinary deep-link filter changed")
			}
			if test.want && !bytes.Contains(receiver, []byte(`<data android:scheme="dev.example.login" android:host="signin" android:path="/return" />`)) {
				t.Fatal("callback activity requires the exact scheme, authority and path")
			}
			activity, err := render("templates/android/MainActivity.java.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(activity, []byte(testAndroidOAuthRedirect)) != test.want {
				t.Fatal("generated activity callback configuration differs from the manifest")
			}
		})
	}
}

func TestAndroidOAuthCustomTabsAndCallbacks(t *testing.T) {
	fixture, err := os.ReadFile("testdata/androidoauth.java")
	if err != nil {
		t.Fatal(err)
	}
	source := androidBrowserFixture(t, string(fixture), "Browser.java", "WebLinks.java", "OAuthLogin.java", "OAuthCallbackActivity.java")
	runAndroidJavaFixture(t, "AndroidOAuthFixture", source)
}
