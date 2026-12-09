package seed

import (
	"fmt"
	"strconv"

	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/importer"
)

// unit: isi/from kosong untuk satuan terkecil; buy = harga beli per satuan.
type unit struct {
	name, count, from string
	price             int
	stock             string
	buy               int
	barcode           bool
}

type product struct {
	sku, name, category, brand string
	bulk                       bool
	minimum                    string
	units                      []unit
}

// single: barang bersatuan satu dengan barcode.
func single(sku, name, category, brand, unitName string, price, buy int, stock, minimum string) product {
	return product{sku: sku, name: name, category: category, brand: brand, minimum: minimum,
		units: []unit{{name: unitName, price: price, stock: stock, buy: buy, barcode: true}}}
}

// boxed: eceran + dus.
func boxed(sku, name, category, brand, base string, price, buy int, perBox string, boxPrice, boxBuy int, loose, boxes, minimum string) product {
	return product{sku: sku, name: name, category: category, brand: brand, minimum: minimum, units: []unit{
		{name: base, price: price, stock: loose, buy: buy, barcode: true},
		{name: "dus", count: perBox, from: base, price: boxPrice, stock: boxes, buy: boxBuy, barcode: true},
	}}
}

// laced: sachet, renceng 10, dus berisi renceng.
func laced(sku, name, category, brand string, price, buy, strip, stripBuy int, perBox string, box, boxBuy int, minimum string) product {
	return product{sku: sku, name: name, category: category, brand: brand, minimum: minimum, units: []unit{
		{name: "sachet", price: price, stock: "30", buy: buy, barcode: true},
		{name: "renceng", count: "10", from: "sachet", price: strip, stock: "12", buy: stripBuy, barcode: true},
		{name: "dus", count: perBox, from: "renceng", price: box, stock: "4", buy: boxBuy, barcode: true},
	}}
}

