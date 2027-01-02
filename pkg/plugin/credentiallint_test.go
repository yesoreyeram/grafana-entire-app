package plugin

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The lint rules of AUTH-BIND-12, which keep one door for every credential.
// Packages and files are relative to pkg/.
var (
	// secureDataPackages may read the decrypted secrets Grafana sends.
	secureDataPackages = []string{"models"}
	// credentialUsers may take a credential's value, to send it.
	credentialUsers = []string{"models", "plugin", "sqlconn"}
	// redactionFiles may list the secrets, to find them in text.
	redactionFiles = []string{"plugin/redact.go"}
	// secretFieldReaders may get a secret connection field: vars.secret to send
	// it, after checking its placement (AUTH-FR-11), the others to ask if it is set.
	secretFieldReaders = []string{"plugin.secret", "plugin.hasField", "plugin.ignoredSecretFields", "plugin.checkFieldValues"}
	// authorizationWriters may set an Authorization header: requests to an
	// upstream in setHeader, requests to Grafana with the plugin's own token.
	authorizationWriters = []string{"plugin.setHeader", "plugin.fetch", "registry.do"}
)

// credentialLint lists what a source file does that the rules don't allow.
func credentialLint(path string, src any) ([]string, error) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, path, src, 0)
	if err != nil {
		return nil, err
	}
	pkg := filepath.ToSlash(filepath.Dir(path))
	var found []string
	for _, decl := range file.Decls {
		function := ""
		if fn, ok := decl.(*ast.FuncDecl); ok {
			function = pkg + "." + fn.Name.Name
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if problem := credentialProblem(n, pkg, path, function); problem != "" {
				found = append(found, fmt.Sprintf("%s: %s", files.Position(n.Pos()), problem))
			}
			return true
		})
	}
	return found, nil
}

func credentialProblem(n ast.Node, pkg, path, function string) string {
	if sel, ok := n.(*ast.SelectorExpr); ok {
		switch {
		case sel.Sel.Name == "DecryptedSecureJSONData" && !slices.Contains(secureDataPackages, pkg):
			return "reads DecryptedSecureJSONData: use the credentials of models.PluginSettings"
		case sel.Sel.Name == "RedactionValues" && !slices.Contains(redactionFiles, filepath.ToSlash(path)):
			return "lists the secrets outside the redaction code"
		case sel.Sel.Name == "SecretField" && !slices.Contains(secretFieldReaders, function):
			return "reads a secret connection field: use vars.secret, which checks where the value goes"
		case sel.Sel.Name == "Use" && !slices.Contains(credentialUsers, pkg):
			return "uses a credential outside the packages that send them"
		}
	}
	if setsAuthorization(n) && !slices.Contains(authorizationWriters, function) {
		return "sets an Authorization header: use requestCredentials.setHeader"
	}
	return ""
}

// setsAuthorization recognises h.Set("Authorization", …), h.Add, SetBasicAuth
// and h["Authorization"].
func setsAuthorization(n ast.Node) bool {
	if index, ok := n.(*ast.IndexExpr); ok {
		return isAuthorizationName(index.Index)
	}
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch sel.Sel.Name {
	case "SetBasicAuth":
		return true
	case "Set", "Add":
		return len(call.Args) > 0 && isAuthorizationName(call.Args[0])
	default:
		return false
	}
}

func isAuthorizationName(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	name, err := strconv.Unquote(lit.Value)
	return err == nil && strings.EqualFold(name, "Authorization")
}

func TestCredentialsHaveOneDoor(t *testing.T) {
	scanned := 0
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		problems, err := credentialLint(strings.TrimPrefix(filepath.ToSlash(path), "../"), src)
		for _, problem := range problems {
			t.Error(problem)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 50 {
		t.Errorf("only %d files were checked", scanned)
	}
}

// The rules find what they forbid.
func TestCredentialLintFindsPlantedViolations(t *testing.T) {
	tests := map[string]struct {
		path, body, want string
	}{
		"raw secrets":                   {"plugin/x.go", `_ = s.DecryptedSecureJSONData["token"]`, "DecryptedSecureJSONData"},
		"raw secrets in the one place":  {"models/x.go", `_ = s.DecryptedSecureJSONData["token"]`, ""},
		"a credential used elsewhere":   {"app/x.go", `_, _ = s.Token.Use(nil, "")`, "uses a credential"},
		"a credential used to send it":  {"sqlconn/x.go", `_, _ = s.Token.Use(nil, "")`, ""},
		"listing the secrets":           {"plugin/x.go", `_ = s.RedactionValues()`, "redaction code"},
		"a secret field read directly":  {"plugin/x.go", `_ = s.SecretField("k")`, "vars.secret"},
		"Authorization set directly":    {"plugin/x.go", `req.Header.Set("authorization", "x")`, "setHeader"},
		"Authorization added":           {"plugin/x.go", `req.Header.Add("Authorization", "x")`, "setHeader"},
		"Authorization set by index":    {"plugin/x.go", `req.Header["Authorization"] = nil`, "setHeader"},
		"Basic auth set by the library": {"plugin/x.go", `req.SetBasicAuth("u", "p")`, "setHeader"},
		"another header":                {"plugin/x.go", `req.Header.Set("Accept", "x")`, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := credentialLint(tt.path, "package x\nfunc f() { "+tt.body+" }")
			if err != nil {
				t.Fatal(err)
			}
			if tt.want == "" {
				if len(got) != 0 {
					t.Errorf("found %q, want nothing", got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0], tt.want) {
				t.Errorf("found %q, want one problem about %q", got, tt.want)
			}
		})
	}
}
