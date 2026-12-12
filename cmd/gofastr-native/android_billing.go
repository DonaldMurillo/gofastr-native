package main

import (
	"archive/zip"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/device/iap"
)

const playBillingCompileSDK = 35 // androidx.core:core:1.15.0 AAR metadata

type playBillingConfig struct {
	LicenseKey    string   `json:"licenseKey"`
	Products      []string `json:"nonConsumables,omitempty"`
	Subscriptions []string `json:"subscriptions,omitempty"`
}

func (c playBillingConfig) CatalogIDs() []string {
	ids := make([]string, 0, len(c.Products)+len(c.Subscriptions))
	ids = append(ids, c.Products...)
	ids = append(ids, c.Subscriptions...)
	return ids
}

var playProductID = regexp.MustCompile(`^[a-z0-9][a-z0-9._]{0,99}$`)

func readPlayBillingConfig(file string) (playBillingConfig, error) {
	var config playBillingConfig
	f, err := os.Open(file)
	if err != nil {
		return config, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (16<<10)+1))
	if err != nil {
		return config, err
	}
	if len(data) > 16<<10 || json.Unmarshal(data, &config) != nil {
		return config, errors.New("Play Billing configuration must be a JSON object of at most 16 KiB")
	}
	der, err := base64.StdEncoding.DecodeString(config.LicenseKey)
	if err != nil {
		return config, errors.New("licenseKey must be the Base64 Google Play licensing public key")
	}
	key, err := x509.ParsePKIXPublicKey(der)
	rsaKey, ok := key.(*rsa.PublicKey)
	if err != nil || !ok || rsaKey.N.BitLen() != 2048 {
		return config, errors.New("licenseKey must be a 2048-bit RSA Google Play licensing public key")
	}
	config.LicenseKey = base64.StdEncoding.EncodeToString(der)
	all := config.CatalogIDs()
	if len(all) == 0 || len(all) > iap.MaxProductIDs {
		return config, fmt.Errorf("nonConsumables and subscriptions must contain 1 to %d Play product IDs", iap.MaxProductIDs)
	}
	seen := make(map[string]bool, len(all))
	for _, id := range all {
		if !playProductID.MatchString(id) || seen[id] {
			return config, errors.New("Play Billing catalog contains an invalid or duplicate Play product ID")
		}
		seen[id] = true
	}
	return config, nil
}

func playBillingLibrariesCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("play-billing-libraries", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "directory for the pinned Play Billing libraries")
	accept := fs.Bool("accept-licenses", false, "accept the applicable licenses for the downloaded libraries")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *out == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: gofastr-native play-billing-libraries --out DIR --accept-licenses")
		return 2
	}
	if !*accept {
		fmt.Fprintln(stderr, "Google Play Billing is subject to the Android SDK License (https://developer.android.com/studio/terms).")
		fmt.Fprintln(stderr, "See docs/iap.md for companion libraries and terms. Use --accept-licenses to download.")
		return 2
	}
	libraries := append(append([]pushLibrary(nil), playBillingLibraries...), playBillingPushCoroutines)
	if err := fetchAndroidLibraries(ctx, *out, libraries, stdout); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "Verified %d libraries in %s. Use --play-billing-libraries with --play-billing-config.\n", len(libraries), *out)
	return 0
}

