package center

import (
	"go/ast"
	"go/token"
	"strings"
)

func jsonImportAlias(file *ast.File) (string, bool) {
	for _, imp := range file.Imports {
		if imp.Path == nil || imp.Path.Value != `"encoding/json"` {
			continue
		}
		if imp.Name == nil {
			return "json", true
		}
		if imp.Name.Name == "_" || imp.Name.Name == "." {
			continue
		}
		return imp.Name.Name, true
	}
	return "", false
}

func collectJSONStreamVars(file *ast.File, alias string) map[string]string {
	vars := map[string]string{}
	ast.Inspect(file, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, rhs := range assign.Rhs {
			if i >= len(assign.Lhs) {
				break
			}
			id, ok := unwrapParens(assign.Lhs[i]).(*ast.Ident)
			if !ok || id.Name == "_" {
				continue
			}
			call, ok := unwrapParens(rhs).(*ast.CallExpr)
			if !ok {
				continue
			}
			sel, ok := unwrapParens(call.Fun).(*ast.SelectorExpr)
			if !ok {
				continue
			}
			pkg, ok := unwrapParens(sel.X).(*ast.Ident)
			if !ok || pkg.Name != alias {
				continue
			}
			if sel.Sel.Name == "NewEncoder" {
				vars[id.Name] = "Encoder"
			} else if sel.Sel.Name == "NewDecoder" {
				vars[id.Name] = "Decoder"
			}
		}
		return true
	})
	return vars
}

func findSwallowedJSONCodecErrors(fset *token.FileSet, file *ast.File) []string {
	alias, ok := jsonImportAlias(file)
	if !ok {
		return nil
	}
	streamVars := collectJSONStreamVars(file, alias)

	var hits []string
	add := func(pos token.Pos, desc string) {
		if hasToleratedJSONErrComment(fset, file, pos) {
			return
		}
		hits = append(hits, fset.Position(pos).String()+": "+desc)
	}

	exemptReturnEQL := map[*ast.BinaryExpr]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		ret, ok := n.(*ast.ReturnStmt)
		if !ok {
			return true
		}
		for _, res := range ret.Results {
			if bin, ok := unwrapParens(res).(*ast.BinaryExpr); ok && bin.Op == token.EQL {
				if _, ok := jsonCodecErrComparedToNil(bin, alias, streamVars); ok {
					exemptReturnEQL[bin] = true
				}
			}
		}
		return true
	})

	checkTwoStmtDrop := func(stmts []ast.Stmt) {
		for i := 0; i+1 < len(stmts); i++ {
			errName, callDesc, ok := assignedJSONCodecErr(stmts[i], alias, streamVars)
			if !ok {
				continue
			}
			ifStmt, ok := stmts[i+1].(*ast.IfStmt)
			if !ok || ifStmt.Init != nil {
				continue
			}
			if isIdentComparedToNil(ifStmt.Cond, errName, token.NEQ) && isDroppedErrBranch(ifStmt.Body, errName) {
				add(ifStmt.Pos(), "swallowed error branch after "+callDesc)
			} else if isIdentComparedToNil(ifStmt.Cond, errName, token.EQL) {
				if elseBlk, ok := ifStmt.Else.(*ast.BlockStmt); ok && isDroppedErrBranch(elseBlk, errName) {
					add(elseBlk.Pos(), "swallowed error else branch after "+callDesc)
				}
			}
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.BlockStmt:
			checkTwoStmtDrop(node.List)
		case *ast.CaseClause:
			checkTwoStmtDrop(node.Body)
		case *ast.CommClause:
			checkTwoStmtDrop(node.Body)
		case *ast.IfStmt:
			if errName, callDesc, ok := assignedJSONCodecErr(node.Init, alias, streamVars); ok {
				if isIdentComparedToNil(node.Cond, errName, token.NEQ) && isDroppedErrBranch(node.Body, errName) {
					add(node.Pos(), "swallowed error branch after "+callDesc)
				} else if isIdentComparedToNil(node.Cond, errName, token.EQL) {
					if elseBlk, ok := node.Else.(*ast.BlockStmt); ok && isDroppedErrBranch(elseBlk, errName) {
						add(elseBlk.Pos(), "swallowed error else branch after "+callDesc)
					}
				}
			}
		case *ast.AssignStmt:
			if len(node.Rhs) == 1 && len(node.Lhs) == 2 {
				if name, ok := jsonCodecCallName(node.Rhs[0], alias, streamVars); ok && (name == "Marshal" || name == "MarshalIndent") {
					if isBlankIdent(node.Lhs[1]) {
						add(node.Pos(), "discarded "+alias+"."+name+" error")
					}
				}
				return true
			}
			for i, rhs := range node.Rhs {
				if i >= len(node.Lhs) {
					break
				}
				if name, ok := jsonCodecCallName(rhs, alias, streamVars); ok && isErrOnlyJSONCodec(name) {
					if isBlankIdent(node.Lhs[i]) {
						add(node.Pos(), "discarded "+name+" error")
					}
				}
			}
		case *ast.ExprStmt:
			if name, ok := jsonCodecCallName(node.X, alias, streamVars); ok {
				add(node.Pos(), "ignored "+name+" call result")
			}
		case *ast.BinaryExpr:
			if name, ok := jsonCodecErrComparedToNil(node, alias, streamVars); ok {
				if node.Op == token.NEQ {
					add(node.Pos(), name+"(...) != nil drops error")
				} else if node.Op == token.EQL && !exemptReturnEQL[node] {
					add(node.Pos(), name+"(...) == nil drops error")
				}
			}
		}
		return true
	})
	return hits
}

