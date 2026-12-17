package log

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNoSensitiveLogArgs statically checks all log calls under internal/ (regression protection).
//
// It forbids passing the following directly as log arguments (regardless of log level):
//   - whole request bodies / response bodies / config structs (bodyData, result, params, response, resp, EnvConfig, etc.)
//   - list-type fields / variables (names ending in List, Targets, Pubkeys, GroupIDs), such as the member public key list,
//     the group key list encrypted with member public keys, or the list of group IDs of a user
//
// When needed, print len(...) instead, or logmask.Pubkey(...) for a single public key.
func TestNoSensitiveLogArgs(t *testing.T) {
	root := filepath.Join("..", "..") // internal/
	logMethods := map[string]bool{
		"Infof": true, "Warnf": true, "Errorf": true, "Debugf": true, "Fatalf": true,
		"Info": true, "Warn": true, "Error": true, "Debug": true, "Fatal": true,
	}
	wholeBody := regexp.MustCompile(`^(bodyData|result|params|response|resp|EnvConfig|\w+Params)$`)
	listLike := regexp.MustCompile(`(?i)(list|targets|pubkeys|groupids)(\(\))?$`)

	fset := token.NewFileSet()
	var violations []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !logMethods[sel.Sel.Name] {
				return true
			}
			recv := exprString(fset, sel.X)
			if !strings.Contains(strings.ToLower(recv), "log") {
				return true
			}
			for i, arg := range call.Args {
				if i == 0 {
					continue // format string
				}
				s := exprString(fset, arg)
				if wholeBody.MatchString(s) || listLike.MatchString(s) {
					violations = append(violations, fset.Position(arg.Pos()).String()+"  "+s)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("failed to scan the source code: %v", err)
	}
	if len(violations) > 0 {
		t.Fatalf("the following log arguments may print request / response bodies or member / group lists (use len(...) or logmask.Pubkey(...) instead):\n%s",
			strings.Join(violations, "\n"))
	}
}

func exprString(fset *token.FileSet, e ast.Expr) string {
	var b strings.Builder
	_ = printer.Fprint(&b, fset, e)
	return b.String()
}
