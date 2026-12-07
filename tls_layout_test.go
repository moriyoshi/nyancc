package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func TestThreadLocalLayout(t *testing.T) {
	tls := func(name string) frontend.LinkedIntObject {
		return frontend.LinkedIntObject{Symbol: name, Declaration: &frontend.IntObjectDecl{ThreadLocal: true}}
	}
	objects := []frontend.LinkedIntObject{tls("a"), tls("b"), {Symbol: "ordinary", Declaration: &frontend.IntObjectDecl{}}}
	data := map[string]frontend.NativeDataObject{
		"a":        {Size: 4, Align: 4, Contents: []byte{1, 2}},
		"b":        {Size: 16, Align: 8, Contents: []byte{3}, Addresses: []frontend.NativeDataAddress{{Offset: 8, Symbol: "ordinary"}}},
		"ordinary": {Size: 8, Align: 8},
	}
	layout, err := layoutThreadLocalObjects(objects, data)
	if err != nil {
		t.Fatal(err)
	}
	image := data[tlsImageSymbol]
	if layout.offsets["a"] != 0 || layout.offsets["b"] != 8 || layout.size != 24 || layout.align != 8 || image.Size != 24 || image.Align != 8 || len(image.Contents) != 9 || image.Contents[0] != 1 || image.Contents[8] != 3 || len(image.Addresses) != 1 || image.Addresses[0].Offset != 16 {
		t.Fatalf("layout %+v image %+v", layout, image)
	}
	if _, ok := data["a"]; ok {
		t.Fatal("individual TLS image retained")
	}
	if _, ok := data["ordinary"]; !ok {
		t.Fatal("ordinary data removed")
	}
}
