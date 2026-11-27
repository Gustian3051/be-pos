package app

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/pos/backend/internal/config"
)

var pathParameter = regexp.MustCompile(`:(\w+)`)

// Setiap route API wajib ada di kedua spesifikasi.
func TestEveryRouteIsDocumented(t *testing.T) {
	router := NewRouter(Dependencies{Config: config.Config{LoginRateLimit: 1, LoginRateWindow: 1}})

	raw, err := os.ReadFile("../../docs/swagger.json")
	if err != nil {
		t.Fatal(err)
	}
	var swagger struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err = json.Unmarshal(raw, &swagger); err != nil {
		t.Fatal(err)
	}
	openapi, err := os.ReadFile("../../docs/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// Peta "path method" dari bagian paths openapi.yaml.
	documented := map[string]bool{}
	var current string
	inPaths := false
	for _, line := range strings.Split(strings.ReplaceAll(string(openapi), "\r\n", "\n"), "\n") {
		switch {
		case line == "paths:":
			inPaths = true
		case inPaths && line != "" && !strings.HasPrefix(line, " "):
			inPaths = false
		case inPaths && strings.HasPrefix(line, "  /"):
			current = strings.TrimSuffix(strings.TrimSpace(line), ":")
		case inPaths && strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     "):
			method, _, _ := strings.Cut(strings.TrimSpace(line), ":")
			documented[current+" "+method] = true
		}
	}

	for _, route := range router.Routes() {
		path, ok := strings.CutPrefix(route.Path, "/api/v1")
		if !ok {
			continue
		}
		path = pathParameter.ReplaceAllString(path, "{$1}")
		method := strings.ToLower(route.Method)
		if _, found := swagger.Paths[path][method]; !found {
			t.Errorf("swagger.json: %s %s belum didokumentasikan", route.Method, path)
		}
		if !documented[path+" "+method] {
			t.Errorf("openapi.yaml: %s %s belum didokumentasikan", route.Method, path)
		}
	}
}
