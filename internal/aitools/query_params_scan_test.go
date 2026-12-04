package aitools

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The query parameters each route reads are taken from the gin handlers in
// internal/api, so the catalog can show them (audit F-03). The table is
// generated; this test fails when it is stale. Regenerate with
//
//	UPDATE_QUERY_PARAMS=1 go test ./internal/aitools -run TestRouteQueryParamsUpToDate
func TestRouteQueryParamsUpToDate(t *testing.T) {
	scanned, err := scanRouteQueryParams(filepath.Join("..", "api"))
	if err != nil {
		t.Fatal(err)
	}
	generated := renderRouteQueryParams(scanned)
	const target = "query_params_gen.go"
	if os.Getenv("UPDATE_QUERY_PARAMS") == "1" {
		if err := os.WriteFile(target, generated, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	current, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.ReplaceAll(current, []byte("\r\n"), []byte("\n")), generated) {
		t.Fatalf("%s is stale; run UPDATE_QUERY_PARAMS=1 go test ./internal/aitools -run TestRouteQueryParamsUpToDate", target)
	}
}

// The routes the audit tripped over read what the catalog now says.
func TestRouteQueryParamsKnownRoutes(t *testing.T) {
	names := func(route string) []string {
		out := []string{}
		for _, param := range routeQueryParams[route] {
			out = append(out, param.Name)
		}
		return out
	}
	if got := names("database.connection"); strings.Join(got, ",") != "engine" {
		t.Fatalf("database.connection reads %v", got)
	}
	if _, ok := routeQueryParams["probe.checks"]; !ok {
		t.Fatal("probe.checks was not scanned")
	}
	if got := names("probe.checks"); len(got) != 0 {
		t.Fatalf("probe.checks reads %v; the catalog would promise them", got)
	}
}

type scannedParam struct {
	name     string
	fallback string
}

type queryScanner struct {
	funcs   map[string]*ast.FuncDecl
	methods map[string]*ast.FuncDecl
	byName  map[string][]string
}

func scanRouteQueryParams(dir string) (map[string][]scannedParam, error) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	scanner := queryScanner{funcs: map[string]*ast.FuncDecl{}, methods: map[string]*ast.FuncDecl{}, byName: map[string][]string{}}
	files := []*ast.File{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if fn.Recv == nil || len(fn.Recv.List) == 0 {
				scanner.funcs[fn.Name.Name] = fn
				continue
			}
			typ := typeName(fn.Recv.List[0].Type)
			scanner.methods[typ+"."+fn.Name.Name] = fn
			scanner.byName[fn.Name.Name] = append(scanner.byName[fn.Name.Name], typ)
		}
	}
	routes := map[string][]scannedParam{}
	unresolved := map[string]bool{}
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || len(call.Args) < 2 {
					return true
				}
				selector, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch selector.Sel.Name {
				case "GET", "POST", "PUT", "PATCH", "DELETE", "Handle", "Any":
				default:
					return true
				}
				route := ginPathName(call.Args[0])
				if route == "" {
					return true
				}
				handler := call.Args[len(call.Args)-1]
				params, ok := scanner.handlerParams(fn, handler)
				if !ok {
					unresolved[route] = true
					return true
				}
				routes[route] = mergeParams(routes[route], params)
				return true
			})
		}
	}
	// A route registered twice with one unresolved handler stays out: the
	// table must not claim a complete list it does not have.
	for route := range unresolved {
		delete(routes, route)
	}
	return routes, nil
}

func typeName(expr ast.Expr) string {
	switch typed := expr.(type) {
	case *ast.StarExpr:
		return typeName(typed.X)
	case *ast.Ident:
		return typed.Name
	case *ast.IndexExpr:
		return typeName(typed.X)
	}
	return ""
}

func ginPathName(expr ast.Expr) string {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return ""
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "GinPath" {
		return ""
	}
	literal, ok := call.Args[0].(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return ""
	}
	value, err := strconv.Unquote(literal.Value)
	if err != nil {
		return ""
	}
	return value
}

// varType finds the named type of a variable in a function: a parameter,
// the receiver, or a local set from &T{...}, T{...} or NewT(...).
func (s queryScanner) varType(fn *ast.FuncDecl, name string) string {
	fields := []*ast.Field{}
	if fn.Recv != nil {
		fields = append(fields, fn.Recv.List...)
	}
	if fn.Type.Params != nil {
		fields = append(fields, fn.Type.Params.List...)
	}
	for _, field := range fields {
		for _, ident := range field.Names {
			if ident.Name == name {
				return typeName(field.Type)
			}
		}
	}
	found := ""
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok || found != "" {
			return found == ""
		}
		for i, left := range assign.Lhs {
			ident, ok := left.(*ast.Ident)
			if !ok || ident.Name != name || i >= len(assign.Rhs) {
				continue
			}
			found = s.exprType(assign.Rhs[i])
		}
		return found == ""
	})
	return found
}

