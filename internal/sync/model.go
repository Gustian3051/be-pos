package sync

import "encoding/json"

type Operation struct {
	ID             string          `json:"id" binding:"required,uuid"`
	DeviceSequence int64           `json:"device_sequence" binding:"required,gt=0"`
	Type           string          `json:"type" binding:"required,oneof=sale.create inventory.adjust"`
	Payload        json.RawMessage `json:"payload" binding:"required"`
}
type PushInput struct {
	Operations []Operation `json:"operations" binding:"required,min=1,max=100,dive"`
}
type OperationResult struct {
	ID             string `json:"id"`
	DeviceSequence int64  `json:"device_sequence"`
	Status         string `json:"status"`
	Replayed       bool   `json:"replayed"`
	Data           any    `json:"data,omitempty"`
	ErrorCode      string `json:"error_code,omitempty"`
	Message        string `json:"message,omitempty"`
}
