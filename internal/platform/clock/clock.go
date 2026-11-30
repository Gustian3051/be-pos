// Package clock memisahkan waktu agar bisa diatur dalam tes.
package clock

import "time"

type Clock interface{ Now() time.Time }

type Real struct{}

func (Real) Now() time.Time { return time.Now().UTC() }
