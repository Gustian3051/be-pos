package admin

type UserInput struct {
	RoleID     string  `json:"role_id" binding:"required,uuid"`
	Username   string  `json:"username" binding:"required,min=3,max=80"`
	FullName   string  `json:"full_name" binding:"required,max=150"`
	Password   string  `json:"password" binding:"required,min=12,max=128"`
	EmployeeID *string `json:"employee_id" binding:"omitempty,uuid"`
}
type UserUpdate struct {
	RoleID     string  `json:"role_id" binding:"required,uuid"`
	FullName   string  `json:"full_name" binding:"required,max=150"`
	Status     string  `json:"status" binding:"required,oneof=active inactive locked"`
	Version    int64   `json:"version" binding:"required,gt=0"`
	EmployeeID *string `json:"employee_id" binding:"omitempty,uuid"`
}
type StoreInput struct {
	Name                         string `json:"name" binding:"required,max=150"`
	BusinessType                 string `json:"business_type" binding:"required,oneof=grocery cafe_restaurant pharmacy building_materials"`
	Address                      string `json:"address"`
	Phone                        string `json:"phone"`
	Timezone                     string `json:"timezone" binding:"required"`
	ReceiptFooter                string `json:"receipt_footer"`
	AllowNegativeStock           bool   `json:"allow_negative_stock"`
	RequireDebtApproval          bool   `json:"require_debt_approval"`
	DiscountApprovalThresholdBPS int    `json:"discount_approval_threshold_bps" binding:"gte=0,lte=10000"`
	DebtApprovalThreshold        int64  `json:"debt_approval_threshold" binding:"gte=0"`
	Version                      int64  `json:"version" binding:"required,gt=0"`
}
