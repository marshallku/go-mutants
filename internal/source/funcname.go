package source

import "go/ast"

// OutsideFunc is the function field of a mutant ID for code outside every function declaration.
const OutsideFunc = "_"

// FuncName is the function field of a mutant ID for code in decl: "Recv.Method" for a method, with pointer and
// type arguments dropped from the receiver, otherwise the function name.
func FuncName(decl *ast.FuncDecl) string {
	if decl.Recv == nil {
		return decl.Name.Name
	}
	return receiverName(decl.Recv.List[0].Type) + "." + decl.Name.Name
}

func receiverName(expr ast.Expr) string {
	for {
		switch t := expr.(type) {
		case *ast.StarExpr:
			expr = t.X
		case *ast.IndexExpr:
			expr = t.X
		case *ast.IndexListExpr:
			expr = t.X
		case *ast.Ident:
			return t.Name
		default:
			return OutsideFunc
		}
	}
}
