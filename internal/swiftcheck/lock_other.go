//go:build !unix

package swiftcheck

func lockFile(string) (func(), error) {
	return func() {}, nil
}
