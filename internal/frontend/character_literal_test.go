package frontend

import "testing"

func TestParseCharacterConstant(t *testing.T) {
	tests := []struct {
		text  string
		value uint64
		typ   TargetInt
		fail  bool
	}{
		{"'a'", 97, TargetIntType, false},
		{"'\\n'", 10, TargetIntType, false},
		{"'\\7'", 7, TargetIntType, false},
		{"'\\123'", 83, TargetIntType, false},
		{"'\\x41'", 65, TargetIntType, false},
		{"'\\x{41}'", 65, TargetIntType, false},
		{"'\\o{101}'", 65, TargetIntType, false},
		{"'\\u{41}'", 65, TargetIntType, false},
		{"'\\xff'", ^uint64(0), TargetIntType, false},
		{"'ab'", 0x6162, TargetIntType, false},
		{"u8'\\xff'", 255, targetUChar, false},
		{"u'\\u03b1'", 0x3b1, TargetUShort, false},
		{"U'\\U0001f600'", 0x1f600, TargetUInt, false},
		{"L'\\U0001f600'", 0x1f600, TargetIntType, false},
		{"L'ab'", 'b', TargetIntType, false},
		{"L'a\\U0001f600'", 0x1f600, TargetIntType, false},
		{"L'a\\0'", 0, TargetIntType, false},
		{"L'a\\xffffffff'", ^uint64(0), TargetIntType, false},
		{"'\\u03b1'", 0xceb1, TargetIntType, false},
		{"u8'\\u03b1'", 0, TargetInt{}, true},
		{"u'\\U0001f600'", 0, TargetInt{}, true},
		{"'\\x100'", 0, TargetInt{}, true},
		{"'\\x{}'", 0, TargetInt{}, true},
		{"'\\z'", 0, TargetInt{}, true},
		{"u'ab'", 0, TargetInt{}, true},
		{"u8'ab'", 0, TargetInt{}, true},
		{"U'ab'", 0, TargetInt{}, true},
		{"'abcde'", 0x62636465, TargetIntType, false},
		{"'\\377abc'", ^uint64(0)&^0xffffffff | 0xff616263, TargetIntType, false},
		{"'zabcdefg'", 0x64656667, TargetIntType, false},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			value, typ, err := parseCharacterConstant(PpToken{Kind: ppCharacter, Text: tt.text}, TargetFor("amd64"))
			if (err != nil) != tt.fail || err == nil && (value != tt.value || typ != tt.typ) {
				t.Fatalf("got %#x, %v, %v; want %#x, %v, error %v", value, typ, err, tt.value, tt.typ, tt.fail)
			}
		})
	}
}
