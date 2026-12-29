// Package service wires compiled service extensions to their typed decoders.
package service

import (
	"io/fs"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

// Definition loads a built-in manifest and uses the same decoder at admission
// and completion. An invalid embedded manifest is a packaging error.
func Definition[R any, Q interface{ Accept(R) error }](assets fs.ReadFileFS, request func(extension.ServiceOperation) (Q, error), result func(string) (R, error)) extension.Definition {
	data, err := assets.ReadFile(extension.ManifestName)
	if err != nil {
		panic(err)
	}
	manifest, err := extension.ParseManifest(data)
	if err != nil {
		panic(err)
	}
	return extension.Definition{
		Manifest: manifest, Assets: assets,
		ValidateService: func(operation extension.ServiceOperation) error {
			_, err := request(operation)
			return err
		},
		AcceptService: func(operation extension.ServiceOperation, raw string) error {
			req, err := request(operation)
			if err != nil {
				return err
			}
			res, err := result(raw)
			if err != nil {
				return err
			}
			return req.Accept(res)
		},
	}
}
