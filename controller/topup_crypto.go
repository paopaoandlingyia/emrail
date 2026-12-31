package controller

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cryptopay"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/thanhpk/randstr"
	"gorm.io/gorm"
)

func isCryptoTopUpEnabled(cfg setting.CryptoPaymentConfig) bool {
	return cfg.Enabled && len(cfg.Networks()) > 0 && operation_setting.IsPaymentComplianceConfirmed()
}

func GetCryptoPaymentConfig(c *gin.Context) {
	cfg, err := setting.GetCryptoPaymentConfig()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	keySet := cfg.TRONAPIKey != ""
	rpcSet := cfg.BSCRPCURL != ""
	cfg.TRONAPIKey = ""
	cfg.BSCRPCURL = ""
	common.ApiSuccess(c, gin.H{"config": cfg, "api_key_set": keySet, "bsc_rpc_set": rpcSet})
}

func SaveCryptoPaymentConfig(c *gin.Context) {
	var cfg setting.CryptoPaymentConfig
	if err := common.DecodeJson(c.Request.Body, &cfg); err != nil {
		common.ApiError(c, err)
		return
	}
	cfg.TRONAddress = strings.TrimSpace(cfg.TRONAddress)
	cfg.TRONAPIKey = strings.TrimSpace(cfg.TRONAPIKey)
	cfg.BSCAddress = strings.TrimSpace(cfg.BSCAddress)
	cfg.BSCRPCURL = strings.TrimSpace(cfg.BSCRPCURL)
	if cfg.TRONAPIKey == "" || cfg.BSCRPCURL == "" {
		previous, err := setting.GetCryptoPaymentConfig()
		if err != nil {
			common.ApiError(c, err)
			return
		}
		// GET deliberately omits the query API credential; an unchanged blank
		// password field preserves it, as with existing payment settings.
		if cfg.TRONAPIKey == "" {
			cfg.TRONAPIKey = previous.TRONAPIKey
		}
		if cfg.BSCRPCURL == "" {
			cfg.BSCRPCURL = previous.BSCRPCURL
		}
	}
	if err := cfg.Validate(); err != nil {
		common.ApiError(c, err)
		return
	}
	if cfg.TRONAddress != "" {
		if _, err := cryptopay.TRONAddressBytes(cfg.TRONAddress); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if cfg.Enabled && len(cfg.Networks()) == 0 {
		common.ApiErrorMsg(c, "Configure at least one USDT payment network")
		return
	}
	if cfg.Enabled && !operation_setting.IsPaymentComplianceConfirmed() {
		common.ApiErrorMsg(c, "Complete the existing payment compliance confirmation first")
		return
	}
	if cfg.TRONAddress != "" && cfg.TRONAPIKey != "" {
		if _, err := model.EnsureCryptoWallet(cryptopay.TRON, cryptopay.USDT, cfg.TRONAddress); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if cfg.BSCAddress != "" {
		address, err := cryptopay.BSCAddress(cfg.BSCAddress)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		cfg.BSCAddress = address
		if cfg.BSCRPCURL != "" {
			if _, err := model.EnsureCryptoWallet(cryptopay.BSC, cryptopay.USDT, address); err != nil {
				common.ApiError(c, err)
				return
			}
		}
	}
	raw, err := common.Marshal(cfg)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.UpdateOptionsBulk(map[string]string{setting.CryptoPaymentConfigKey: string(raw)}); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

// The nominal price excludes the identifying suffix (< 0.1 USDT). Quota is
// snapshotted before checkout; changing settings cannot change an existing order.
func cryptoTopUpPrice(amount int64, userID int, cfg setting.CryptoPaymentConfig) (int, int64, error) {
	if err := cfg.Validate(); err != nil {
		return 0, 0, err
	}
	quantity, err := parseTopUpQuantity(amount)
	if err != nil {
		return 0, 0, err
	}
	if err := model.ValidateTopUpQuotaCapacity(userID, quantity.quota); err != nil {
		return 0, 0, err
	}
	dollars := quantity.units
	if dollars.LessThan(decimal.NewFromInt(cfg.MinTopUp)) {
		return 0, 0, fmt.Errorf("minimum top-up is %d", cfg.MinTopUp)
	}
	group, err := model.GetUserGroup(userID, true)
	if err != nil {
		return 0, 0, err
	}
	ratio := common.GetTopupGroupRatio(group)
	if ratio <= 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
		return 0, 0, fmt.Errorf("invalid top-up group ratio")
	}
	price, err := decimal.NewFromString(cfg.UnitPrice)
	if err != nil {
		return 0, 0, err
	}
	price = dollars.Mul(price).Mul(decimal.NewFromFloat(ratio))
	if discount, ok := operation_setting.GetPaymentSetting().AmountDiscount[int(amount)]; ok {
		if discount <= 0 || discount > 1 || math.IsNaN(discount) {
			return 0, 0, fmt.Errorf("invalid top-up discount")
		}
		price = price.Mul(decimal.NewFromFloat(discount))
	}
	price = price.Round(2)
	if !price.IsPositive() || price.GreaterThan(decimal.NewFromInt(1000000)) {
		return 0, 0, fmt.Errorf("payment must be greater than zero and at most 1000000 USDT")
	}
	return quantity.quota, price.Shift(6).IntPart(), nil
}

func RequestCryptoAmount(c *gin.Context) {
	var req AmountRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, err)
		return
	}
	cfg, err := setting.GetCryptoPaymentConfig()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	_, units, err := cryptoTopUpPrice(req.Amount, c.GetInt("id"), cfg)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, decimal.NewFromInt(units).Shift(-6).StringFixed(2))
}

