package relationnames

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/db"
)

const frameworkModel = "go.laravel.com/model"

type listedPackage struct {
	ImportPath string
	Dir        string
	Export     string
	GoFiles    []string
	Standard   bool
	DepOnly    bool
}

// TestR01EveryRelationNameMatchesARegisteredRelation type-checks every non-test package under go/ and reads each call
// to go.laravel.com/model whose parameter is called `relation` or `relations` (Load, LoadMissing, With, WhereHas, Attach,
// and the rest). A constant name, dotted paths included, must be a relationship that the model registers under its
// snake_case name. The framework panics at run time for any other name, which a unit test of the caller may not reach.
func TestR01EveryRelationNameMatchesARegisteredRelation(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks the whole module")
	}
	packages := listPackages(t)
	exports := map[string]string{}
	for _, p := range packages {
		if p.Export != "" {
			exports[p.ImportPath] = p.Export
		}
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		file, ok := exports[path]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return openFile(file)
	})

	var problems []string
	checked := 0
	for _, p := range packages {
		if p.Standard || p.DepOnly || !strings.HasPrefix(p.ImportPath, "app/") || len(p.GoFiles) == 0 {
			continue
		}
		files := make([]*ast.File, 0, len(p.GoFiles))
		for _, name := range p.GoFiles {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			files = append(files, f)
		}
		info := &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{},
		}
		conf := types.Config{Importer: imp, Error: func(err error) { t.Errorf("type-check %s: %v", p.ImportPath, err) }}
		_, _ = conf.Check(p.ImportPath, fset, files, info)

		for _, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				for _, problem := range relationProblems(call, info) {
					problems = append(problems, fmt.Sprintf("%s: %s", fset.Position(call.Pos()), problem))
				}
				checked++
				return true
			})
		}
	}
	if checked == 0 {
		t.Fatal("no call was inspected")
	}
	sort.Strings(problems)
	for _, problem := range problems {
		t.Error(problem)
	}
}

