package embedded

import (
	_ "embed"
	"sync"

	"github.com/colormechadd/mailaroo/internal/docs"
)

//go:embed docs_index.json
var indexJSON []byte

var (
	once     sync.Once
	cached   *docs.Index
	cachedOK error
)

// Default returns the build-time compiled and indexed documentation embedded in the binary.
func Default() (*docs.Index, error) {
	once.Do(func() {
		cached, cachedOK = docs.LoadJSON(indexJSON)
	})
	return cached, cachedOK
}
