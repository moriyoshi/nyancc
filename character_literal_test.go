package nyancc

import "testing"

func TestWideMulticharacterConstantInPreprocessing(t *testing.T) {
	checkPreprocessing(t, "#if L'ab' == L'b' && L'a\\0' == 0\nok\n#endif\n", []string{"ok"})
}
