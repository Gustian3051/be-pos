package validator

import (
	"regexp"
	"strings"
)

var skuPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func Required(value string) bool   { return strings.TrimSpace(value) != "" }
func SKU(value string) bool        { return skuPattern.MatchString(value) }
func Positive(value int64) bool    { return value > 0 }
func NonNegative(value int64) bool { return value >= 0 }
func OneOf(value string, allowed ...string) bool {
	for _, item := range allowed {
		if value == item {
			return true
		}
	}
	return false
}