// TestR01TheCheckSeesAWrongRelationName proves the walker: it flags the E-20f names and accepts the registered ones.
func TestR01TheCheckSeesAWrongRelationName(t *testing.T) {
	source := `package x

import (
	"context"

	"go.laravel.com/model"
)

type Settings struct{ ID int64 }
type Key struct{ ID int64 }
type Server struct {
	ID         int64
	Settings   *Settings ` + "`model:\"has_one\"`" + `
	PrivateKey *Key      ` + "`model:\"belongs_to\"`" + `
}

func f(ctx context.Context, s *Server) {
	_ = model.LoadMissing(ctx, s, "Settings", "private_key")
	_ = model.Query[Server]().With("settings.nope", "PrivateKey").WhereHas("settings", func(q *model.Builder[Settings]) *model.Builder[Settings] { return q })
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "x.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	packages := listPackages(t)
	exports := map[string]string{}
	for _, p := range packages {
		if p.Export != "" {
			exports[p.ImportPath] = p.Export
		}
	}
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		return openFile(exports[path])
	})
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Instances:  map[*ast.Ident]types.Instance{},
	}
	if _, err := (&types.Config{Importer: imp}).Check("x", fset, []*ast.File{file}, info); err != nil {
		t.Fatal(err)
	}
	var got []string
	ast.Inspect(file, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			got = append(got, relationProblems(call, info)...)
		}
		return true
	})
	want := []string{
		`"Settings" is not a relationship of Server (it has settings, private_key)`,
		`"settings.nope": "nope" is not a relationship of Settings (it has none)`,
		`"PrivateKey" is not a relationship of Server (it has settings, private_key)`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems = %q, want %q", got, want)
	}
}

func listPackages(t *testing.T) []listedPackage {
	t.Helper()
	cmd := exec.Command("go", "list", "-export", "-deps", "-json", "app/...")
	cmd.Dir = ".."
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	var packages []listedPackage
	decoder := json.NewDecoder(bytes.NewReader(out))
	for decoder.More() {
		var p listedPackage
		if err := decoder.Decode(&p); err != nil {
			t.Fatalf("decode go list: %v", err)
		}
		packages = append(packages, p)
	}
	return packages
}

// relationProblems returns one message for each relation name of call that the model does not register.
func relationProblems(call *ast.CallExpr, info *types.Info) []string {
	callee, signature, receiver := calleeOf(call, info)
	if callee == nil || callee.Pkg() == nil || callee.Pkg().Path() != frameworkModel {
		return nil
	}
	params := signature.Params()
	var problems []string
	for i := range params.Len() {
		name := params.At(i).Name()
		if name != "relation" && name != "relations" {
			continue
		}
		model := modelOf(call, callee, receiver, info)
		if model == nil {
			if isTypeParameter(call, callee, receiver, info) {
				continue
			}
			return []string{fmt.Sprintf("%s: cannot tell which model the call reads", callee.Name())}
		}
		var args []ast.Expr
		if name == "relations" {
			if call.Ellipsis.IsValid() {
				problems = append(problems, fmt.Sprintf("%s: relation names are spread from a slice, so they are not checked", callee.Name()))
				continue
			}
			if i < len(call.Args) {
				args = call.Args[i:]
			}
		} else if i < len(call.Args) {
			args = call.Args[i : i+1]
		}
		for _, arg := range args {
			value := info.Types[arg].Value
			if value == nil || value.Kind() != constant.String {
				problems = append(problems, fmt.Sprintf("%s: a relation name that is not a constant string is not checked", callee.Name()))
				continue
			}
			if problem := checkPath(model, constant.StringVal(value)); problem != "" {
				problems = append(problems, problem)
			}
		}
	}
	return problems
}

func calleeOf(call *ast.CallExpr, info *types.Info) (*types.Func, *types.Signature, types.Type) {
	fun := call.Fun
	for {
		switch x := fun.(type) {
		case *ast.ParenExpr:
			fun = x.X
			continue
		case *ast.IndexExpr:
			fun = x.X
			continue
		case *ast.IndexListExpr:
			fun = x.X
			continue
		}
		break
	}
	switch x := fun.(type) {
	case *ast.SelectorExpr:
		if selection, ok := info.Selections[x]; ok {
			fn, ok := selection.Obj().(*types.Func)
			if !ok {
				return nil, nil, nil
			}
			signature, _ := selection.Type().(*types.Signature)
			return fn, signature, selection.Recv()
		}
		if fn, ok := info.Uses[x.Sel].(*types.Func); ok {
			signature, _ := info.Types[call.Fun].Type.(*types.Signature)
			if signature == nil {
				signature, _ = fn.Type().(*types.Signature)
			}
			return fn, signature, nil
		}
	case *ast.Ident:
		if fn, ok := info.Uses[x].(*types.Func); ok {
			signature, _ := info.Types[call.Fun].Type.(*types.Signature)
			if signature == nil {
				signature, _ = fn.Type().(*types.Signature)
			}
			return fn, signature, nil
		}
	}
	return nil, nil, nil
}

// modelOf is the model whose relationships the call names: the T of a Builder[T] receiver, or the type argument T of a
// function such as LoadMissing[T].
func modelOf(call *ast.CallExpr, callee *types.Func, receiver types.Type, info *types.Info) *types.Named {
	if receiver != nil {
		t := receiver
		if pointer, ok := t.(*types.Pointer); ok {
			t = pointer.Elem()
		}
		if named, ok := t.(*types.Named); ok && named.TypeArgs().Len() > 0 {
			return asNamed(named.TypeArgs().At(0))
		}
		return nil
	}
	fun := call.Fun
	for {
		switch x := fun.(type) {
		case *ast.IndexExpr:
			fun = x.X
			continue
		case *ast.IndexListExpr:
			fun = x.X
			continue
		}
		break
	}
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	instance, ok := info.Instances[sel.Sel]
	if !ok {
		return nil
	}
	generic, ok := callee.Type().(*types.Signature)
	if !ok {
		return nil
	}
	for i := range generic.TypeParams().Len() {
		if generic.TypeParams().At(i).Obj().Name() == "T" {
			return asNamed(instance.TypeArgs.At(i))
		}
	}
	return nil
}

func asNamed(t types.Type) *types.Named {
	if pointer, ok := t.(*types.Pointer); ok {
		t = pointer.Elem()
	}
	named, _ := t.(*types.Named)
	if named == nil {
		return nil
	}
	// A belongs_to_many element that holds a join row embeds the model it stands for.
	if structure, ok := named.Underlying().(*types.Struct); ok {
		holdsJoin := false
		var embedded *types.Named
		for i := range structure.NumFields() {
			if reflect.StructTag(structure.Tag(i)).Get("model") == "join" {
				holdsJoin = true
			} else if structure.Field(i).Embedded() {
				embedded = asNamed(structure.Field(i).Type())
			}
		}
		if holdsJoin && embedded != nil {
			return embedded
		}
	}
	return named
}

type relationInfo struct {
	name    string
	related types.Type
	morph   bool
}

// relationsOf mirrors the framework's rule: a field with a model tag whose kind is not an aggregate is a relationship
// named after the field in snake_case.
func relationsOf(model *types.Named) []relationInfo {
	structure, ok := model.Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	var relations []relationInfo
	for i := range structure.NumFields() {
		field := structure.Field(i)
		tag, ok := reflect.StructTag(structure.Tag(i)).Lookup("model")
		if !ok {
			continue
		}
		kind, _, _ := strings.Cut(tag, ",")
		if kind == "count" || strings.Contains(kind, "=") {
			continue
		}
		related := field.Type()
		for {
			switch x := related.(type) {
			case *types.Pointer:
				related = x.Elem()
				continue
			case *types.Slice:
				related = x.Elem()
				continue
			}
			break
		}
		relations = append(relations, relationInfo{name: db.ColumnName(field.Name()), related: related, morph: kind == "morph_to"})
	}
	return relations
}

// checkPath reads a dotted relationship name against model and returns a message when a part is not registered.
func checkPath(model *types.Named, path string) string {
	current := model
	parts := strings.Split(path, ".")
	for i, part := range parts {
		relations := relationsOf(current)
		index := slices.IndexFunc(relations, func(r relationInfo) bool { return r.name == part })
		if index < 0 {
			names := make([]string, len(relations))
			for j, r := range relations {
				names[j] = r.name
			}
			have := "none"
			if len(names) > 0 {
				have = strings.Join(names, ", ")
			}
			label := strconv.Quote(part)
			if len(parts) > 1 {
				label = fmt.Sprintf("%s: %s", strconv.Quote(path), label)
			}
			return fmt.Sprintf("%s is not a relationship of %s (it has %s)", label, current.Obj().Name(), have)
		}
		if i == len(parts)-1 || relations[index].morph {
			return ""
		}
		next := asNamed(relations[index].related)
		if next == nil {
			return ""
		}
		current = next
	}
	return ""
}

// isTypeParameter reports whether the call reads a model that is a type parameter of the enclosing generic function.
// Its relationship names are checked at each instantiation by the framework, not here.
func isTypeParameter(call *ast.CallExpr, callee *types.Func, receiver types.Type, info *types.Info) bool {
	if receiver != nil {
		t := receiver
		if pointer, ok := t.(*types.Pointer); ok {
			t = pointer.Elem()
		}
		named, ok := t.(*types.Named)
		if !ok || named.TypeArgs().Len() == 0 {
			return false
		}
		_, ok = named.TypeArgs().At(0).(*types.TypeParam)
		return ok
	}
	return false
}
