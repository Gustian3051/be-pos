package httpx

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text memangkas spasi lalu memeriksa teks wajib dengan panjang maksimum.
func Text(field, value string, max int) (string, error) {
	value = strings.TrimSpace(value)
	if n := utf8.RuneCountInString(value); n < 1 || n > max {
		return "", Invalid(field, fmt.Sprintf("wajib 1 sampai %d karakter", max))
	}
	if strings.ContainsFunc(value, unicode.IsControl) {
		return "", Invalid(field, "mengandung karakter kontrol")
	}
	return value, nil
}

// OptionalText mengizinkan kosong.
func OptionalText(field, value string, max int) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", nil
	}
	return Text(field, value, max)
}