func isErrOnlyJSONCodec(name string) bool {
	switch name {
	case "Unmarshal", "NewEncoder.Encode", "NewDecoder.Decode", "Encoder.Encode", "Decoder.Decode":
		return true
	default:
		return false
	}
}

func assignedJSONCodecErr(stmt ast.Stmt, alias string, streamVars map[string]string) (errName, callDesc string, ok bool) {
	assign, ok := stmt.(*ast.AssignStmt)
	if !ok {
		return "", "", false
	}
	if len(assign.Rhs) == 1 && len(assign.Lhs) == 2 {
		if name, ok := jsonCodecCallName(assign.Rhs[0], alias, streamVars); ok && (name == "Marshal" || name == "MarshalIndent") {
			if id, ok := unwrapParens(assign.Lhs[1]).(*ast.Ident); ok && id.Name != "_" {
				return id.Name, alias + "." + name, true
			}
		}
		return "", "", false
	}
	for i, rhs := range assign.Rhs {
		if i >= len(assign.Lhs) {
			break
		}
		if name, ok := jsonCodecCallName(rhs, alias, streamVars); ok && isErrOnlyJSONCodec(name) {
			if id, ok := unwrapParens(assign.Lhs[i]).(*ast.Ident); ok && id.Name != "_" {
				return id.Name, name, true
			}
		}
	}
	return "", "", false
}

func isIdentComparedToNil(expr ast.Expr, name string, op token.Token) bool {
	bin, ok := unwrapParens(expr).(*ast.BinaryExpr)
	if !ok || bin.Op != op {
		return false
	}
	isTarget := func(e ast.Expr) bool {
		id, ok := unwrapParens(e).(*ast.Ident)
		return ok && id.Name == name
	}
	isNil := func(e ast.Expr) bool {
		id, ok := unwrapParens(e).(*ast.Ident)
		return ok && id.Name == "nil"
	}
	return (isTarget(bin.X) && isNil(bin.Y)) || (isNil(bin.X) && isTarget(bin.Y))
}

func jsonCodecCallName(expr ast.Expr, alias string, streamVars map[string]string) (string, bool) {
	call, ok := unwrapParens(expr).(*ast.CallExpr)
	if !ok {
		return "", false
	}
	sel, ok := unwrapParens(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	// 直接包级调用: <alias>.Marshal / <alias>.MarshalIndent / <alias>.Unmarshal
	if pkg, ok := unwrapParens(sel.X).(*ast.Ident); ok {
		if pkg.Name == alias {
			switch sel.Sel.Name {
			case "Marshal", "MarshalIndent", "Unmarshal":
				return sel.Sel.Name, true
			default:
				return "", false
			}
		}
		// 变量绑定调用: enc.Encode / dec.Decode
		if kind, ok := streamVars[pkg.Name]; ok {
			if kind == "Encoder" && sel.Sel.Name == "Encode" {
				return "Encoder.Encode", true
			}
			if kind == "Decoder" && sel.Sel.Name == "Decode" {
				return "Decoder.Decode", true
			}
		}
		return "", false
	}
	// 链式调用: <alias>.NewEncoder(...).Encode(...) / <alias>.NewDecoder(...).Decode(...)
	recvCall, ok := unwrapParens(sel.X).(*ast.CallExpr)
	if !ok {
		return "", false
	}
	recvSel, ok := unwrapParens(recvCall.Fun).(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	recvPkg, ok := unwrapParens(recvSel.X).(*ast.Ident)
	if !ok || recvPkg.Name != alias {
		return "", false
	}
	if recvSel.Sel.Name == "NewEncoder" && sel.Sel.Name == "Encode" {
		return "NewEncoder.Encode", true
	}
	if recvSel.Sel.Name == "NewDecoder" && sel.Sel.Name == "Decode" {
		return "NewDecoder.Decode", true
	}
	return "", false
}

func isBlankIdent(expr ast.Expr) bool {
	id, ok := unwrapParens(expr).(*ast.Ident)
	return ok && id.Name == "_"
}

func hasToleratedJSONErrComment(fset *token.FileSet, file *ast.File, pos token.Pos) bool {
	target := fset.Position(pos)
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			cp := fset.Position(c.Pos())
			if cp.Filename != target.Filename {
				continue
			}
			if cp.Line != target.Line && cp.Line != target.Line-1 {
				continue
			}
			text := strings.TrimPrefix(c.Text, "//")
			if strings.HasPrefix(text, "/*") {
				text = strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
			}
			text = strings.TrimSpace(text)
			const marker = "json-err-tolerated:"
			if idx := strings.Index(text, marker); idx >= 0 {
				reason := strings.TrimSpace(text[idx+len(marker):])
				if reason != "" {
					return true
				}
			}
		}
	}
	return false
}

