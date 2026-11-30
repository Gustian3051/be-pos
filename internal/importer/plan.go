package importer

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/catalog"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

var maxQty = decimal.New(1, 14) // batas numeric(20,6)

const (
	count  = "COUNT"
	mass   = "MASS"
	volume = "VOLUME"
)

type Unit struct {
	ID                      uuid.UUID
	Name, Symbol, Dimension string
	Active                  bool
}

type Master struct {
	ID     uuid.UUID
	Active bool
	Class  string // hanya kategori
}

// Existing adalah data toko yang dibutuhkan untuk memeriksa berkas. Kunci
// peta memakai huruf kecil, kecuali barcode.
type Existing struct {
	SKUs       map[string]bool
	Barcodes   map[string]bool
	Units      []Unit
	Categories map[string]Master
	Brands     map[string]Master
}

type Issue struct {
	Row     int    `json:"row"`
	Column  string `json:"column"`
	Message string `json:"message"`
}

type NewUnit struct {
	Name      string `json:"name"`
	Dimension string `json:"dimension"`
}

type PlanUnit struct {
	Line       int
	UnitID     uuid.UUID // uuid.Nil = satuan baru, dikenali lewat Name
	Name       string
	Factor     num.Qty
	Step       num.Qty
	Child      int   // indeks satuan isi; -1 untuk satuan terkecil dan curah
	ChildCount int64 // 0 untuk satuan terkecil dan curah
	Price      *num.Money
	Barcodes   []string
	Stock      num.Qty
	Cost       *num.Money
}

type Product struct {
	Line                       int
	SKU, Name, Category, Brand string
	Pool                       bool
	Minimum                    num.Qty
	Units                      []PlanUnit // indeks 0 = satuan terkecil
}

type Plan struct {
	Products      []Product
	NewUnits      []NewUnit
	NewCategories []string
	NewBrands     []string
	StockRows     int
	StockValue    num.Money
	Errors        []Issue
	Warnings      []Issue
}

var (
	// Barang terbatas harus dibuat manual lewat pemeriksaan kepatuhan.
	restricted  = regexp.MustCompile(`(?i)rokok|tembakau|cerutu|kretek|sigaret|(^|[^\p{L}])vape($|[^\p{L}])`)
	massNames   = []string{"mg", "g", "gr", "gram", "kg", "kilogram", "ons", "kuintal", "ton"}
	volumeNames = []string{"ml", "cc", "l", "liter"}
)

type builder struct {
	have Existing
	plan Plan
}

func (b *builder) fail(row int, column, format string, args ...any) {
	b.plan.Errors = append(b.plan.Errors, Issue{row, column, fmt.Sprintf(format, args...)})
}

func (b *builder) warn(row int, column, message string) {
	b.plan.Warnings = append(b.plan.Warnings, Issue{row, column, message})
}

// Build menyusun rencana dari baris berkas; semua kesalahan dikumpulkan.
func Build(rows []Row, have Existing) Plan {
	b := &builder{have: have}
	for _, row := range rows {
		for _, column := range columns {
			if problem := row.Cells[column].Problem; problem != "" {
				b.fail(row.Line, column, "%s", problem)
			}
		}
	}
	groups, order := b.group(rows)
	barcodes := map[string]bool{}
	for _, key := range order {
		if product, ok := b.product(groups[key], barcodes); ok {
			b.plan.Products = append(b.plan.Products, product)
		}
	}
	b.units()
	b.graphs()
	b.masters()
	if len(rows) == 0 {
		b.fail(1, "sku", "lembar Barang belum berisi data")
	}
	slices.SortStableFunc(b.plan.Errors, func(a, c Issue) int { return a.Row - c.Row })
	slices.SortStableFunc(b.plan.Warnings, func(a, c Issue) int { return a.Row - c.Row })
	return b.plan
}

