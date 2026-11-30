package importer

import (
	"bytes"
	"fmt"

	"github.com/xuri/excelize/v2"
)

var examples = [][]any{
	{"KOPI-A", "Kopi Sachet A", "Minuman", "", "sachet", "", "", 2000, "089900001", 20, 30000, 50, "", ""},
	{"KOPI-A", "", "", "", "renceng", 10, "sachet", 18000, "", 10, 150000, "", "", ""},
	{"KOPI-A", "", "", "", "dus", 10, "renceng", 165000, "", 4, 600000, "", "", ""},
	{"BERAS-1", "Beras Curah", "Sembako", "", "kg", "", "", 14000, "", 50, 600000, "", "ya", ""},
	{"MIE-1", "Mi Instan", "Makanan", "", "pcs", "", "", 3500, "8998866", "", "", "", "", ""},
}

var guide = [][]any{
	{"Isi lembar Barang. Lembar Contoh dan Petunjuk tidak dibaca."},
	{"Satu baris untuk setiap satuan. Barang yang sama memakai SKU yang sama."},
	{"Baris pertama tiap barang adalah satuan terkecil: kolom isi dan dari satuan dikosongkan."},
	{"isi + dari satuan: renceng berisi 10 sachet ditulis isi = 10, dari satuan = sachet."},
	{"harga jual kosong berarti satuan itu tidak dijual."},
	{"barcode lebih dari satu dipisah titik koma. Biarkan kolomnya berformat teks."},
	{"stok awal: jumlah yang benar-benar ada pada satuan baris itu. total modal: harga beli seluruhnya (boleh 0)."},
	{"curah = ya untuk barang timbangan atau takaran, ditulis pada baris pertama barang."},
	{"kelipatan: hanya barang curah. Bawaan 0,001 untuk berat/volume."},
	{"Rokok, tembakau, cerutu dan vape tidak bisa diimpor; tambahkan lewat layar Produk."},
	{"Maksimal 2.000 baris dan 1 MB per berkas. Bila satu baris salah, tidak ada yang disimpan."},
}

// Template membuat berkas kosong siap isi beserta contoh dan petunjuk.
func Template() ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	if err := f.SetSheetName("Sheet1", dataSheet); err != nil {
		return nil, err
	}
	head := make([]any, len(columns))
	for i, c := range columns {
		head[i] = c
	}
	// Format teks agar nol di depan barcode dan SKU tidak hilang.
	text, err := f.NewStyle(&excelize.Style{NumFmt: 49})
	if err != nil {
		return nil, err
	}
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		return nil, err
	}
	for _, sheet := range []string{dataSheet, "Contoh"} {
		if sheet != dataSheet {
			if _, err := f.NewSheet(sheet); err != nil {
				return nil, err
			}
		}
		for _, column := range []string{"A", "I"} { // sku, barcode
			if err := f.SetColStyle(sheet, column, text); err != nil {
				return nil, err
			}
		}
		if err := f.SetColWidth(sheet, "A", "N", 14); err != nil {
			return nil, err
		}
		if err := f.SetSheetRow(sheet, "A1", &head); err != nil {
			return nil, err
		}
		if err := f.SetCellStyle(sheet, "A1", "N1", bold); err != nil {
			return nil, err
		}
	}
	for i, row := range examples {
		if err := f.SetSheetRow("Contoh", fmt.Sprintf("A%d", i+2), &row); err != nil {
			return nil, err
		}
	}
	if _, err := f.NewSheet("Petunjuk"); err != nil {
		return nil, err
	}
	if err := f.SetColWidth("Petunjuk", "A", "A", 100); err != nil {
		return nil, err
	}
	for i, row := range guide {
		if err := f.SetSheetRow("Petunjuk", fmt.Sprintf("A%d", i+1), &row); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	if err := f.Write(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
