package frontend

import (
	"strings"
	"testing"
)

func TestAudit6xPredefinedMacroRedefinition(t *testing.T) {
	for _, name := range []string{
		"__STDC_EMBED_NOT_FOUND__", "__STDC_EMBED_FOUND__", "__STDC_EMBED_EMPTY__",
		"__DATE__", "__TIME__", "__FILE__", "__LINE__", "__STDC__", "__STDC_VERSION__",
		"__STDC_HOSTED__", "__STDC_UTF_16__", "__STDC_UTF_32__", "__has_include",
		"__has_embed", "__has_c_attribute", "defined",
	} {
		for _, d := range []string{"#define " + name + " 1\n", "#undef " + name + "\n", "#define " + name + "(x) x\n"} {
			if _, err := PreprocessSource(d); err == nil || !strings.Contains(err.Error(), "") {
				t.Errorf("accepted %q", d)
			}
		}
	}
}
