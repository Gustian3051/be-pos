package admin

type UserInput struct {
	RoleID   string `json:"role_id"`
	Username string `json:"username"`
	FullName string `json:"full_name"`
	Password string `json:"password"`
}

type UserUpdate struct {
	RoleID   string `json:"role_id"`
	FullName string `json:"full_name"`
	Status   string `json:"status"`
	Version  int64  `json:"version"`
}

type StoreInput struct {
	Name                         string `json:"name" binding:"required,max=150"`
	BusinessType                 string `json:"business_type" binding:"required,oneof=grocery cafe_restaurant pharmacy building_materials furniture workshop_spareparts"`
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
