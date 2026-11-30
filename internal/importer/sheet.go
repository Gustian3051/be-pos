// Package importer memasukkan produk dan stok awal dari satu berkas Excel.
// Memeriksa dan menyimpan memakai jalur yang sama; semua atau tidak sama sekali.
package importer

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/xuri/excelize/v2"
)

const (
	dataSheet = "Barang"
	maxRows   = 2000
	// Batas ukuran setelah dibuka, agar berkas jebakan tidak menghabiskan memori.
	maxUnzip = 20 << 20
)

var columns = []string{"sku", "nama", "kategori", "merek", "satuan", "isi", "dari satuan", "harga jual",
	"barcode", "stok awal", "total modal", "stok minimum", "curah", "kelipatan"}

// Cell adalah isi sel; Number berarti Excel menyimpannya sebagai angka.
type Cell struct {
	Text    string
	Number  bool
	Problem string // isi yang tidak boleh dipakai; dilaporkan sebagai kesalahan
}

type Row struct {
	Line  int // nomor baris di Excel
	Cells map[string]Cell
}

var errNotExcel = errors.New("berkas bukan Excel (.xlsx) yang bisa dibaca")

// Read membaca lembar Barang. Judul kolom bebas urutan dan huruf besar.
func Read(data []byte) ([]Row, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: maxUnzip, UnzipXMLSizeLimit: maxUnzip})
	if err != nil {
		return nil, errNotExcel
	}
	defer f.Close()
	if index, err := f.GetSheetIndex(dataSheet); err != nil || index < 0 {
		return nil, fmt.Errorf("lembar %q tidak ada; pakai template", dataSheet)
	}
	table, err := f.GetRows(dataSheet, excelize.Options{RawCellValue: true})
	if err != nil {
		return nil, errNotExcel
	}
	if len(table) == 0 {
		return nil, errors.New("baris judul kolom tidak ada")
	}
	names := make([]string, len(table[0]))
	seen := map[string]bool{}
	for i, title := range table[0] {
		name := strings.Join(strings.Fields(strings.ToLower(title)), " ")
		if name == "" {
			continue
		}
		if !slices.Contains(columns, name) {
			return nil, fmt.Errorf("kolom %q tidak dikenal", title)
		}
		if seen[name] {
			return nil, fmt.Errorf("kolom %q ditulis dua kali", title)
		}
		seen[name], names[i] = true, name
	}
	for _, required := range []string{"sku", "satuan"} {
		if !seen[required] {
			return nil, fmt.Errorf("kolom wajib %q tidak ada", required)
		}
	}

	var rows []Row
	for line := 2; line <= len(table); line++ {
		row := Row{Line: line, Cells: map[string]Cell{}}
		for col, raw := range table[line-1] {
			value := strings.TrimSpace(raw)
			if value == "" {
				continue
			}
			if col >= len(names) || names[col] == "" {
				return nil, fmt.Errorf("baris %d berisi data di kolom tanpa judul", line)
			}
			axis, err := excelize.CoordinatesToCellName(col+1, line)
			if err != nil {
				return nil, errNotExcel
			}
			kind, err := f.GetCellType(dataSheet, axis)
			if err != nil {
				return nil, errNotExcel
			}
			// Sel angka biasanya tanpa penanda tipe.
			number := (kind == excelize.CellTypeUnset || kind == excelize.CellTypeNumber) && isDecimal(value)
			cell := Cell{Text: value, Number: number, Problem: errorProblem(value)}
			if number {
				cell.Problem = formatProblem(f, axis)
			}
			row.Cells[names[col]] = cell
		}
		if len(row.Cells) == 0 {
			continue
		}
		rows = append(rows, row)
		if len(rows) > maxRows {
			return nil, errors.New("lebih dari 2.000 baris; pecah menjadi beberapa berkas")
		}
	}
	return rows, nil
}