func isLogOnlyCallStmt(stmt ast.Stmt) bool {
	es, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := unwrapParens(es.X).(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := unwrapParens(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if pkg, ok := unwrapParens(sel.X).(*ast.Ident); ok {
		if pkg.Name == "slog" {
			return true
		}
		if pkg.Name == "log" {
			switch sel.Sel.Name {
			case "Print", "Printf", "Println", "Output":
				return true
			}
			return false
		}
		if pkg.Name == "tasks" && sel.Sel.Name == "note" {
			return true
		}
		return false
	}
	if recvSel, ok := unwrapParens(sel.X).(*ast.SelectorExpr); ok {
		if recvSel.Sel.Name == "tasks" && sel.Sel.Name == "note" {
			return true
		}
	}
	return false
}

func isDroppedErrBranch(body *ast.BlockStmt, errName string) bool {
	if body == nil {
		return false
	}
	if len(body.List) == 0 {
		return true
	}
	hasReturn := false
	for _, stmt := range body.List {
		switch s := stmt.(type) {
		case *ast.ReturnStmt:
			hasReturn = true
		case *ast.BranchStmt:
			if s.Tok != token.CONTINUE {
				return false
			}
		default:
			if !isLogOnlyCallStmt(stmt) {
				return false
			}
		}
	}
	if !hasReturn {
		return true
	}
	usedErrOrExplicit := false
	for _, stmt := range body.List {
		ret, ok := stmt.(*ast.ReturnStmt)
		if !ok {
			continue
		}
		if returnUsesErrOrExplicitMarker(ret, errName) {
			usedErrOrExplicit = true
			break
		}
	}
	return !usedErrOrExplicit
}

func returnUsesErrOrExplicitMarker(ret *ast.ReturnStmt, errName string) bool {
	found := false
	for _, res := range ret.Results {
		ast.Inspect(res, func(n ast.Node) bool {
			if found || n == nil {
				return false
			}
			switch node := n.(type) {
			case *ast.SelectorExpr:
				// Only inspect the receiver (e.g. err.Error()), never field names like x.err.
				ast.Inspect(node.X, func(inner ast.Node) bool {
					if found || inner == nil {
						return false
					}
					if id, ok := inner.(*ast.Ident); ok && id.Name == errName {
						found = true
						return false
					}
					return true
				})
				return false
			case *ast.Ident:
				if node.Name == errName {
					found = true
					return false
				}
			}
			return true
		})
		if found {
			return true
		}
	}
	return false
}

func jsonCodecErrComparedToNil(bin *ast.BinaryExpr, alias string, streamVars map[string]string) (string, bool) {
	isNil := func(expr ast.Expr) bool {
		id, ok := unwrapParens(expr).(*ast.Ident)
		return ok && id.Name == "nil"
	}
	errCodecName := func(expr ast.Expr) (string, bool) {
		name, ok := jsonCodecCallName(expr, alias, streamVars)
		if !ok || !isErrOnlyJSONCodec(name) {
			return "", false
		}
		return name, true
	}
	if isNil(bin.Y) {
		return errCodecName(bin.X)
	}
	if isNil(bin.X) {
		return errCodecName(bin.Y)
	}
	return "", false
}
