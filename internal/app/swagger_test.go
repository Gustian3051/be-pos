package app_test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/pos/backend/internal/testkit"
)

var ginParam = regexp.MustCompile(`:(\w+)`)

func TestSwaggerCoversRoutes(t *testing.T) {
	data, err := os.ReadFile("../../docs/swagger/swagger.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	documented := 0
	routes := map[string]bool{}
	for _, route := range testkit.NewApp(t).Router.Routes() {
		if strings.HasPrefix(route.Path, "/swagger") {
			continue
		}
		path := ginParam.ReplaceAllString(route.Path, "{$1}")
		method := strings.ToLower(route.Method)
		routes[method+" "+path] = true
		if spec.Paths[path][method] == nil {
			t.Errorf("belum ada di Swagger: %s %s", route.Method, path)
		}
	}
	for path, operations := range spec.Paths {
		for method := range operations {
			documented++
			if !routes[method+" "+path] {
				t.Errorf("ada di Swagger tetapi tidak di router: %s %s", method, path)
			}
		}
	}
	if documented == 0 {
		t.Fatal("swagger kosong")
	}
}

func TestSwaggerUIOnlyOutsideProduction(t *testing.T) {
	a := testkit.NewApp(t)
	if r := a.Anonymous().Do("GET", "/swagger/index.html", nil); r.Status != 200 {
		t.Fatalf("dev: %d", r.Status)
	}
	if r := testkit.NewApp(t, testkit.Production).Anonymous().Do("GET", "/swagger/index.html", nil); r.Status != 404 {
		t.Fatalf("production: %d", r.Status)
	}
}
