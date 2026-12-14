package opencode

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func canonicalTestDir(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func testAbsPath(elem ...string) string {
	base := "/"
	if runtime.GOOS == "windows" {
		base = `C:\`
	}
	return filepath.Join(append([]string{base}, elem...)...)
}

func testFileURI(absPath string) string {
	slash := filepath.ToSlash(absPath)
	uri := url.URL{Scheme: "file", Path: slash}
	if filepath.VolumeName(absPath) != "" && !strings.HasPrefix(slash, "/") {
		uri.Path = "/" + slash
	}
	return uri.String()
}
