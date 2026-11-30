// Package migrations menanam skema ke dalam binary.
package migrations

import _ "embed"

//go:embed main.sql
var SQL string
