package specseed

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var failureAssertion = regexp.MustCompile(`A-SC[0-9]{3}-[0-9]{3}`)

// checkDriverAssertions inventories literal failure formats, not execution.
// Synthetic report fields and comments are not failure declarations.
func checkDriverAssertions(root string, contracts []ScenarioContract) error {
	known := map[string]bool{}
	for _, contract := range contracts {
		for _, id := range contract.Assertions {
			known[id] = true
		}
	}
	dir := filepath.Join(root, "tests")
	var failures []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == dir && errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("driver assertion inventory: symbolic link %s", rel)
		}
		if entry.IsDir() || filepath.Ext(path) != ".go" {
			return nil
		}
		positions := token.NewFileSet()
		file, err := parser.ParseFile(positions, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("driver assertion inventory: %s: %w", rel, err)
		}
		packages := map[string]string{}
		dotFactories := map[string]bool{}
		dotTesting := false
		for _, spec := range file.Imports {
			pkg, _ := strconv.Unquote(spec.Path.Value)
			name := filepath.Base(pkg)
			if spec.Name != nil {
				name = spec.Name.Name
			}
			packages[name] = pkg
			if name == "." {
				switch pkg {
				case "fmt":
					dotFactories["Errorf"] = true
				case "errors":
					dotFactories["New"] = true
				case "testing":
					dotTesting = true
				}
			}
		}
		testers := map[string]bool{}
		ast.Inspect(file, func(node ast.Node) bool {
			typ, ok := node.(*ast.FuncType)
			if !ok || typ.Params == nil {
				return true
			}
			for _, param := range typ.Params.List {
				var expression ast.Expr = param.Type
				if pointer, ok := expression.(*ast.StarExpr); ok {
					expression = pointer.X
				}
				typeName := ""
				if selector, ok := expression.(*ast.SelectorExpr); ok {
					if pkg, ok := selector.X.(*ast.Ident); ok && packages[pkg.Name] == "testing" {
						typeName = selector.Sel.Name
					}
				} else if name, ok := expression.(*ast.Ident); ok && dotTesting {
					typeName = name.Name
				}
				switch typeName {
				case "T", "B", "F", "TB":
					for _, name := range param.Names {
						testers[name.Name] = true
					}
				}
			}
			return true
		})
		seen := map[string]bool{}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			factory := false
			switch function := call.Fun.(type) {
			case *ast.Ident:
				factory = dotFactories[function.Name]
			case *ast.SelectorExpr:
				receiver, ok := function.X.(*ast.Ident)
				if !ok {
					return true
				}
				factory = packages[receiver.Name] == "fmt" && function.Sel.Name == "Errorf" || packages[receiver.Name] == "errors" && function.Sel.Name == "New"
				if testers[receiver.Name] {
					switch function.Sel.Name {
					case "Error", "Errorf", "Fatal", "Fatalf":
						factory = true
					}
				}
			}
			if !factory {
				return true
			}
			literal, ok := call.Args[0].(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			format, err := strconv.Unquote(literal.Value)
			if err != nil {
				return true
			} // ParseFile rejects malformed literals.
			for _, id := range failureAssertion.FindAllString(format, -1) {
				if !known[id] && !seen[id] {
					seen[id] = true
					failures = append(failures, fmt.Sprintf("%s:%d declares unindexed assertion %s", rel, positions.Position(literal.Pos()).Line, id))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		return err
	}
	if len(failures) > 0 {
		return fmt.Errorf("driver assertion inventory: %s", strings.Join(failures, "; "))
	}
	return nil
}