// Nama dan merek sengaja rekaan; harga hanya contoh.
var catalogData = []product{
	// Curah: dijual menurut berat atau volume.
	{sku: "BRS-CURAH", name: "Beras Medium Curah", category: "Sembako", bulk: true, minimum: "50", units: []unit{
		{name: "kg", price: 13500, stock: "120", buy: 12000},
		{name: "karung", count: "25", from: "kg", price: 325000, stock: "4", buy: 295000}}},
	{sku: "GLA-CURAH", name: "Gula Pasir Curah", category: "Sembako", bulk: true, minimum: "20", units: []unit{
		{name: "kg", price: 17500, stock: "60", buy: 16000}}},
	{sku: "TPG-CURAH", name: "Tepung Terigu Curah", category: "Sembako", bulk: true, minimum: "10", units: []unit{
		{name: "kg", price: 12000, stock: "40", buy: 10500}}},
	{sku: "TLR-CURAH", name: "Telur Ayam", category: "Sembako", bulk: true, minimum: "10", units: []unit{
		{name: "kg", price: 29000, stock: "30", buy: 26500}}},
	{sku: "MYK-CURAH", name: "Minyak Goreng Curah", category: "Sembako", bulk: true, minimum: "18", units: []unit{
		{name: "liter", price: 18000, stock: "36", buy: 16500},
		{name: "jerigen", count: "18", from: "liter", price: 312000, stock: "2", buy: 292000}}},

	single("BRS-5KG", "Beras Premium Mentari 5 kg", "Sembako", "Mentari", "pcs", 78000, 70000, "20", "5"),
	single("GLA-1KG", "Gula Pasir Mentari 1 kg", "Sembako", "Mentari", "pcs", 18500, 17000, "36", "12"),
	boxed("MYK-1L", "Minyak Goreng Sari 1 L", "Sembako", "Sari", "botol", 20000, 18500, "12", 232000, 215000, "18", "5", "12"),
	boxed("MYK-2L", "Minyak Goreng Sari 2 L", "Sembako", "Sari", "botol", 39000, 36000, "6", 228000, 210000, "8", "3", "6"),
	single("TPG-1KG", "Tepung Terigu Cahaya 1 kg", "Sembako", "Cahaya", "pcs", 13500, 11800, "24", "10"),

	boxed("MIE-GRG", "Mi Instan Goreng Nusantara", "Makanan Instan", "Nusantara", "bungkus", 3500, 3000, "40", 132000, 116000, "60", "8", "80"),
	boxed("MIE-KUAH", "Mi Instan Kuah Nusantara", "Makanan Instan", "Nusantara", "bungkus", 3200, 2750, "40", 122000, 106000, "45", "6", "80"),
	boxed("SRD-155", "Sarden Saus Tomat Bahari 155 g", "Makanan Instan", "Bahari", "kaleng", 11500, 9800, "24", 262000, 232000, "20", "2", "12"),

	laced("KOPI-SCH", "Kopi Gula Sachet Pagi", "Minuman", "Pagi", 2000, 1600, 18500, 15800, "12", 210000, 184000, "100"),
	laced("SUSU-SCH", "Susu Kental Manis Sachet Ceria", "Minuman", "Ceria", 2000, 1550, 18000, 15200, "12", 205000, 178000, "100"),
	laced("SRB-SCH", "Minuman Serbuk Jeruk Segar", "Minuman", "Segar", 1500, 1100, 13500, 10800, "12", 155000, 126000, "100"),
	boxed("AIR-600", "Air Mineral Tirta 600 ml", "Minuman", "Tirta", "botol", 4000, 2900, "24", 76000, 65000, "48", "10", "48"),
	boxed("AIR-1500", "Air Mineral Tirta 1500 ml", "Minuman", "Tirta", "botol", 7000, 5200, "12", 72000, 60000, "24", "6", "24"),
	boxed("TEH-BTL", "Teh Botol Melati 450 ml", "Minuman", "Melati", "botol", 6000, 4600, "24", 126000, 108000, "30", "4", "24"),
	single("TEH-CLP", "Teh Celup Melati isi 25", "Minuman", "Melati", "pcs", 8500, 7000, "30", "10"),

	single("GRM-250", "Garam Halus 250 g", "Bumbu & Dapur", "Bahari", "pcs", 4000, 3000, "50", "12"),
	single("KCP-520", "Kecap Manis Cahaya 520 ml", "Bumbu & Dapur", "Cahaya", "botol", 24000, 21000, "18", "6"),
	single("SOS-340", "Saus Sambal Pedas 340 ml", "Bumbu & Dapur", "Cahaya", "botol", 17000, 14500, "18", "6"),
	laced("KDU-SCH", "Kaldu Ayam Bubuk Sachet", "Bumbu & Dapur", "Sedap", 1000, 750, 9000, 7300, "20", 172000, 142000, "100"),
	laced("SNT-SCH", "Santan Instan Sachet Kelapa", "Bumbu & Dapur", "Kelapa", 4000, 3300, 38000, 32500, "6", 220000, 192000, "60"),

	boxed("BSK-KLP", "Biskuit Kelapa Renyah", "Camilan", "Ceria", "bungkus", 9000, 7400, "20", 170000, 144000, "24", "3", "20"),
	boxed("WFR-CKL", "Wafer Cokelat Ceria", "Camilan", "Ceria", "bungkus", 2000, 1500, "60", 108000, 87000, "80", "4", "60"),
	single("KRP-UDG", "Kerupuk Udang 200 g", "Camilan", "Bahari", "bungkus", 12000, 9500, "20", "8"),

	laced("DTJ-SCH", "Deterjen Bubuk Sachet Bersih", "Kebutuhan Rumah", "Bersih", 1500, 1150, 14000, 11300, "20", 270000, 222000, "100"),
	single("DTJ-800", "Deterjen Bubuk Bersih 800 g", "Kebutuhan Rumah", "Bersih", "pcs", 22000, 19000, "20", "6"),
	single("SBN-CCI", "Sabun Cuci Piring 750 ml", "Kebutuhan Rumah", "Bersih", "pcs", 15000, 12500, "24", "8"),
	single("TSU-250", "Tisu Wajah isi 250", "Kebutuhan Rumah", "Lembut", "pak", 14000, 11500, "18", "6"),
	single("GAS-LPN", "Korek Api Gas", "Kebutuhan Rumah", "Cahaya", "pcs", 4000, 2800, "40", "10"),

	single("SBN-MND", "Sabun Mandi Batang 80 g", "Perawatan Diri", "Lembut", "pcs", 4500, 3600, "72", "24"),
	laced("SHP-SCH", "Sampo Sachet Lembut", "Perawatan Diri", "Lembut", 1000, 750, 9500, 7400, "24", 215000, 172000, "100"),
	single("PSG-190", "Pasta Gigi 190 g", "Perawatan Diri", "Lembut", "pcs", 17500, 14800, "24", "8"),
	single("SKT-GIG", "Sikat Gigi Dewasa", "Perawatan Diri", "Lembut", "pcs", 6500, 4800, "30", "10"),

	// Bahan baku kafe (POOL, dibeli dari supplier, tidak dijual eceran)
	{sku: "CAFE-ESP", name: "Biji Espresso", category: "Bahan Minuman", bulk: true, minimum: "100", units: []unit{
		{name: "gram", stock: "50000", buy: 120}}},
	{sku: "CAFE-MILK", name: "Susu Segar", category: "Bahan Minuman", bulk: true, minimum: "1000", units: []unit{
		{name: "ml", stock: "200000", buy: 12}}},
	{sku: "CAFE-AREN", name: "Gula Aren Cair", category: "Bahan Minuman", bulk: true, minimum: "500", units: []unit{
		{name: "ml", stock: "50000", buy: 40}}},
	{sku: "CAFE-ICE", name: "Es Batu", category: "Bahan Minuman", bulk: true, minimum: "500", units: []unit{
		{name: "gram", stock: "100000", buy: 1}}},
	{sku: "CAFE-VNL", name: "Sirup Vanilla", category: "Bahan Minuman", bulk: true, minimum: "100", units: []unit{
		{name: "ml", stock: "20000", buy: 25}}},
	{sku: "CAFE-MTCH", name: "Bubuk Matcha", category: "Bahan Minuman", bulk: true, minimum: "50", units: []unit{
		{name: "gram", stock: "10000", buy: 250}}},

	// Produk batch kafe (POOL, stok dari produksi)
	{sku: "CAFE-KSB", name: "Kopi Susu Batch", category: "Minuman Kafe", bulk: true, minimum: "0", units: []unit{
		{name: "gelas", price: 28000, buy: 0, barcode: true}}},
}

