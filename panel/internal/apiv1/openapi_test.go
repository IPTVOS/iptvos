package apiv1

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// patterns records the routes Register mounts.
type patterns []string

func (p *patterns) HandleFunc(pattern string, _ func(http.ResponseWriter, *http.Request)) {
	*p = append(*p, pattern)
}

type noLines struct{}

func (noLines) Create(http.ResponseWriter, *http.Request)      {}
func (noLines) Update(http.ResponseWriter, *http.Request)      {}
func (noLines) Extend(http.ResponseWriter, *http.Request)      {}
func (noLines) Delete(http.ResponseWriter, *http.Request)      {}
func (noLines) Access(http.ResponseWriter, *http.Request)      {}
func (noLines) Package(http.ResponseWriter, *http.Request)     {}
func (noLines) Addons(http.ResponseWriter, *http.Request)      {}
func (noLines) AddAddons(http.ResponseWriter, *http.Request)   {}
func (noLines) RemoveAddon(http.ResponseWriter, *http.Request) {}
func (noLines) Connections(http.ResponseWriter, *http.Request) {}
func (noLines) Kick(http.ResponseWriter, *http.Request)        {}
func (noLines) FreeUsername(context.Context) (string, error)   { return "", nil }
func (noLines) Password() string                               { return "" }

type noFronts struct{}

func (noFronts) ExternalShops(context.Context, *adminauth.Principal) ([]store.Storefront, error) {
	return nil, nil
}
func (noFronts) SetExternalShop(context.Context, *adminauth.Principal, int64, *bool, store.SFExternal) (*store.Storefront, string, error) {
	return nil, "", nil
}

// TestOpenAPI: openapi.json describes exactly the routes v1 mounts, lists
// every stable error code, and names only those codes.
func TestOpenAPI(t *testing.T) {
	var doc struct {
		OpenAPI string                                `json:"openapi"`
		Paths   map[string]map[string]json.RawMessage `json:"paths"`
		Comps   struct {
			Schemas struct {
				ErrorCode struct {
					Enum []string `json:"enum"`
				} `json:"ErrorCode"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(openapiJSON, &doc); err != nil {
		t.Fatalf("openapi.json: %v", err)
	}
	if doc.OpenAPI != "3.1.0" {
		t.Fatalf("openapi = %q", doc.OpenAPI)
	}
	a := New(nil, nil, nil, nil, "")
	a.SetLines(noLines{})
	a.SetStorefronts(noFronts{})
	var mounted patterns
	a.Register(&mounted)
	var documented []string
	for path, ops := range doc.Paths {
		for method, raw := range ops {
			if method == "parameters" {
				continue
			}
			documented = append(documented, strings.ToUpper(method)+" /api/v1"+path)
			var op struct {
				Errors []string `json:"x-errors"`
				Scope  *string  `json:"x-scope"`
			}
			if err := json.Unmarshal(raw, &op); err != nil || op.Scope == nil {
				t.Errorf("%s %s: no x-scope (%v)", method, path, err)
			}
			for _, c := range op.Errors {
				if !slices.Contains(doc.Comps.Schemas.ErrorCode.Enum, c) {
					t.Errorf("%s %s: x-errors names %q, not an ErrorCode", method, path, c)
				}
			}
		}
	}
	slices.Sort(mounted)
	slices.Sort(documented)
	if !slices.Equal(mounted, documented) {
		t.Errorf("routes and openapi.json differ:\nmounted    %v\ndocumented %v", mounted, documented)
	}
	codes := v1CodeConstants(t)
	enum := slices.Clone(doc.Comps.Schemas.ErrorCode.Enum)
	slices.Sort(codes)
	slices.Sort(enum)
	if !slices.Equal(codes, enum) {
		t.Errorf("ErrorCode enum %v, want the codes of httpx/v1codes.go %v", enum, codes)
	}
}

// v1CodeConstants: the values of the Code… constants in httpx/v1codes.go.
func v1CodeConstants(t *testing.T) []string {
	f, err := parser.ParseFile(token.NewFileSet(), "../httpx/v1codes.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		if v, ok := n.(*ast.ValueSpec); ok && len(v.Names) == 1 && strings.HasPrefix(v.Names[0].Name, "Code") && len(v.Values) == 1 {
			if lit, ok := v.Values[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, _ := strconv.Unquote(lit.Value)
				out = append(out, s)
			}
		}
		return true
	})
	if len(out) < 10 {
		t.Fatalf("found only %d codes in v1codes.go", len(out))
	}
	return out
}