func (s queryScanner) exprType(expr ast.Expr) string {
	switch typed := expr.(type) {
	case *ast.UnaryExpr:
		return s.exprType(typed.X)
	case *ast.CompositeLit:
		return typeName(typed.Type)
	case *ast.CallExpr:
		if ident, ok := typed.Fun.(*ast.Ident); ok {
			if callee := s.funcs[ident.Name]; callee != nil && callee.Type.Results != nil && len(callee.Type.Results.List) > 0 {
				return typeName(callee.Type.Results.List[0].Type)
			}
		}
	}
	return ""
}

func (s queryScanner) handlerParams(fn *ast.FuncDecl, handler ast.Expr) ([]scannedParam, bool) {
	switch typed := handler.(type) {
	case *ast.SelectorExpr:
		target := s.resolveMethod(fn, typed)
		if target == nil {
			return nil, false
		}
		return s.collect(target, map[string]bool{}, nil, 0)
	case *ast.Ident:
		target := s.funcs[typed.Name]
		if target == nil {
			return nil, false
		}
		return s.collect(target, map[string]bool{}, nil, 0)
	case *ast.FuncLit:
		ctx := contextParam(typed.Type)
		if ctx == "" {
			return nil, false
		}
		return s.collectBody(fn, typed.Body, ctx, map[string]bool{}, nil, 0)
	}
	return nil, false
}

func (s queryScanner) resolveMethod(fn *ast.FuncDecl, selector *ast.SelectorExpr) *ast.FuncDecl {
	if ident, ok := selector.X.(*ast.Ident); ok {
		if typ := s.varType(fn, ident.Name); typ != "" {
			if target := s.methods[typ+"."+selector.Sel.Name]; target != nil {
				return target
			}
		}
	}
	if types := s.byName[selector.Sel.Name]; len(types) == 1 {
		return s.methods[types[0]+"."+selector.Sel.Name]
	}
	return nil
}

func contextParam(signature *ast.FuncType) string {
	if signature.Params == nil {
		return ""
	}
	for _, field := range signature.Params.List {
		star, ok := field.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		selector, ok := star.X.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "Context" {
			continue
		}
		if pkg, ok := selector.X.(*ast.Ident); ok && pkg.Name == "gin" && len(field.Names) > 0 {
			return field.Names[0].Name
		}
	}
	return ""
}

func (s queryScanner) collect(fn *ast.FuncDecl, seen map[string]bool, literals map[string][]string, depth int) ([]scannedParam, bool) {
	ctx := contextParam(fn.Type)
	if ctx == "" {
		return nil, true
	}
	key := fn.Name.Name
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		key = typeName(fn.Recv.List[0].Type) + "." + key
	}
	if literals == nil {
		if seen[key] {
			return nil, true
		}
		seen[key] = true
	}
	return s.collectBody(fn, fn.Body, ctx, seen, literals, depth)
}

var queryReaders = map[string]bool{"Query": true, "DefaultQuery": true, "GetQuery": true, "QueryArray": true, "GetQueryArray": true, "QueryMap": true, "GetQueryMap": true}

