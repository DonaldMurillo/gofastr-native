package projectfs

// writeOwnerOnly writes b to path as 0600 even when path already exists
// with a wider mode (os.WriteFile's mode applies only at create).
func WriteOwnerOnly(path string, b []byte) error {
	_, err := WriteFileIfChanged(path, b, 0o600)
	return err
}
