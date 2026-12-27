//go:build !unix

package clientconfig

func withAdvisoryFileLock(_ string, fn func() error) error {
	return fn()
}