func RequestCryptoPay(c *gin.Context) {
	cfg, err := setting.GetCryptoPaymentConfig()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !isCryptoTopUpEnabled(cfg) {
		common.ApiErrorMsg(c, "USDT payments are disabled")
		return
	}
	var req struct {
		Amount  int64  `json:"amount"`
		Network string `json:"network"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, err)
		return
	}
	if !slices.Contains(cfg.Networks(), req.Network) {
		common.ApiErrorMsg(c, "Select an available USDT payment network")
		return
	}
	address := cfg.TRONAddress
	if req.Network == cryptopay.BSC {
		address = cfg.BSCAddress
	}
	quota, base, err := cryptoTopUpPrice(req.Amount, c.GetInt("id"), cfg)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	wallet, err := model.EnsureCryptoWallet(req.Network, cryptopay.USDT, address)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	topup := &model.TopUp{UserId: c.GetInt("id"), TradeNo: "crypto-" + randstr.Hex(32), Amount: req.Amount, PaymentMethod: model.PaymentProviderCrypto, PaymentProvider: model.PaymentProviderCrypto, CreateTime: common.GetTimestamp(), Status: common.TopUpStatusPending}
	order, err := model.CreateCryptoPaymentOrder(wallet.ID, topup, quota, base, cfg.OrderMinutes)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, cryptoOrderResponse(order, wallet, topup.Status))
}

func cryptoOrderResponse(order *model.CryptoPaymentOrder, wallet *model.CryptoWallet, status string) gin.H {
	if status == common.TopUpStatusPending && order.ExpiresAt < time.Now().UnixMilli() {
		status = common.TopUpStatusExpired
	}
	precision := int32(3)
	if order.AmountUnits%1000 != 0 {
		precision = 6
	}
	amount := decimal.NewFromInt(order.AmountUnits).Shift(-6)
	response := gin.H{
		"trade_no": order.TradeNo, "network": wallet.Network, "asset": wallet.Asset,
		"address": wallet.Address, "amount": amount.StringFixed(precision),
		"credit_quota": order.CreditQuota, "expires_at": order.ExpiresAt, "status": status,
	}
	if status == common.TopUpStatusPending && wallet.Network == cryptopay.BSC {
		// ERC-681 uses the token contract's 18-decimal units on BNB Smart Chain (56).
		response["payment_uri"] = fmt.Sprintf("ethereum:%s@56/transfer?address=%s&uint256=%s",
			cryptopay.BSCUSDTContract, wallet.Address, amount.Shift(18).StringFixed(0))
	}
	return response
}

func GetCryptoOrder(c *gin.Context) {
	var order model.CryptoPaymentOrder
	err := model.DB.Where("trade_no = ? AND user_id = ?", c.Param("trade_no"), c.GetInt("id")).First(&order).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Order not found"})
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var wallet model.CryptoWallet
	var topup model.TopUp
	if err := model.DB.First(&wallet, order.WalletID).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.DB.Where("trade_no = ?", order.TradeNo).First(&topup).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, cryptoOrderResponse(&order, &wallet, topup.Status))
}

func ListCryptoTransfers(c *gin.Context) {
	page := common.GetPageQuery(c)
	filter := strings.TrimSpace(c.Query("filter"))
	if filter == "" {
		filter = "pending"
	}
	hiddenReasons := []string{model.CryptoReviewDust, model.CryptoReviewIgnored}
	var pendingTotal, ignoredTotal int64
	if err := model.DB.Model(&model.CryptoTransfer{}).Where("trade_no = ? AND review_reason NOT IN ?", "", hiddenReasons).Count(&pendingTotal).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.DB.Model(&model.CryptoTransfer{}).Where("trade_no = ? AND review_reason IN ?", "", hiddenReasons).Count(&ignoredTotal).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	var records []model.CryptoTransfer
	var total int64
	query := model.DB.Model(&model.CryptoTransfer{}).Where("trade_no = ?", "")
	if filter == "ignored" {
		query = query.Where("review_reason IN ?", hiddenReasons)
		total = ignoredTotal
	} else {
		query = query.Where("review_reason NOT IN ?", hiddenReasons)
		total = pendingTotal
	}
	if err := query.Order("id desc").Offset(page.GetStartIdx()).Limit(page.GetPageSize()).Find(&records).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	type transferResponse struct {
		model.CryptoTransfer
		Amount string `json:"amount"`
	}
	items := make([]transferResponse, 0, len(records))
	for _, record := range records {
		amount := decimal.NewFromInt(record.AmountUnits).Shift(-6).StringFixed(6)
		if record.Network == cryptopay.BSC {
			raw, err := decimal.NewFromString(record.RawAmount)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			amount = raw.Shift(-18).String()
		}
		items = append(items, transferResponse{CryptoTransfer: record, Amount: amount})
	}
	common.ApiSuccess(c, gin.H{
		"items":         items,
		"total":         total,
		"pending_total": pendingTotal,
		"ignored_total": ignoredTotal,
	})
}

func ReconcileCryptoTransfer(c *gin.Context) {
	var req struct {
		TransferID int64  `json:"transfer_id"`
		TradeNo    string `json:"trade_no"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, err)
		return
	}
	if req.TransferID <= 0 || strings.TrimSpace(req.TradeNo) == "" {
		common.ApiErrorMsg(c, "Confirmed transfer and order number are required")
		return
	}
	if _, err := model.SettleCryptoTransfer(req.TransferID, req.TradeNo, c.ClientIP()); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func IgnoreCryptoTransfer(c *gin.Context) {
	var req struct {
		TransferID int64 `json:"transfer_id"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, err)
		return
	}
	if req.TransferID <= 0 {
		common.ApiErrorMsg(c, "Confirmed transfer is required")
		return
	}
	if err := model.IgnoreCryptoTransfer(req.TransferID); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func IgnoreDustCryptoTransfers(c *gin.Context) {
	count, err := model.IgnoreDustCryptoTransfers()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"ignored_count": count})
}
