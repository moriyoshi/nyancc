package nyancc

import "testing"

func TestConditionalRecordCompositeType(t *testing.T) {
	const source = `
struct Data { int (*first)[2]; int (*second)[]; };
struct Data root;
int f(void) {
    struct Data *outer = &root;
    struct Data { int (*first)[]; int (*second)[3]; };
    extern struct Data root;
    static_assert(sizeof *(1 ? *outer : root).first == 2 * sizeof(int));
    static_assert(sizeof *(1 ? *outer : root).second == 3 * sizeof(int));
    static_assert(sizeof *(1 ? root : *outer).first == 2 * sizeof(int));
    static_assert(sizeof *(1 ? root : *outer).second == 3 * sizeof(int));
    return 0;
}`
	if _, err := parseUnitTest(t, source); err != nil {
		t.Fatal(err)
	}
}
