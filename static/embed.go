package static

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"strings"
)

//go:embed css/output.css img js vendor
var FS embed.FS

var assetHashes = map[string]string{}

func init() {
	_ = fs.WalkDir(FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, err := FS.ReadFile(path)
		if err != nil {
			return nil
		}
		sum := sha256.Sum256(data)
		assetHashes["/static/"+path] = hex.EncodeToString(sum[:6])
		return nil
	})
}

// AssetURL returns path with a content-hash query parameter (?v=...) for
// deterministic cache-busting whenever an embedded asset changes.
func AssetURL(path string) string {
	if h, ok := assetHashes[path]; ok {
		if strings.Contains(path, "?") {
			return path + "&v=" + h
		}
		return path + "?v=" + h
	}
	return path
}
