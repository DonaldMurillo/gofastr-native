package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
)

type androidLibraryBuild struct {
	jars, packages, resources []string
	assets                    string
}

func prepareAndroidLibraries(r *runner, a *app, dir string) (androidLibraryBuild, error) {
	var build androidLibraryBuild
	root := filepath.Join(dir, "libraries")
	inputs := androidLibraryInputs(*a)
	err := r.do("verify and unpack Android libraries", func() error {
		if a.PushConfig != "" {
			if _, err := readGoogleServices(a.PushConfig, a.ID); err != nil {
				return err
			}
		}
		if a.PlayBillingConfig != "" {
			var err error
			a.PlayBilling, err = readPlayBillingConfig(a.PlayBillingConfig)
			if err != nil {
				return err
			}
		}
		if err := os.RemoveAll(root); err != nil {
			return err
		}
		var notices *os.Root
		if a.PlayBillingConfig != "" {
			build.assets = filepath.Join(root, "assets")
			var err error
			notices, err = mkRoot(filepath.Join(build.assets, "play-billing"))
			if err != nil {
				return err
			}
			defer notices.Close()
		}
		var manifests [][]byte
		for _, library := range inputs {
			if err := verifyPushLibrary(library.filePath, library.pushLibrary); err != nil {
				return err
			}
			name := library.group + "_" + library.name
			if notices != nil {
				if err := copyBillingNotices(library.filePath, notices, name); err != nil {
					return err
				}
			}
			if library.ext == "jar" {
				build.jars = append(build.jars, library.filePath)
				continue
			}
			dst := filepath.Join(root, name)
			manifest, jars, err := unpackLibraryAAR(library.filePath, dst)
			if err != nil {
				return fmt.Errorf("%s: %w", library.filePath, err)
			}
			if library.group == "com.android.billingclient" {
				a.LibraryQueries, err = mergeBillingQueries(manifest, a.ID)
				if err != nil {
					return err
				}
			}
			if notices != nil {
				for _, jar := range jars {
					if err := copyBillingNotices(jar, notices, name+"/"+filepath.Base(jar)); err != nil {
						return err
					}
				}
			}
			build.jars = append(build.jars, jars...)
			manifests = append(manifests, manifest)
			res := filepath.Join(dst, "res")
			if projectfs.IsDir(res) {
				pkg, err := manifestPackage(manifest)
				if err != nil {
					return fmt.Errorf("%s: %w", library.filePath, err)
				}
				build.resources = append(build.resources, res)
				if !slices.Contains(build.packages, pkg) {
					build.packages = append(build.packages, pkg)
				}
			}
		}
		var err error
		a.LibraryPermissions, a.LibraryComponents, err = mergeLibraryManifests(manifests, a.ID, androidHostPermissions(*a))
		return err
	})
	return build, err
}

func (build androidLibraryBuild) resourceArgs(r *runner, sdk androidSDK) ([]string, error) {
	var args []string
	for _, res := range build.resources {
		compiled := filepath.Dir(res) + ".zip"
		if err := r.run("compile Android library resources", sdk.tool("aapt2"), "compile", "--dir", res, "-o", compiled); err != nil {
			return nil, err
		}
		args = append(args, "-R", compiled)
	}
	if build.assets != "" {
		args = append(args, "-A", build.assets)
	}
	return args, nil
}
