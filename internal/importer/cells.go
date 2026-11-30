package importer

import (
	"regexp"
	"slices"
	"strings"

	"github.com/xuri/excelize/v2"
)

var (
	errorValues = []string{"#N/A", "#REF!", "#VALUE!", "#DIV/0!", "#NAME?", "#NUM!", "#NULL!", "#SPILL!", "#CALC!"}
	// 8,99887E+12 atau 1.23e5: tampilan Excel yang tersalin sebagai teks.
	scientificText = regexp.MustCompile(`^\d+([.,]\d+)?[eE]\+\d+$|^\d+[.,]\d+[eE]\d+$`)
	// Bagian format yang bukan penanda: teks berkutip, [..], \x, _x dan *x.
	formatNoise = regexp.MustCompile(`"[^"]*"|\[[^\]]*\]|[\\_*].`)
)

// formatProblem menolak angka yang ditampilkan sebagai tanggal atau persen:
// "1/2" yang diubah Excel menjadi tanggal tersimpan sebagai puluhan ribu.
func formatProblem(f *excelize.File, axis string) string {
	id, err := f.GetCellStyle(dataSheet, axis)
	if err != nil || id == 0 {
		return ""
	}
	style, err := f.GetStyle(id)
	if err != nil || style == nil {
		return ""
	}
	date := "sel berformat tanggal atau jam; ubah formatnya menjadi angka atau teks lalu ketik ulang"
	percent := "sel berformat persen; ubah formatnya menjadi angka"
	if style.CustomNumFmt != nil {
		code := strings.ToLower(formatNoise.ReplaceAllString(*style.CustomNumFmt, ""))
		switch {
		case strings.Contains(code, "%"):
			return percent
		case code != "general" && strings.ContainsAny(code, "ymdhs"):
			return date
		}
		return ""
	}
	switch n := style.NumFmt; {
	case n == 9 || n == 10:
		return percent
	case n >= 14 && n <= 22, n >= 27 && n <= 36, n >= 45 && n <= 47, n >= 50 && n <= 58:
		return date
	}
	return ""
}

func errorProblem(value string) string {
	if slices.Contains(errorValues, value) {
		return "berisi galat rumus " + value
	}
	return ""
}
