package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// tlsImageSymbol names the initial contents copied into each thread's storage.
const tlsImageSymbol = "c:tls:image"

type tlsLayout struct {
	offsets     map[string]int
	size, align int
}

// layoutThreadLocalObjects packs definitions into one initialization image.
// Relocations remain relative to the image, and are resolved by the binder.
func layoutThreadLocalObjects(objects []frontend.LinkedIntObject, data map[string]frontend.NativeDataObject) (tlsLayout, error) {
	layout := tlsLayout{offsets: make(map[string]int), align: 1}
	maxInt := int(^uint(0) >> 1)
	for _, obj := range objects {
		if !obj.Declaration.ThreadLocal {
			continue
		}
		image, ok := data[obj.Symbol]
		if !ok {
			return tlsLayout{}, fmt.Errorf("missing thread-local image for %q", obj.Symbol)
		}
		if image.Size <= 0 || image.Align <= 0 || image.Align&(image.Align-1) != 0 || len(image.Contents) > image.Size {
			return tlsLayout{}, fmt.Errorf("invalid thread-local image for %q", obj.Symbol)
		}
		if _, exists := layout.offsets[obj.Symbol]; exists {
			return tlsLayout{}, fmt.Errorf("duplicate thread-local image %q", obj.Symbol)
		}
		if layout.size > maxInt-(image.Align-1) {
			return tlsLayout{}, fmt.Errorf("thread-local layout overflow")
		}
		offset := (layout.size + image.Align - 1) &^ (image.Align - 1)
		if offset > maxInt-image.Size {
			return tlsLayout{}, fmt.Errorf("thread-local layout overflow")
		}
		layout.offsets[obj.Symbol] = offset
		layout.size = offset + image.Size
		layout.align = max(layout.align, image.Align)
	}
	if len(layout.offsets) == 0 {
		return layout, nil
	}
	if _, exists := data[tlsImageSymbol]; exists {
		return tlsLayout{}, fmt.Errorf("thread-local image symbol collision")
	}
	if layout.size > maxInt-(layout.align-1) {
		return tlsLayout{}, fmt.Errorf("thread-local layout overflow")
	}
	layout.size = (layout.size + layout.align - 1) &^ (layout.align - 1)
	combined := frontend.NativeDataObject{Size: layout.size, Align: layout.align}
	for _, obj := range objects {
		offset, ok := layout.offsets[obj.Symbol]
		if !ok {
			continue
		}
		image := data[obj.Symbol]
		if len(image.Contents) != 0 {
			end := offset + len(image.Contents)
			if end > len(combined.Contents) {
				combined.Contents = append(combined.Contents, make([]byte, end-len(combined.Contents))...)
			}
			copy(combined.Contents[offset:end], image.Contents)
		}
		for _, address := range image.Addresses {
			if address.Offset < 0 || image.Size < hostWordBytes || address.Offset > image.Size-hostWordBytes {
				return tlsLayout{}, fmt.Errorf("invalid thread-local relocation for %q", obj.Symbol)
			}
			address.Offset += offset
			combined.Addresses = append(combined.Addresses, address)
		}
	}
	for symbol := range layout.offsets {
		delete(data, symbol)
	}
	data[tlsImageSymbol] = combined
	return layout, nil
}
