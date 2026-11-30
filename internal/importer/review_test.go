package importer_test

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/pos/backend/internal/importer"
)

// Aturan susunan satuan yang ditolak saat menyimpan harus sudah ketahuan saat
// memeriksa, dengan nomor baris.
func TestPlanReportsGraphRulesAtCheckTime(t *testing.T) {
	many := [][]any{r("A", "a", "k", "u0")}
	for i := 1; i <= 20; i++ {
		many = append(many, r("A", "", "", fmt.Sprintf("u%d", i), "isi", 2, "dari satuan", fmt.Sprintf("u%d", i-1)))
	}
	for name, rows := range map[string][][]any{
		"curah jumlah berisi pecahan": {r("A", "a", "k", "butir", "curah", "ya"), r("A", "", "", "tray", "isi", 2.5, "dari satuan", "butir")},
		"desimal berlebih":            {r("A", "a", "k", "kg", "curah", "ya"), r("A", "", "", "sdt", "isi", 0.0125, "dari satuan", "kg")},
		"lebih dari 20 satuan":        many,
		"faktor meluap":               {r("A", "a", "k", "pcs"), r("A", "", "", "b", "isi", 1000000, "dari satuan", "pcs"), r("A", "", "", "c", "isi", 1000000, "dari satuan", "b"), r("A", "", "", "d", "isi", 1000000, "dari satuan", "c")},
		"kelipatan pecahan jumlah":    {r("A", "a", "k", "butir", "curah", "ya", "kelipatan", 0.5)},
	} {
		if p := build(t, empty(), rows...); len(p.Errors) == 0 || p.Errors[0].Row < 2 {
			t.Errorf("%s: %+v", name, p.Errors)
		}
	}
	have := importer.Existing{Units: []importer.Unit{{ID: [16]byte{1}, Name: "Pieces", Symbol: "pcs", Dimension: "COUNT", Active: true}}}
	p := build(t, have, r("A", "a", "k", "pcs"), r("A", "", "", "Pieces", "isi", 2, "dari satuan", "pcs"))
	if !has(p.Errors, 3, "satuan", "dua kali") {
		t.Errorf("satuan sama lewat nama dan simbol: %+v", p.Errors)
	}
}

func TestPlanRestrictedWords(t *testing.T) {
	for _, name := range []string{"Rokok16", "ROKOK_SURYA", "Tembakau5gr", "kretek12", "SuryaKretek", "Rokokku", "Vape Pod", "vape2"} {
		if p := build(t, empty(), r("A", name, "k", "pcs")); !has(p.Errors, 2, "nama", "manual") {
			t.Errorf("%s lolos: %+v", name, p.Errors)
		}
	}
	if p := build(t, empty(), r("ROKOK-1", "Surya 12", "k", "pcs")); !has(p.Errors, 2, "sku", "manual") {
		t.Errorf("sku: %+v", p.Errors)
	}
	if p := build(t, empty(), r("A", "a", "k", "pcs", "merek", "Djarum Kretek")); !has(p.Errors, 2, "merek", "manual") {
		t.Errorf("merek: %+v", p.Errors)
	}
	if p := build(t, empty(), r("A", "Evaporator Mini", "k", "pcs")); len(p.Errors) != 0 {
		t.Errorf("salah tolak: %+v", p.Errors)
	}
}

func TestPlanScientificNotation(t *testing.T) {
	for _, code := range []string{"8,99887E+12", "8.99887E+12", "1.23e5"} {
		if p := build(t, empty(), r("A", "a", "k", "pcs", "barcode", code)); !has(p.Errors, 2, "barcode", "ilmiah") {
			t.Errorf("barcode %s: %+v", code, p.Errors)
		}
		if p := build(t, empty(), r(code, "a", "k", "pcs")); !has(p.Errors, 2, "sku", "ilmiah") {
			t.Errorf("sku %s: %+v", code, p.Errors)
		}
	}
	if p := build(t, empty(), r("12E5-A", "a", "k", "pcs", "barcode", "E123")); len(p.Errors) != 0 {
		t.Errorf("salah tolak: %+v", p.Errors)
	}
	// Sel angka besar ditulis Excel dalam notasi ilmiah.
	p := build(t, empty(), r("A", "a", "k", "pcs", "barcode", 8.998866e+12))
	if len(p.Errors) != 0 || p.Products[0].Units[0].Barcodes[0] != "8998866000000" {
		t.Errorf("angka ilmiah: %+v %+v", p.Errors, p.Products)
	}
}