// Google Play Billing 9.2.1 and its resolved Android runtime dependencies.
// Align the Kotlin JDK compatibility jars with kotlin-stdlib, which now
// provides their implementations. The app owner downloads all artifacts.
var playBillingLibraries = []pushLibrary{
	{"androidx.activity", "activity", "1.2.3", "aar", googleMaven, "1dce0705c334a6b2ef03382418dc7586f4e57ee23817267b403ea8cfc36c824e"},
	{"androidx.annotation", "annotation-experimental", "1.4.1", "aar", googleMaven, "6bd4c7c7476f8260cd3bdbb81183583e93fc9f790c27dea7dc314181cbf87aa0"},
	{"androidx.annotation", "annotation-jvm", "1.8.1", "jar", googleMaven, "9aab326d9492800991854360ac248f493ce7f7c3183519309b78ace9e240f6f6"},
	{"androidx.arch.core", "core-common", "2.2.0", "jar", googleMaven, "65308a06b1c00ee186cb9e19321383f043b993813f1522c47f4a3e3303bdba41"},
	{"androidx.arch.core", "core-runtime", "2.2.0", "aar", googleMaven, "a1be5e0caa2b07623862af6ae21b3ab0718123245184d0e30dea81b53f990a47"},
	{"androidx.collection", "collection-jvm", "1.4.2", "jar", googleMaven, "984ce9bd780055eafb8a105aca3f514686bf7b1b6272ec7c645a98ce40fc7db4"},
	{"androidx.concurrent", "concurrent-futures", "1.1.0", "jar", googleMaven, "0ce067c514a0d1049d1bebdf709e344ed3266fe9744275682937cdcb13334e9e"},
	{"androidx.core", "core-ktx", "1.15.0", "aar", googleMaven, "c72c97ff4a32308bcaf3061eea5ddf33455ce413cee4aa1d5c82440c5759d4bc"},
	{"androidx.core", "core", "1.15.0", "aar", googleMaven, "432b85a1974076e14b487ece4a28c59a84f1b9efc3fc8be72cd7f05d32055e51"},
	{"androidx.customview", "customview", "1.0.0", "aar", googleMaven, "20e5b8f6526a34595a604f56718da81167c0b40a7a94a57daa355663f2594df2"},
	{"androidx.fragment", "fragment", "1.1.0", "aar", googleMaven, "a14c8b8f2153f128e800fbd266a6beab1c283982a29ec570d2cc05d307d81496"},
	{"androidx.interpolator", "interpolator", "1.0.0", "aar", googleMaven, "33193135a64fe21fa2c35eec6688f1a76e512606c0fc83dc1b689e37add7732a"},
	{"androidx.lifecycle", "lifecycle-common", "2.6.2", "jar", googleMaven, "f34831b6c71cd844e1d35d1be49d5e79447c5ab856346531b1e8676fda7374b1"},
	{"androidx.lifecycle", "lifecycle-livedata-core", "2.6.2", "aar", googleMaven, "2256780a3cff4a1e57fbb3d442557c17dc363ab8af105bcaf5261d8e2d5db949"},
	{"androidx.lifecycle", "lifecycle-livedata", "2.6.2", "aar", googleMaven, "67359f609dfc2bf65da1270b23033f856064ec279f058e0a70c715f7c9003031"},
	{"androidx.lifecycle", "lifecycle-runtime", "2.6.2", "aar", googleMaven, "4867fd5279742fba8388821930cb2affe06d81a52814e7e41e70392ea0ef887c"},
	{"androidx.lifecycle", "lifecycle-viewmodel-savedstate", "2.6.2", "aar", googleMaven, "7bc7dcbab17636ec076f12afe4d02671265c389457b1b366b37a0e8cb91e2da0"},
	{"androidx.lifecycle", "lifecycle-viewmodel", "2.6.2", "aar", googleMaven, "e4ff4338999e1c6c9c724719f5d4aa7dd61bf6f545d5256a27a9d375df9f2330"},
	{"androidx.loader", "loader", "1.0.0", "aar", googleMaven, "11f735cb3b55c458d470bed9e25254375b518b4b1bad6926783a7026db0f5025"},
	{"androidx.profileinstaller", "profileinstaller", "1.3.0", "aar", googleMaven, "34e8b2bfc74e23c1525e3da903ae449b7f1b440aef45e18159ee470e91997f48"},
	{"androidx.savedstate", "savedstate", "1.2.1", "aar", googleMaven, "21a7d4bcf6bdb94ad7b9283801529300b4fbb8808ca4f191e0cdce6fd8e4705a"},
	{"androidx.startup", "startup-runtime", "1.1.1", "aar", googleMaven, "e0a6329a371262fe4c450372b70fdaf33b769ef6917094723787cfce896b1dd3"},
	{"androidx.tracing", "tracing", "1.2.0", "aar", googleMaven, "6faa90390d1fdbf0adb9a99bf99de67b94c6c6f35aea9510593a9d17973736a2"},
	{"androidx.versionedparcelable", "versionedparcelable", "1.1.1", "aar", googleMaven, "57e8d93260d18d5b9007c9eed3c64ad159de90c8609ebfc74a347cbd514535a4"},
	{"androidx.viewpager", "viewpager", "1.0.0", "aar", googleMaven, "147af4e14a1984010d8f155e5e19d781f03c1d70dfed02a8e0d18428b8fc8682"},
	{"com.android.billingclient", "billing", "9.2.1", "aar", googleMaven, "6b337b7c7231ac09fa0eb60d7dba45d4f33f1912875192d2a5ec282c136ddbbb"},
	{"com.google.android.datatransport", "transport-api", "3.0.0", "aar", googleMaven, "4e6983c0703b357df6f1c6ceacb1b5dfc2c5006a789c799fec2298b2b5337466"},
	{"com.google.android.datatransport", "transport-backend-cct", "3.1.8", "aar", googleMaven, "e17edd1ef7fd475c90baa4e39422332f27087d34bcb46cb48ce86af9a54a612e"},
	{"com.google.android.datatransport", "transport-runtime", "3.1.8", "aar", googleMaven, "cb9353ef1791ae17097d878ca711e25a9c32cec9042adc49b00cadfee1a7290b"},
	{"com.google.android.gms", "play-services-base", "18.5.0", "aar", googleMaven, "59a5c0c2da12311d75d965ce1f419498536b1a167fb28ff7dfc2dfd9cefa4157"},
	{"com.google.android.gms", "play-services-basement", "18.9.0", "aar", googleMaven, "c6ed7236b1b3ce0296b508a5c0a09108fd52d83559d35cad2639505cd04ab255"},
	{"com.google.android.gms", "play-services-location", "19.0.0", "aar", googleMaven, "6b205c43ba5df751eca8ce9dae7a58effafac7d637fb4fc708a7522d1b99cf80"},
	{"com.google.android.gms", "play-services-places-placereport", "17.0.0", "aar", googleMaven, "2c7fd63ad02f28150ae4ffe4615dac7d694d790e2c4667f777aedc8ee054e929"},
	{"com.google.android.gms", "play-services-tasks", "18.2.0", "aar", googleMaven, "7f2aaa8f502068eaf54356ca92aec04271d6e7c416c52c45c0d23440fcbd1654"},
	{"com.google.firebase", "firebase-encoders-json", "18.0.0", "aar", googleMaven, "80aece7e1ef58957ca2fc1957bc9208ec92a3a9528201331d3c63e3182570f97"},
	{"com.google.firebase", "firebase-encoders-proto", "16.0.0", "jar", googleMaven, "293db96a0d1d43f033167881b638d8fde844e4e5495f5101cf52295765295e0e"},
	{"com.google.firebase", "firebase-encoders", "17.0.0", "jar", googleMaven, "282a5a703f9b7eb56508dde97ea918e95d73318b157050f457f7a86dca750150"},
	{"com.google.guava", "listenablefuture", "1.0", "jar", mavenCentral, "e4ad7607e5c0477c6f890ef26a49cb8d1bb4dffb650bab4502afee64644e3069"},
	{"javax.inject", "javax.inject", "1", "jar", mavenCentral, "91c77044a50c481636c32d916fd89c9118a72195390452c81065080f957de7ff"},
	{"org.jetbrains.kotlin", "kotlin-stdlib-common", "1.8.22", "jar", mavenCentral, "d0c2365e2437ef70f34586d50f055743f79716bcfe65e4bc7239cdd2669ef7c5"},
	{"org.jetbrains.kotlin", "kotlin-stdlib-jdk7", "1.8.22", "jar", mavenCentral, "055f5cb24287fa106100995a7b47ab92126b81e832e875f5fa2cf0bd55693d0b"},
	{"org.jetbrains.kotlin", "kotlin-stdlib-jdk8", "1.8.22", "jar", mavenCentral, "4198b0eaf090a4f25b6f7e5a59581f4314ba8c9f6cd1d13ee9d348e65ed8f707"},
	{"org.jetbrains.kotlin", "kotlin-stdlib", "1.8.22", "jar", mavenCentral, "03a5c3965cc37051128e64e46748e394b6bd4c97fa81c6de6fc72bfd44e3421b"},
	{"org.jetbrains.kotlinx", "kotlinx-coroutines-android", "1.6.4", "jar", mavenCentral, "3fdc0eed5bc4b83ee9622774520a2db25470370eacd1581cac1e37704f095b00"},
	{"org.jetbrains.kotlinx", "kotlinx-coroutines-core-jvm", "1.6.4", "jar", mavenCentral, "c24c8bb27bb320c4a93871501a7e5e0c61607638907b197aef675513d4c820be"},
	{"org.jetbrains", "annotations", "13.0", "jar", mavenCentral, "ace2a10dc8e2d5fd34925ecac03e4988b2c0f851650c94b8cef49ba1bd111478"},
}

