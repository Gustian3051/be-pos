package importer_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"

	"github.com/pos/backend/internal/importer"
)

var header = []any{"sku", "nama", "kategori", "merek", "satuan", "isi", "dari satuan", "harga jual", "barcode", "stok awal", "total modal", "stok minimum", "curah", "kelipatan"}

// sheet membuat berkas dengan judul standar; nil = sel kosong.
func sheet(t testing.TB, rows ...[]any) []byte {
	return book(t, header, rows...)
}

func book(t testing.TB, head []any, rows ...[]any) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	if err := f.SetSheetName("Sheet1", "Barang"); err != nil {
		t.Fatal(err)
	}
	for i, row := range append([][]any{head}, rows...) {
		if err := f.SetSheetRow("Barang", fmt.Sprintf("A%d", i+1), &row); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := f.Write(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// r: sku, nama, kategori, satuan lalu pasangan kolom=nilai.
func r(sku, name, category, unit string, extra ...any) []any {
	row := make([]any, len(header))
	for i, v := range []string{sku, name, category, "", unit} {
		if v != "" {
			row[i] = v
		}
	}
	for i := 0; i+1 < len(extra); i += 2 {
		for c, h := range header {
			if h == extra[i] {
				row[c] = extra[i+1]
			}
		}
	}
	return row
}

func empty() importer.Existing { return importer.Existing{} }

func build(t *testing.T, have importer.Existing, rows ...[]any) importer.Plan {
	t.Helper()
	read, err := importer.Read(sheet(t, rows...))
	if err != nil {
		t.Fatal(err)
	}
	return importer.Build(read, have)
}

func has(issues []importer.Issue, row int, column, fragment string) bool {
	for _, i := range issues {
		if i.Row == row && i.Column == column && strings.Contains(i.Message, fragment) {
			return true
		}
	}
	return false
}

func coffee() [][]any {
	return [][]any{
		r("KOPI-A", "Kopi Sachet A", "Minuman", "sachet", "harga jual", 2000, "barcode", "089900001;089900002", "stok awal", 20, "total modal", 30000, "stok minimum", 50),
		r("MIE-1", "Mi Instan", "Makanan", "pcs", "harga jual", "3.500"),
		r("KOPI-A", "", "", "renceng", "isi", 10, "dari satuan", "sachet", "harga jual", 18000, "stok awal", 10, "total modal", "150.000"),
		r("KOPI-A", "", "", "dus", "isi", 10, "dari satuan", "renceng", "harga jual", 165000, "stok awal", 4, "total modal", 600000),
	}
}

func TestPlanPackagedAndBulk(t *testing.T) {
	rows := append(coffee(),
		r("BERAS-1", "Beras Curah", "Sembako", "kg", "harga jual", 14000, "curah", "ya"),
		r("BERAS-1", "", "", "karung", "isi", 25, "dari satuan", "kg", "harga jual", 340000, "stok awal", "2,5", "total modal", 800000),
	)
	p := build(t, empty(), rows...)
	if len(p.Errors) != 0 || len(p.Products) != 3 {
		t.Fatalf("galat: %+v", p.Errors)
	}
	k := p.Products[0]
	if k.SKU != "KOPI-A" || k.Pool || len(k.Units) != 3 || k.Units[2].Factor.String() != "100" || k.Units[2].ChildCount != 10 ||
		k.Units[2].Child != 1 || len(k.Units[0].Barcodes) != 2 || k.Units[0].Barcodes[0] != "089900001" || k.Minimum.String() != "50" ||
		k.Units[1].Cost == nil || *k.Units[1].Cost != 150000 || k.Units[0].Step.String() != "1" {
		t.Fatalf("kopi: %+v", k)
	}
	b := p.Products[2]
	if !b.Pool || b.Units[1].Factor.String() != "25" || b.Units[0].Step.String() != "0.001" || b.Units[1].Step.String() != "0.001" ||
		b.Units[1].Stock.String() != "2.5" || b.Units[1].ChildCount != 0 {
		t.Fatalf("beras: %+v", b)
	}
	dims := map[string]string{}
	for _, u := range p.NewUnits {
		dims[u.Name] = u.Dimension
	}
	if dims["kg"] != "MASS" || dims["karung"] != "MASS" || dims["dus"] != "COUNT" || len(dims) != 6 {
		t.Fatalf("satuan baru: %v", dims)
	}
	if strings.Join(p.NewCategories, ",") != "Minuman,Makanan,Sembako" || p.StockRows != 4 || p.StockValue != 1580000 {
		t.Fatalf("ringkasan: %v %d %d", p.NewCategories, p.StockRows, p.StockValue)
	}
}

// Angka di sel angka dibaca apa adanya; titik ribuan hanya untuk sel teks.
func TestPlanNumbersAndBarcodeCells(t *testing.T) {
	p := build(t, empty(),
		r("A", "Gula", "Sembako", "kg", "curah", "ya", "stok awal", 1.125, "total modal", 14000.0, "harga jual", "14.000"),
		r("B", "Teh", "Sembako", "gr", "curah", "ya", "stok awal", "1.125", "total modal", "0"),
		r("C", "Roti", "Sembako", "pcs", "barcode", 8998866),
		r("00123", "Susu", "Sembako", "pcs", "barcode", "000777"),
	)
	if len(p.Errors) != 0 || p.Products[0].Units[0].Stock.String() != "1.125" || p.Products[1].Units[0].Stock.String() != "1125" ||
		*p.Products[0].Units[0].Price != 14000 || p.Products[2].Units[0].Barcodes[0] != "8998866" ||
		p.Products[3].SKU != "00123" || p.Products[3].Units[0].Barcodes[0] != "000777" || !has(p.Warnings, 4, "barcode", "angka") {
		t.Fatalf("%+v %+v", p.Errors, p.Warnings)
	}
	bad := build(t, empty(), r("D", "Kecap", "Sembako", "pcs", "barcode", 1234567890123456))
	if !has(bad.Errors, 2, "barcode", "15 digit") {
		t.Fatalf("16 digit: %+v", bad.Errors)
	}
}

func TestPlanRowErrors(t *testing.T) {
	cases := map[string]struct {
		row, column, fragment string
		rows                  [][]any
	}{
		"baris pertama berisi isi": {"2", "isi", "terkecil", [][]any{r("A", "a", "k", "pcs", "isi", 2)}},
		"dari tidak dikenal":       {"3", "dari satuan", "tidak ada", [][]any{r("A", "a", "k", "pcs"), r("A", "", "", "dus", "isi", 2, "dari satuan", "pak")}},
		"berputar":                 {"3", "dari satuan", "berputar", [][]any{r("A", "a", "k", "pcs"), r("A", "", "", "dus", "isi", 2, "dari satuan", "pak"), r("A", "", "", "pak", "isi", 2, "dari satuan", "dus")}},
		"isi pecahan kemasan":      {"3", "isi", "bulat", [][]any{r("A", "a", "k", "pcs"), r("A", "", "", "dus", "isi", 2.5, "dari satuan", "pcs")}},
		"satuan dua kali":          {"3", "satuan", "dua kali", [][]any{r("A", "a", "k", "pcs"), r("A", "", "", "PCS", "isi", 2, "dari satuan", "pcs")}},
		"nama beda":                {"3", "nama", "sama", [][]any{r("A", "a", "k", "pcs"), r("A", "lain", "", "dus", "isi", 2, "dari satuan", "pcs")}},
		"tanpa nama":               {"2", "nama", "wajib", [][]any{r("A", "", "k", "pcs")}},
		"tanpa sku":                {"2", "sku", "wajib", [][]any{r("", "a", "k", "pcs")}},
		"stok tanpa modal":         {"2", "total modal", "wajib", [][]any{r("A", "a", "k", "pcs", "stok awal", 2)}},
		"modal tanpa stok":         {"2", "total modal", "stok awal", [][]any{r("A", "a", "k", "pcs", "total modal", 2)}},
		"stok pecahan kemasan":     {"2", "stok awal", "kelipatan", [][]any{r("A", "a", "k", "pcs", "stok awal", 1.5, "total modal", 1)}},
		"harga nol":                {"2", "harga jual", "lebih dari 0", [][]any{r("A", "a", "k", "pcs", "harga jual", 0)}},
		"harga bukan angka":        {"2", "harga jual", "rupiah", [][]any{r("A", "a", "k", "pcs", "harga jual", "dua ribu")}},
		"curah salah":              {"2", "curah", "ya", [][]any{r("A", "a", "k", "pcs", "curah", "mungkin")}},
		"kata terlarang nama":      {"2", "nama", "manual", [][]any{r("A", "Rokok Filter", "k", "pcs")}},
		"kata terlarang kategori":  {"2", "kategori", "manual", [][]any{r("A", "a", "Tembakau", "pcs")}},
		"satuan terlalu panjang":   {"2", "satuan", "16", [][]any{r("A", "a", "k", "satuanyangpanjangsekali")}},
		"barcode kembar":           {"3", "barcode", "dua kali", [][]any{r("A", "a", "k", "pcs", "barcode", "111"), r("B", "b", "k", "pcs", "barcode", "111")}},
		"satuan baru dua dimensi":  {"3", "satuan", "dua jenis", [][]any{r("A", "a", "k", "kg", "curah", "ya"), r("A", "", "", "karung", "isi", 25, "dari satuan", "kg"), r("B", "b", "k", "karung")}},
	}
	for name, c := range cases {
		p := build(t, empty(), c.rows...)
		if !has(p.Errors, atoi(c.row), c.column, c.fragment) {
			t.Errorf("%s: %+v", name, p.Errors)
		}
	}
}

func atoi(s string) (n int) {
	fmt.Sscan(s, &n)
	return n
}

func TestPlanAgainstExistingData(t *testing.T) {
	pcs, kilo, gram1, gram2 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	have := importer.Existing{
		SKUs:     map[string]bool{"lama-1": true},
		Barcodes: map[string]bool{"555": true},
		Units: []importer.Unit{
			{ID: pcs, Name: "Pieces", Symbol: "pcs", Dimension: "COUNT", Active: true},
			{ID: kilo, Name: "Kilogram", Symbol: "kg", Dimension: "MASS", Active: true},
			{ID: gram1, Name: "Gram", Symbol: "g1", Dimension: "MASS", Active: true},
			{ID: gram2, Name: "Gram", Symbol: "g2", Dimension: "MASS", Active: true},
			{ID: uuid.New(), Name: "Pak", Symbol: "pak", Dimension: "COUNT", Active: false},
		},
		Categories: map[string]importer.Master{
			"sembako": {ID: uuid.New(), Active: true, Class: "GENERAL"},
			"isap":    {ID: uuid.New(), Active: true, Class: "TOBACCO"},
			"usang":   {ID: uuid.New(), Active: false, Class: "GENERAL"},
		},
		Brands: map[string]importer.Master{"tua": {ID: uuid.New(), Active: false}},
	}
	p := build(t, have, r("BARU", "b", "SEMBAKO", "Pieces"))
	if len(p.Errors) != 0 || len(p.NewUnits) != 0 || len(p.NewCategories) != 0 || p.Products[0].Units[0].UnitID != pcs {
		t.Fatalf("pakai yang ada: %+v %+v %+v", p.Errors, p.NewUnits, p.NewCategories)
	}
	for name, c := range map[string]struct {
		column, fragment string
		row              []any
	}{
		"sku ada":           {"sku", "sudah ada", r("LAMA-1", "a", "sembako", "pcs")},
		"barcode ada":       {"barcode", "sudah dipakai", r("A", "a", "sembako", "pcs", "barcode", "555")},
		"kategori terbatas": {"kategori", "manual", r("A", "a", "Isap", "pcs")},
		"kategori nonaktif": {"kategori", "nonaktif", r("A", "a", "usang", "pcs")},
		"merek nonaktif":    {"merek", "nonaktif", r("A", "a", "sembako", "pcs", "merek", "Tua")},
		"satuan nonaktif":   {"satuan", "nonaktif", r("A", "a", "sembako", "pak")},
		"nama satuan ganda": {"satuan", "lebih dari satu", r("A", "a", "sembako", "gram", "curah", "ya")},
	} {
		if p := build(t, have, c.row); !has(p.Errors, 2, c.column, c.fragment) {
			t.Errorf("%s: %+v", name, p.Errors)
		}
	}
	mixed := build(t, have, r("A", "a", "sembako", "kg", "curah", "ya"), r("A", "", "", "pcs", "isi", 2, "dari satuan", "kg"))
	if !has(mixed.Errors, 3, "satuan", "jenis") {
		t.Errorf("dimensi lama beda: %+v", mixed.Errors)
	}
	cheap := build(t, have, r("A", "a", "sembako", "pcs", "harga jual", 100, "stok awal", 2, "total modal", 1000))
	if len(cheap.Errors) != 0 || !has(cheap.Warnings, 2, "harga jual", "di bawah modal") {
		t.Errorf("di bawah modal: %+v %+v", cheap.Errors, cheap.Warnings)
	}
}

func TestReadRejections(t *testing.T) {
	if _, err := importer.Read([]byte("bukan excel")); err == nil {
		t.Error("bukan xlsx diterima")
	}
	if _, err := importer.Read(book(t, []any{"sku", "nama", "harga jaul"})); err == nil || !strings.Contains(err.Error(), "harga jaul") {
		t.Errorf("kolom tak dikenal: %v", err)
	}
	if _, err := importer.Read(book(t, []any{"sku", "nama"})); err == nil || !strings.Contains(err.Error(), "satuan") {
		t.Errorf("kolom wajib: %v", err)
	}
	var many [][]any
	for i := range 2001 {
		many = append(many, r(fmt.Sprintf("S%d", i), "a", "k", "pcs"))
	}
	if _, err := importer.Read(sheet(t, many...)); err == nil || !strings.Contains(err.Error(), "2.000") {
		t.Errorf("terlalu banyak: %v", err)
	}
	// Judul bebas urutan dan huruf besar; baris kosong dilewati.
	rows, err := importer.Read(book(t, []any{"Satuan", "SKU"}, []any{}, []any{"pcs", "A"}))
	if err != nil || len(rows) != 1 || rows[0].Line != 3 || rows[0].Cells["sku"].Text != "A" {
		t.Errorf("urutan bebas: %+v %v", rows, err)
	}
	template, err := importer.Template()
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := importer.Read(template); err != nil || len(rows) != 0 {
		t.Errorf("template: %d %v", len(rows), err)
	}
}