// ean13 membuat barcode pemakaian internal (awalan 200) dengan digit periksa.
func ean13(n int) string {
	code := fmt.Sprintf("200%09d", n)
	sum := 0
	for i, c := range code {
		weight := 1
		if i%2 == 1 {
			weight = 3
		}
		sum += int(c-'0') * weight
	}
	return code + strconv.Itoa((10-sum%10)%10)
}

// rows mengubah data menjadi baris impor, melewati SKU yang sudah ada.
func rows(skip map[string]bool) []importer.Row {
	var out []importer.Row
	barcode := 0
	for _, p := range catalogData {
		for i, u := range p.units {
			// Nomor tetap walau barang dilewati, agar barcode tidak bergeser.
			code := ""
			if u.barcode {
				barcode++
				code = ean13(barcode)
			}
			if skip[p.sku] {
				continue
			}
			cells := map[string]importer.Cell{}
			set := func(column, value string) {
				if value != "" {
					cells[column] = importer.Cell{Text: value}
				}
			}
			set("sku", p.sku)
			set("satuan", u.name)
			set("isi", u.count)
			set("dari satuan", u.from)
			if u.price > 0 {
				set("harga jual", strconv.Itoa(u.price))
			}
			set("barcode", code)
			if u.stock != "" {
				set("stok awal", u.stock)
				set("total modal", decimal.RequireFromString(u.stock).Mul(decimal.NewFromInt(int64(u.buy))).Round(0).String())
			}
			if i == 0 {
				set("nama", p.name)
				set("kategori", p.category)
				set("merek", p.brand)
				set("stok minimum", p.minimum)
				if p.bulk {
					set("curah", "ya")
				}
			}
			out = append(out, importer.Row{Line: len(out) + 2, Cells: cells})
		}
	}
	return out
}
