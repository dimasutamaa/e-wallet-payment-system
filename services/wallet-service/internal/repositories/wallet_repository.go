package repositories

import (
	"errors"
	"sort"
	"time"
	"wallet-service/internal/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type WalletRepository struct {
	db *gorm.DB
}

func NewWalletRepository(db *gorm.DB) *WalletRepository {
	return &WalletRepository{db: db}
}

func (r *WalletRepository) Create(wallet *models.Wallet) (*models.Wallet, error) {
	if err := r.db.Create(wallet).Error; err != nil {
		return nil, err
	}
	return wallet, nil
}

func (r *WalletRepository) FindByUserID(userID string) (*models.Wallet, error) {
	var wallet models.Wallet
	if err := r.db.First(&wallet, "user_id = ?", userID).Error; err != nil {
		return nil, err
	}
	return &wallet, nil
}

func (r *WalletRepository) Credit(userID string, amount int64) (int64, error) {
	var wallet models.Wallet

	result := r.db.Clauses(
		clause.Returning{},
		clause.Locking{Strength: "UPDATE"},
	).Model(&wallet).
		Where("user_id = ?", userID).
		Update("balance", gorm.Expr("balance + ?", amount))

	if result.Error != nil {
		return 0, result.Error
	}
	if result.RowsAffected == 0 {
		return 0, gorm.ErrRecordNotFound
	}

	return wallet.Balance, nil
}

func (r *WalletRepository) Transfer(transactionID, fromUserID, toUserID string, amount int64) (*models.WalletTransfer, error) {
	var transfer models.WalletTransfer
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var existing models.WalletTransfer
		err := tx.First(&existing, "transaction_id = ?", transactionID).Error
		if err == nil {
			if existing.FromUserID != fromUserID || existing.ToUserID != toUserID || existing.Amount != amount {
				return ErrTransferIDConflict
			}
			transfer = existing
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		transfer = models.WalletTransfer{
			TransactionID: transactionID,
			FromUserID:    fromUserID,
			ToUserID:      toUserID,
			Amount:        amount,
			Status:        "SUCCESS",
		}

		walletIDs := []string{fromUserID, toUserID}
		sort.Strings(walletIDs)
		var wallets []models.Wallet
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id IN ?", walletIDs).
			Order("user_id").
			Find(&wallets).Error; err != nil {
			return err
		}
		if len(wallets) != 2 {
			setTransferFailure(&transfer, "WALLET_NOT_FOUND", "Wallet not found")
			return tx.Create(&transfer).Error
		}

		debit := tx.Model(&models.Wallet{}).
			Where("user_id = ? AND balance >= ?", fromUserID, amount).
			UpdateColumn("balance", gorm.Expr("balance - ?", amount))
		if debit.Error != nil {
			return debit.Error
		}
		if debit.RowsAffected == 0 {
			setTransferFailure(&transfer, "INSUFFICIENT_FUNDS", "Insufficient wallet balance")
			return tx.Create(&transfer).Error
		}

		credit := tx.Model(&models.Wallet{}).
			Where("user_id = ?", toUserID).
			UpdateColumn("balance", gorm.Expr("balance + ?", amount))
		if credit.Error != nil {
			return credit.Error
		}

		return tx.Create(&transfer).Error
	})
	return &transfer, err
}

func (r *WalletRepository) ProcessPayment(transactionID, userID string, amount int64, expiresAt time.Time) (*models.WalletPayment, error) {
	var payment models.WalletPayment
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var existing models.WalletPayment
		err := tx.First(&existing, "transaction_id = ?", transactionID).Error
		if err == nil {
			if existing.UserID != userID || existing.Amount != amount {
				return ErrPaymentIDConflict
			}
			payment = existing
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		payment = models.WalletPayment{
			TransactionID: transactionID,
			UserID:        userID,
			Amount:        amount,
			Status:        "SUCCESS",
		}
		if !time.Now().Before(expiresAt) {
			setPaymentFailure(&payment, "EXPIRED", "PAYMENT_EXPIRED", "Payment request has expired")
			return tx.Create(&payment).Error
		}

		var wallet models.Wallet
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&wallet, "user_id = ?", userID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			setPaymentFailure(&payment, "FAILED", "WALLET_NOT_FOUND", "Wallet not found")
			return tx.Create(&payment).Error
		}
		if err != nil {
			return err
		}

		if wallet.Balance < amount {
			setPaymentFailure(&payment, "FAILED", "INSUFFICIENT_FUNDS", "Insufficient wallet balance")
			return tx.Create(&payment).Error
		}

		wallet.Balance -= amount
		if err := tx.Model(&wallet).UpdateColumn("balance", wallet.Balance).Error; err != nil {
			return err
		}
		payment.NewBalance = &wallet.Balance
		return tx.Create(&payment).Error
	})
	return &payment, err
}

func setTransferFailure(transfer *models.WalletTransfer, errorCode, message string) {
	transfer.Status = "FAILED"
	transfer.ErrorCode = &errorCode
	transfer.Error = &message
}

func setPaymentFailure(payment *models.WalletPayment, status, errorCode, message string) {
	payment.Status = status
	payment.ErrorCode = &errorCode
	payment.Error = &message
}

var (
	ErrTransferIDConflict = errors.New("transaction ID already used for a different transfer")
	ErrPaymentIDConflict  = errors.New("transaction ID already used for a different payment")
)
