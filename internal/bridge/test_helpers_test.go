package bridge

import (
	"encoding/json"
	"path/filepath"
	"runtime"
)

func testAbsPath(elem ...string) string {
	base := "/"
	if runtime.GOOS == "windows" {
		base = `C:\`
	}
	return filepath.Join(append([]string{base}, elem...)...)
}

func testJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
