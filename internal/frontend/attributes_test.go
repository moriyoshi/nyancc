package frontend

import "testing"

func TestAttributeSpecifierParsing(t *testing.T) {
	for _, tc := range []struct {
		source string
		valid  bool
	}{
		{`[[]] [[,,,]]`, true},
		{`[[maybe_unused, __deprecated__("old"), vendor::custom({[a](b)})]]`, true},
		{`[[unknown]]`, false},
		{`[[vendor::custom({[a})]]`, false},
		{`[[nodiscard()]]`, false},
		{`[[deprecated(4)]]`, false},
		{`[[maybe_unused()]]`, false},
		{`[[vendor::]]`, false},
		{`[[maybe_unused deprecated]]`, false},
	} {
		tokens, err := LexSource(tc.source + "\n")
		if err != nil {
			t.Fatal(err)
		}
		p := &intParser{tokens: tokens}
		_, err = p.attributeSpecifiers()
		if (err == nil) != tc.valid {
			t.Errorf("%s: error = %v", tc.source, err)
		}
	}
}

func TestFallthroughSuccessors(t *testing.T) {
	fall := func() *IntStatement { return &IntStatement{Op: "fallthrough"} }
	label := func() *IntStatement { return &IntStatement{Op: "case"} }
	block := func(s ...*IntStatement) *IntStatement { return &IntStatement{Op: "block", Statements: s} }
	for _, tc := range []struct {
		name  string
		body  *IntStatement
		valid bool
	}{
		{"case follows", block(fall(), label()), true},
		{"nested block", block(block(fall()), label()), true},
		{"intervening block item", block(fall(), &IntStatement{Op: "empty"}, label()), false},
		{"no label", block(fall()), false},
		{"outside loop iteration", block(&IntStatement{Op: "while", ThenBranch: block(fall())}, label()), false},
		{"within loop iteration", block(&IntStatement{Op: "while", ThenBranch: block(fall(), label())}), true},
	} {
		if err := validateSwitchFallthrough(tc.body, nil); (err == nil) != tc.valid {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}