// styled menulis satu nilai angka dengan format tampilan tertentu.
func styled(t *testing.T, column string, value any, format int) []byte {
	t.Helper()
	f, err := excelize.OpenReader(bytes.NewReader(sheet(t, r("A", "a", "k", "pcs", "total modal", 1))))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	style, err := f.NewStyle(&excelize.Style{NumFmt: format})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.SetCellValue("Barang", column+"2", value); err != nil {
		t.Fatal(err)
	}
	if err := f.SetCellStyle("Barang", column+"2", column+"2", style); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := f.Write(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestReadDatePercentAndErrorCells(t *testing.T) {
	errorsOf := func(file []byte) []importer.Issue {
		rows, err := importer.Read(file)
		if err != nil {
			t.Fatal(err)
		}
		return importer.Build(rows, empty()).Errors
	}
	for name, format := range map[string]int{"tanggal": 14, "tanggal-bulan": 16, "persen": 9} {
		if got := errorsOf(styled(t, "J", 46024, format)); !has(got, 2, "stok awal", "format") {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// Format angka biasa dan ribuan tetap diterima.
	for _, format := range []int{1, 3, 4, 49} {
		if _, err := importer.Read(styled(t, "J", 5, format)); err != nil {
			t.Errorf("format %d: %v", format, err)
		}
	}
	for _, value := range []string{"#N/A", "#REF!", "#VALUE!", "#DIV/0!", "#NAME?"} {
		if got := errorsOf(sheet(t, r("A", value, "k", "pcs"))); !has(got, 2, "nama", "galat") {
			t.Errorf("%s: %+v", value, got)
		}
	}
	if _, err := importer.Read(sheet(t, r("#1", "a", "k", "pcs"))); err != nil {
		t.Errorf("teks berawalan pagar: %v", err)
	}
}

// Celah yang lolos dari uji mutasi.
func TestPlanEdges(t *testing.T) {
	numeric := build(t, empty(), r("", "a", "k", "pcs", "sku", 123))
	if len(numeric.Errors) != 0 || numeric.Products[0].SKU != "123" || !has(numeric.Warnings, 2, "sku", "angka") {
		t.Errorf("sku angka: %+v %+v", numeric.Errors, numeric.Warnings)
	}
	for name, c := range map[string]struct {
		column string
		row    []any
	}{
		"harga pecahan angka": {"harga jual", r("A", "a", "k", "pcs", "harga jual", 14000.5)},
		"tujuh desimal":       {"stok awal", r("A", "a", "k", "kg", "curah", "ya", "stok awal", 1.1234567, "total modal", 1)},
		"kelipatan kemasan":   {"kelipatan", r("A", "a", "k", "pcs", "kelipatan", 2)},
		"karakter kontrol":    {"nama", r("A", "a\nb", "k", "pcs")},
		"sku terlalu panjang": {"sku", r(string(bytes.Repeat([]byte("s"), 65)), "a", "k", "pcs")},
	} {
		if p := build(t, empty(), c.row); len(p.Errors) == 0 || p.Errors[0].Column != c.column {
			t.Errorf("%s: %+v", name, p.Errors)
		}
	}
	if p := build(t, empty(), r("A", "a", "k", "ml", "curah", "ya")); p.NewUnits[0].Dimension != "VOLUME" {
		t.Errorf("volume: %+v", p.NewUnits)
	}
	if p := build(t, empty(), r("  A  ", "a", "k", "pcs")); p.Products[0].SKU != "A" {
		t.Errorf("spasi: %q", p.Products[0].SKU)
	}
	for name, file := range map[string][]byte{
		"kolom ganda":      book(t, []any{"sku", "satuan", "SKU"}),
		"tanpa sku":        book(t, []any{"nama", "satuan"}),
		"data tanpa judul": book(t, []any{"sku", "satuan"}, []any{"A", "pcs", "nyasar"}),
	} {
		if _, err := importer.Read(file); err == nil {
			t.Errorf("%s diterima", name)
		}
	}
}