func (s queryScanner) collectBody(fn *ast.FuncDecl, body *ast.BlockStmt, ctx string, seen map[string]bool, literals map[string][]string, depth int) ([]scannedParam, bool) {
	params := []scannedParam{}
	// Names a string variable can hold: literals passed in by the caller and
	// "for _, key := range []string{...}" loops.
	values := map[string][]string{}
	for name, list := range literals {
		values[name] = list
	}
	// Variables holding ctx.Request.URL.Query().
	urlQueries := map[string]bool{}
	ast.Inspect(body, func(node ast.Node) bool {
		switch typed := node.(type) {
		case *ast.RangeStmt:
			if ident, ok := typed.Value.(*ast.Ident); ok {
				if list := scanStringList(typed.X); len(list) > 0 {
					values[ident.Name] = list
				}
			}
		case *ast.AssignStmt:
			for i, left := range typed.Lhs {
				if ident, ok := left.(*ast.Ident); ok && i < len(typed.Rhs) && isURLQuery(typed.Rhs[i], ctx) {
					urlQueries[ident.Name] = true
				}
			}
		}
		return true
	})
	names := func(expr ast.Expr) []string {
		if literal, ok := expr.(*ast.BasicLit); ok && literal.Kind == token.STRING {
			if value, err := strconv.Unquote(literal.Value); err == nil {
				return []string{value}
			}
		}
		if ident, ok := expr.(*ast.Ident); ok {
			return values[ident.Name]
		}
		return nil
	}
	ast.Inspect(body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if selector, ok := call.Fun.(*ast.SelectorExpr); ok && len(call.Args) > 0 {
			reader := false
			if ident, ok := selector.X.(*ast.Ident); ok && ident.Name == ctx && queryReaders[selector.Sel.Name] {
				reader = true
			}
			if (selector.Sel.Name == "Get" || selector.Sel.Name == "Has") && (isURLQuery(selector.X, ctx) || isIdentIn(selector.X, urlQueries)) {
				reader = true
			}
			if reader {
				fallback := ""
				if selector.Sel.Name == "DefaultQuery" && len(call.Args) > 1 {
					if literal, ok := call.Args[1].(*ast.BasicLit); ok && literal.Kind == token.STRING {
						fallback, _ = strconv.Unquote(literal.Value)
					}
				}
				for _, name := range names(call.Args[0]) {
					params = append(params, scannedParam{name: name, fallback: fallback})
				}
				return true
			}
		}
		// Follow helpers that are handed the gin context.
		position := -1
		for i, argument := range call.Args {
			if ident, ok := argument.(*ast.Ident); ok && ident.Name == ctx {
				position = i
			}
		}
		if position < 0 || depth >= 4 {
			return true
		}
		var callee *ast.FuncDecl
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			callee = s.funcs[fun.Name]
		case *ast.SelectorExpr:
			callee = s.resolveMethod(fn, fun)
		}
		if callee == nil || callee.Type.Params == nil {
			return true
		}
		bound := map[string][]string{}
		index := 0
		for _, field := range callee.Type.Params.List {
			for _, ident := range field.Names {
				if index < len(call.Args) {
					if list := names(call.Args[index]); len(list) > 0 {
						bound[ident.Name] = list
					}
				}
				index++
			}
		}
		if len(bound) == 0 {
			bound = nil
		}
		found, _ := s.collect(callee, seen, bound, depth+1)
		params = append(params, found...)
		return true
	})
	return params, true
}

func isIdentIn(expr ast.Expr, names map[string]bool) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && names[ident.Name]
}

// isURLQuery matches ctx.Request.URL.Query().
func isURLQuery(expr ast.Expr, ctx string) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Query" {
		return false
	}
	url, ok := selector.X.(*ast.SelectorExpr)
	if !ok || url.Sel.Name != "URL" {
		return false
	}
	request, ok := url.X.(*ast.SelectorExpr)
	if !ok || request.Sel.Name != "Request" {
		return false
	}
	ident, ok := request.X.(*ast.Ident)
	return ok && ident.Name == ctx
}

func scanStringList(expr ast.Expr) []string {
	literal, ok := expr.(*ast.CompositeLit)
	if !ok {
		return nil
	}
	out := []string{}
	for _, element := range literal.Elts {
		basic, ok := element.(*ast.BasicLit)
		if !ok || basic.Kind != token.STRING {
			return nil
		}
		value, err := strconv.Unquote(basic.Value)
		if err != nil {
			return nil
		}
		out = append(out, value)
	}
	return out
}

func mergeParams(current, more []scannedParam) []scannedParam {
	byName := map[string]scannedParam{}
	for _, param := range append(current, more...) {
		if existing, ok := byName[param.name]; ok && existing.fallback != "" {
			continue
		}
		byName[param.name] = param
	}
	out := make([]scannedParam, 0, len(byName))
	for _, param := range byName {
		out = append(out, param)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func renderRouteQueryParams(routes map[string][]scannedParam) []byte {
	names := make([]string, 0, len(routes))
	for name := range routes {
		names = append(names, name)
	}
	sort.Strings(names)
	var out bytes.Buffer
	out.WriteString("// Code generated by TestRouteQueryParamsUpToDate from internal/api; DO NOT EDIT.\n\npackage aitools\n\n")
	out.WriteString("// routeQueryParams lists the URL query parameters each route's handler\n// reads. A route that is absent could not be scanned.\n")
	out.WriteString("var routeQueryParams = map[string][]routeQueryParam{\n")
	for _, name := range names {
		fmt.Fprintf(&out, "\t%q: {", name)
		for i, param := range mergeParams(nil, routes[name]) {
			if i > 0 {
				out.WriteString(", ")
			}
			if param.fallback != "" {
				fmt.Fprintf(&out, "{Name: %q, Default: %q}", param.name, param.fallback)
			} else {
				fmt.Fprintf(&out, "{Name: %q}", param.name)
			}
		}
		out.WriteString("},\n")
	}
	out.WriteString("}\n")
	formatted, err := format.Source(out.Bytes())
	if err != nil {
		return out.Bytes()
	}
	return formatted
}
