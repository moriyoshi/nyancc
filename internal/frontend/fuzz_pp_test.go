package frontend

// Differential fuzzing of §6.10: macro expansion token streams are compared
// with gcc -E -P, and #if/#elif evaluation with a Go model and gcc.

func nyanccPreprocess(src string) ([]string, error) {
	toks, err := PreprocessSource(src)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, tk := range toks {
		if tk.Kind == PpNewline || tk.Kind == PpEOF {
			continue
		}
		out = append(out, tk.SourceSpelling())
	}
	return out, nil
}