// group mengumpulkan baris per SKU; barisnya tidak harus berurutan.
func (b *builder) group(rows []Row) (map[string][]Row, []string) {
	groups := map[string][]Row{}
	var order []string
	for _, row := range rows {
		cell, ok := row.Cells["sku"]
		if !ok {
			b.fail(row.Line, "sku", "wajib diisi")
			continue
		}
		sku, err := digits(cell)
		if err != nil {
			b.fail(row.Line, "sku", "%s", err)
			continue
		}
		if cell.Number {
			b.warn(row.Line, "sku", "tersimpan sebagai angka; nol di depan mungkin hilang")
		}
		switch {
		case utf8.RuneCountInString(sku) > 64:
			b.fail(row.Line, "sku", "maksimal 64 karakter")
			continue
		case strings.ContainsFunc(sku, unicode.IsControl):
			b.fail(row.Line, "sku", "mengandung karakter kontrol")
			continue
		case restricted.MatchString(sku):
			b.fail(row.Line, "sku", "barang terbatas tidak bisa diimpor; tambahkan manual di layar Produk")
			continue
		}
		row.Cells["sku"] = Cell{Text: sku}
		key := strings.ToLower(sku)
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], row)
	}
	return groups, order
}

func (b *builder) text(row Row, column string, max int, required bool) string {
	value := row.Cells[column].Text
	switch {
	case value == "" && required:
		b.fail(row.Line, column, "wajib diisi pada baris pertama barang")
	case utf8.RuneCountInString(value) > max:
		b.fail(row.Line, column, "maksimal %d karakter", max)
	case strings.ContainsFunc(value, unicode.IsControl):
		b.fail(row.Line, column, "mengandung karakter kontrol")
	case restricted.MatchString(value):
		b.fail(row.Line, column, "barang terbatas tidak bisa diimpor; tambahkan manual di layar Produk")
	}
	return value
}

func (b *builder) product(rows []Row, barcodes map[string]bool) (Product, bool) {
	before := len(b.plan.Errors)
	first := rows[0]
	p := Product{Line: first.Line, SKU: first.Cells["sku"].Text}
	if b.have.SKUs[strings.ToLower(p.SKU)] {
		b.fail(first.Line, "sku", "SKU %q sudah ada di toko", p.SKU)
	}
	p.Name = b.text(first, "nama", 160, true)
	p.Category = b.text(first, "kategori", 80, true)
	p.Brand = b.text(first, "merek", 80, false)
	switch strings.ToLower(first.Cells["curah"].Text) {
	case "ya":
		p.Pool = true
	case "", "tidak":
	default:
		b.fail(first.Line, "curah", "isi \"ya\" atau kosongkan")
	}
	if cell, ok := first.Cells["stok minimum"]; ok {
		minimum, err := quantity(cell)
		if err != nil {
			b.fail(first.Line, "stok minimum", "%s", err)
		}
		p.Minimum = minimum
	}
	for _, row := range rows[1:] {
		for _, column := range []string{"nama", "kategori", "merek", "curah", "stok minimum"} {
			if v := row.Cells[column].Text; v != "" && !strings.EqualFold(v, first.Cells[column].Text) {
				b.fail(row.Line, column, "kosongkan atau isi sama dengan baris pertama barang ini")
			}
		}
	}

	names := map[string]int{}
	for i, row := range rows {
		unit := PlanUnit{Line: row.Line, Name: row.Cells["satuan"].Text, Child: -1}
		switch {
		case unit.Name == "":
			b.fail(row.Line, "satuan", "wajib diisi")
		default:
			key := strings.ToLower(unit.Name)
			if _, dup := names[key]; dup {
				b.fail(row.Line, "satuan", "satuan %q ditulis dua kali pada barang ini", unit.Name)
			}
			names[key] = i
		}
		b.price(row, &unit)
		b.barcodes(row, &unit, barcodes)
		p.Units = append(p.Units, unit)
	}
	b.factors(&p, rows, names)
	b.steps(&p, rows)
	b.stock(&p, rows)
	return p, len(b.plan.Errors) == before
}

func (b *builder) price(row Row, unit *PlanUnit) {
	cell, ok := row.Cells["harga jual"]
	if !ok {
		return
	}
	value, err := money(cell)
	switch {
	case err != nil:
		b.fail(row.Line, "harga jual", "%s", err)
	case value <= 0:
		b.fail(row.Line, "harga jual", "harus lebih dari 0; kosongkan bila tidak dijual")
	default:
		unit.Price = &value
	}
}

