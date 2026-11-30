package app_test

import (
	"encoding/json"
	"os"
	"testing"
)

// Uang dan kuantitas dikirim sebagai string; dokumentasi harus sama karena
// frontend membuat tipenya dari berkas ini.
func TestSwaggerDocumentsDecimalsAsStrings(t *testing.T) {
	data, err := os.ReadFile("../../docs/swagger/swagger.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Definitions map[string]struct {
			Properties map[string]struct {
				Type string `json:"type"`
				Ref  string `json:"$ref"`
			} `json:"properties"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	for definition, fields := range map[string][]string{
		"sales.QuoteItem":     {"quantity", "factor", "base_qty", "unit_price_rp", "line_total_rp"},
		"catalog.ProductUnit": {"factor", "quantity_step", "selling_price_rp"},
		"cashier.View":        {"opening_cash_rp", "expected_cash_rp", "variance_rp"},
		"payments.Input":      {"amount_rp", "tendered_rp"},
	} {
		for _, field := range fields {
			property := spec.Definitions[definition].Properties[field]
			if property.Type != "string" {
				t.Errorf("%s.%s didokumentasikan sebagai %q %s", definition, field, property.Type, property.Ref)
			}
		}
	}
}