var playBillingPushCoroutines = pushLibrary{
	"org.jetbrains.kotlinx", "kotlinx-coroutines-android", "1.10.2", "jar", mavenCentral,
	"e713f1f874244115a07571065cffa0f24f5e78300e9720fea16de3af1d75fd41",
}

type androidLibraryInput struct {
	pushLibrary
	filePath string
}

// When FCM and billing are enabled together, keep the resolved shared
// versions. Keep the Android variants already pinned by FCM.
func androidLibraryInputs(a app) []androidLibraryInput {
	selected := map[string]androidLibraryInput{}
	put := func(l pushLibrary, dir string) {
		selected[l.group+":"+l.name] = androidLibraryInput{l, filepath.Join(dir, l.file())}
	}
	if a.PlayBillingConfig != "" {
		for _, library := range playBillingLibraries {
			put(library, a.PlayBillingLibs)
		}
	}
	if a.PushConfig != "" {
		for _, library := range pushLibraries {
			coord := library.group + ":" + library.name
			if a.PlayBillingConfig != "" {
				switch coord {
				case "androidx.collection:collection":
					continue // Collection 1.4 uses collection-jvm.
				case "androidx.activity:activity", "androidx.annotation:annotation-experimental",
					"androidx.arch.core:core-common", "androidx.arch.core:core-runtime", "androidx.core:core",
					"androidx.lifecycle:lifecycle-common", "androidx.lifecycle:lifecycle-livedata",
					"androidx.lifecycle:lifecycle-livedata-core", "androidx.lifecycle:lifecycle-runtime",
					"androidx.lifecycle:lifecycle-viewmodel", "androidx.savedstate:savedstate":
					continue
				}
			}
			put(library, a.PushLibraries)
		}
		if a.PlayBillingConfig != "" {
			put(playBillingPushCoroutines, a.PlayBillingLibs)
		}
	}
	keys := make([]string, 0, len(selected))
	for coord := range selected {
		keys = append(keys, coord)
	}
	sort.Strings(keys)
	inputs := make([]androidLibraryInput, 0, len(keys))
	for _, coord := range keys {
		inputs = append(inputs, selected[coord])
	}
	return inputs
}

func copyBillingNotices(archive string, assets *os.Root, directory string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, entry := range z.File {
		switch strings.ToLower(path.Base(entry.Name)) {
		case "third_party_licenses.json", "third_party_licenses.txt", "license.txt", "notice.txt", "license", "notice":
			if err := copyZipEntry(assets, entry, path.Join(directory, entry.Name)); err != nil {
				return err
			}
		}
	}
	return nil
}

func mergeBillingQueries(manifest []byte, appID string) (string, error) {
	root, err := parseXMLNode(manifest)
	if err != nil {
		return "", err
	}
	var queries strings.Builder
	for _, child := range root.children {
		if child.name == "queries" {
			for _, query := range child.children {
				query.write(&queries, "        ", appID)
			}
		}
	}
	return queries.String(), nil
}