func (b *builder) barcodes(row Row, unit *PlanUnit, used map[string]bool) {
	cell, ok := row.Cells["barcode"]
	if !ok {
		return
	}
	text, err := digits(cell)
	if err != nil {
		b.fail(row.Line, "barcode", "%s", err)
		return
	}
	if cell.Number {
		b.warn(row.Line, "barcode", "tersimpan sebagai angka; nol di depan mungkin hilang")
	}
	for _, part := range strings.Split(text, ";") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		code, err := catalog.NormalizeBarcode(part)
		switch {
		case scientificText.MatchString(strings.TrimSpace(part)):
			b.fail(row.Line, "barcode", "%s", errScientific)
		case err != nil:
			b.fail(row.Line, "barcode", "%q: 1 sampai 64 karakter tanpa spasi", part)
		case used[code]:
			b.fail(row.Line, "barcode", "%s dipakai dua kali di berkas", code)
		case b.have.Barcodes[code]:
			b.fail(row.Line, "barcode", "%s sudah dipakai di toko", code)
		default:
			used[code] = true
			unit.Barcodes = append(unit.Barcodes, code)
		}
	}
}

// factors menghitung faktor tiap satuan terhadap satuan terkecil dari isi
// berantai; baris pertama barang adalah satuan terkecil.
func (b *builder) factors(p *Product, rows []Row, names map[string]int) {
	type link struct {
		child int
		count num.Qty
	}
	links := make([]*link, len(rows))
	for i, row := range rows {
		isi, hasIsi := row.Cells["isi"]
		from := row.Cells["dari satuan"].Text
		if i == 0 {
			if hasIsi {
				b.fail(row.Line, "isi", "kosongkan: baris pertama adalah satuan terkecil")
			}
			if from != "" {
				b.fail(row.Line, "dari satuan", "kosongkan: baris pertama adalah satuan terkecil")
			}
			p.Units[0].Factor = num.Qty{Decimal: decimal.NewFromInt(1)}
			continue
		}
		n, err := quantity(isi)
		switch {
		case !hasIsi:
			b.fail(row.Line, "isi", "wajib diisi")
			continue
		case err != nil:
			b.fail(row.Line, "isi", "%s", err)
			continue
		case !n.IsPositive():
			b.fail(row.Line, "isi", "harus lebih dari 0")
			continue
		case !p.Pool && (!n.IsInteger() || !n.GreaterThan(decimal.NewFromInt(1))):
			b.fail(row.Line, "isi", "kemasan harus bilangan bulat lebih dari 1")
			continue
		}
		child, ok := names[strings.ToLower(from)]
		if !ok || child == i {
			b.fail(row.Line, "dari satuan", "satuan %q tidak ada pada barang ini", from)
			continue
		}
		links[i] = &link{child, n}
	}
	for i := 1; i < len(rows); i++ {
		factor, at, steps := decimal.NewFromInt(1), i, 0
		for at != 0 && links[at] != nil && steps <= len(rows) {
			factor, at, steps = factor.Mul(links[at].count.Decimal), links[at].child, steps+1
		}
		if steps > len(rows) {
			b.fail(rows[i].Line, "dari satuan", "susunan satuan berputar")
			continue
		}
		if at != 0 {
			continue // kesalahan baris terkait sudah dicatat
		}
		if !factor.LessThan(maxQty) {
			b.fail(rows[i].Line, "isi", "jumlah isi berantai terlalu besar")
			continue
		}
		p.Units[i].Factor = num.Qty{Decimal: factor}
		if !p.Pool {
			p.Units[i].Child, p.Units[i].ChildCount = links[i].child, links[i].count.IntPart()
		}
	}
}

func dimensionOf(name string) string {
	name = strings.ToLower(name)
	switch {
	case slices.Contains(massNames, name):
		return mass
	case slices.Contains(volumeNames, name):
		return volume
	}
	return count
}

// match mencari satuan toko menurut simbol, lalu nama.
func (b *builder) match(name string) (found []Unit) {
	for _, u := range b.have.Units {
		if strings.EqualFold(u.Symbol, name) {
			return []Unit{u}
		}
	}
	for _, u := range b.have.Units {
		if strings.EqualFold(u.Name, name) {
			found = append(found, u)
		}
	}
	return found
}

