package cash

import "errors"

var (
	ErrShiftRequired = errors.New("cashier fund source requires an active shift")
	ErrShiftNotOpen  = errors.New("cash shift is not open for this store")
)
