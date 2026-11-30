package sales_test

import (
	"strings"

	"github.com/pos/backend/internal/testkit"
)

func contains(s, sub string) bool { return strings.Contains(s, sub) }

func line(unit, qty string) testkit.Line { return testkit.Line{Unit: unit, Qty: qty} }
