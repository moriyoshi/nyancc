package frontend

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

// Opening a FIFO blocks forever and a device such as /dev/zero never ends, so
// #include and #embed refuse anything that is not a regular file.
func TestRobustIncludeEmbedNonRegular(t *testing.T) {
	for _, mode := range []fs.FileMode{fs.ModeNamedPipe, fs.ModeDevice | fs.ModeCharDevice, fs.ModeSocket} {
		files := fstest.MapFS{"p": {Data: []byte("int x;\n"), Mode: mode}}
		opts := SourceOptions{Name: "main.c", IncludeFS: files}
		for _, src := range []string{"#include \"p\"\n", "const char d[]={\n#embed \"p\"\n};\n"} {
			_, _, err := PreprocessSourceMap(src, opts, TargetFor("arm64"))
			if err == nil || !strings.Contains(err.Error(), "not a regular file") {
				t.Errorf("mode %v, %q: %v", mode, src, err)
			}
		}
	}
}