func (b *builder) steps(p *Product, rows []Row) {
	base := dimensionOf(rows[0].Cells["satuan"].Text)
	if found := b.match(rows[0].Cells["satuan"].Text); len(found) == 1 {
		base = found[0].Dimension
	}
	one := num.Qty{Decimal: decimal.NewFromInt(1)}
	for i, row := range rows {
		step := one
		if p.Pool && base != count {
			step = num.Qty{Decimal: decimal.New(1, -3)}
		}
		if cell, ok := row.Cells["kelipatan"]; ok {
			given, err := quantity(cell)
			switch {
			case err != nil || !given.IsPositive():
				b.fail(row.Line, "kelipatan", "harus angka lebih dari 0")
			case !p.Pool && !given.Equal(one.Decimal):
				b.fail(row.Line, "kelipatan", "hanya untuk barang curah")
			default:
				step = given
			}
		}
		p.Units[i].Step = step
	}
}

func (b *builder) stock(p *Product, rows []Row) {
	for i, row := range rows {
		unit := &p.Units[i]
		stock, hasStock := row.Cells["stok awal"]
		cost, hasCost := row.Cells["total modal"]
		var q num.Qty
		if hasStock {
			var err error
			if q, err = quantity(stock); err != nil {
				b.fail(row.Line, "stok awal", "%s", err)
				continue
			}
		}
		if !q.IsPositive() {
			if hasCost {
				b.fail(row.Line, "total modal", "diisi tanpa stok awal")
			}
			continue
		}
		if unit.Step.IsPositive() && !q.Mod(unit.Step.Decimal).IsZero() {
			b.fail(row.Line, "stok awal", "harus kelipatan %s", unit.Step)
			continue
		}
		if !hasCost {
			b.fail(row.Line, "total modal", "wajib diisi bila ada stok awal (boleh 0)")
			continue
		}
		value, err := money(cost)
		if err != nil {
			b.fail(row.Line, "total modal", "%s", err)
			continue
		}
		unit.Stock, unit.Cost = q, &value
		b.plan.StockRows++
		b.plan.StockValue += value
		if unit.Price != nil && decimal.NewFromInt(int64(*unit.Price)).Mul(q.Decimal).LessThan(decimal.NewFromInt(int64(value))) {
			b.warn(row.Line, "harga jual", "di bawah modal per satuan; periksa lagi")
		}
	}
}

// units mencocokkan satuan seluruh berkas: satu satuan hanya punya satu
// dimensi, dan semua satuan satu barang mengikuti satuan terkecilnya.
func (b *builder) units() {
	type use struct {
		dimension string
		line      int
	}
	fresh := map[string][]use{}
	var order []string
	names := map[string]string{}
	valid := b.plan.Products[:0]
	for _, p := range b.plan.Products {
		before := len(b.plan.Errors)
		var base string
		seen := map[uuid.UUID]bool{}
		for i := range p.Units {
			u := &p.Units[i]
			found := b.match(u.Name)
			var dimension string
			switch {
			case len(found) > 1:
				b.fail(u.Line, "satuan", "%q cocok ke lebih dari satu satuan; tulis simbolnya", u.Name)
				continue
			case len(found) == 1 && !found[0].Active:
				b.fail(u.Line, "satuan", "satuan %q nonaktif", u.Name)
				continue
			case len(found) == 1 && seen[found[0].ID]:
				// Satuan yang sama ditulis lewat nama di satu baris, simbol di baris lain.
				b.fail(u.Line, "satuan", "satuan %q ditulis dua kali pada barang ini", u.Name)
				continue
			case len(found) == 1:
				u.UnitID, dimension = found[0].ID, found[0].Dimension
				seen[u.UnitID] = true
			case utf8.RuneCountInString(u.Name) > 16:
				b.fail(u.Line, "satuan", "satuan baru maksimal 16 karakter")
				continue
			}
			if i == 0 {
				base = dimension
				if base == "" {
					base = dimensionOf(u.Name)
				}
			}
			if dimension == "" {
				key := strings.ToLower(u.Name)
				if _, seen := fresh[key]; !seen {
					order = append(order, key)
					names[key] = u.Name
				}
				fresh[key] = append(fresh[key], use{base, u.Line})
			} else if base != "" && dimension != base {
				b.fail(u.Line, "satuan", "jenis satuan %q berbeda dengan satuan terkecilnya", u.Name)
			}
		}
		if len(b.plan.Errors) == before {
			valid = append(valid, p)
		}
	}
	b.plan.Products = valid
	for _, key := range order {
		uses := fresh[key]
		if slices.ContainsFunc(uses, func(x use) bool { return x.dimension != uses[0].dimension }) {
			for _, x := range uses {
				b.fail(x.line, "satuan", "satuan baru %q dipakai sebagai dua jenis (jumlah/berat/volume)", names[key])
			}
			continue
		}
		b.plan.NewUnits = append(b.plan.NewUnits, NewUnit{names[key], uses[0].dimension})
	}
}

