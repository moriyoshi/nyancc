package frontend

func goABIDecl(unit *IntTranslationUnit, name string) *IntFunctionDecl {
	for _, decl := range unit.Declarations {
		if decl.Name == name {
			return decl
		}
	}
	return nil
}
