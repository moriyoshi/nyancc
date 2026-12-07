package frontend

import (
	"reflect"
	"testing"
	"testing/fstest"
)

// 6.10.2p7: unsupported embed parameters in a __has_embed expression make it
// evaluate to __STDC_EMBED_NOT_FOUND__ rather than being diagnosed.
func TestAudit6xHasEmbedUnsupportedParameter(t *testing.T) {
	fs := fstest.MapFS{"data": {Data: []byte{7}}, "empty": {}}
	src := `#if __has_embed("data" bogus) == __STDC_EMBED_NOT_FOUND__ && __has_embed("data" bogus(1, (2))) == 0
a
#endif
#if __has_embed("data") == __STDC_EMBED_FOUND__ && __has_embed("empty") == __STDC_EMBED_EMPTY__ && __has_embed("none") == __STDC_EMBED_NOT_FOUND__
b
#endif
#if __STDC_EMBED_NOT_FOUND__ == 0 && __STDC_EMBED_FOUND__ == 1 && __STDC_EMBED_EMPTY__ == 2
c
#endif
#if __has_embed("data" limit(0)) == 2 && __has_embed("data" __limit__(1)) == 1
d
#endif
`
	got := a6xTexts(t, src, SourceOptions{IncludeFS: fs})
	if want := []string{"a", "b", "c", "d"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if _, err := PreprocessSourceWithOptions("#embed \"data\" bogus\n", SourceOptions{IncludeFS: fs}); err == nil {
		t.Fatal("#embed accepted unknown parameter")
	}
}