// graphs menjalankan aturan susunan satuan yang sama dengan penyimpanan, agar
// tidak ada berkas yang lolos diperiksa lalu ditolak tanpa nomor baris.
func (b *builder) graphs() {
	dimensions := map[string]string{}
	for _, u := range b.plan.NewUnits {
		dimensions[strings.ToLower(u.Name)] = u.Dimension
	}
	for _, u := range b.have.Units {
		dimensions[u.ID.String()] = u.Dimension
	}
	valid := b.plan.Products[:0]
	for _, p := range b.plan.Products {
		before := len(b.plan.Errors)
		ids := make([]uuid.UUID, len(p.Units))
		specs := make([]catalog.UnitSpec, len(p.Units))
		for i, u := range p.Units {
			ids[i] = u.UnitID
			key := u.UnitID.String()
			if u.UnitID == uuid.Nil {
				ids[i], key = uuid.New(), strings.ToLower(u.Name)
			}
			specs[i] = catalog.UnitSpec{UnitID: ids[i], Factor: u.Factor, Step: u.Step, Dimension: dimensions[key]}
		}
		mode := "PACKAGED"
		var edges []catalog.EdgeSpec
		if p.Pool {
			mode = "POOL"
		}
		for i, u := range p.Units {
			if u.ChildCount > 0 {
				edges = append(edges, catalog.EdgeSpec{ParentUnitID: ids[i], ChildUnitID: ids[u.Child], ChildCount: u.ChildCount})
			}
			if p.Pool && specs[0].Dimension == count && (!u.Factor.IsInteger() || !u.Step.IsInteger()) {
				b.fail(u.Line, "isi", "barang berjenis jumlah: isi dan kelipatan harus bilangan bulat")
			}
			if product := u.Step.Mul(u.Factor.Decimal); !product.Equal(product.Truncate(6)) {
				b.fail(u.Line, "isi", "isi dikali kelipatan melebihi 6 desimal")
			}
		}
		if len(b.plan.Errors) == before {
			if err := catalog.ValidateGraph(mode, ids[0], specs, edges); err != nil {
				var invalid *httpx.Error
				reason := err.Error()
				if errors.As(err, &invalid) && len(invalid.Details) > 0 {
					reason = invalid.Details[0].Reason
				}
				b.fail(p.Line, "satuan", "%s", reason)
			}
		}
		if len(b.plan.Errors) == before {
			valid = append(valid, p)
		}
	}
	b.plan.Products = valid
}

func (b *builder) masters() {
	seenCategory, seenBrand := map[string]bool{}, map[string]bool{}
	for _, p := range b.plan.Products {
		key := strings.ToLower(p.Category)
		switch found, ok := b.have.Categories[key]; {
		case !ok && !seenCategory[key]:
			seenCategory[key] = true
			b.plan.NewCategories = append(b.plan.NewCategories, p.Category)
		case ok && !found.Active:
			b.fail(p.Line, "kategori", "kategori %q nonaktif", p.Category)
		case ok && found.Class != "GENERAL":
			b.fail(p.Line, "kategori", "kategori terbatas; tambahkan barang ini manual")
		}
		if p.Brand == "" {
			continue
		}
		key = strings.ToLower(p.Brand)
		switch found, ok := b.have.Brands[key]; {
		case !ok && !seenBrand[key]:
			seenBrand[key] = true
			b.plan.NewBrands = append(b.plan.NewBrands, p.Brand)
		case ok && !found.Active:
			b.fail(p.Line, "merek", "merek %q nonaktif", p.Brand)
		}
	}
}
