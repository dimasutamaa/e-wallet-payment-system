package repositories

import (
	"errors"
	"time"
	"transaction-service/internal/models"

	"gorm.io/gorm"
)

type TransactionRepository struct {
	db *gorm.DB
}

func NewTransactionRepository(db *gorm.DB) *TransactionRepository {
	return &TransactionRepository{db: db}
}

func (r *TransactionRepository) Create(transaction *models.Transaction) error {
	return r.db.Create(transaction).Error
}

func (r *TransactionRepository) UpdateStatus(trxID, status, msg string) error {
	result := r.db.Model(&models.Transaction{}).
		Where("id = ?", trxID).
		Updates(map[string]interface{}{
			"status":      status,
			"description": msg,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *TransactionRepository) GetByID(trxID string) (*models.Transaction, error) {
	var transaction models.Transaction
	if err := r.db.First(&transaction, "id = ?", trxID).Error; err != nil {
		return nil, err
	}
	return &transaction, nil
}

func (r *TransactionRepository) StartPayment(trxID, userID string, now time.Time) error {
	result := r.db.Model(&models.Transaction{}).
		Where("id = ? AND user_id = ? AND type = ? AND status = ? AND expires_at > ?", trxID, userID, "PAYMENT", "REQUESTED", now).
		Update("status", "PENDING")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}

	transaction, err := r.GetByID(trxID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && transaction.Type != "PAYMENT") {
		return ErrTransactionNotFound
	}
	if err != nil {
		return err
	}
	if transaction.UserID != userID {
		return ErrPaymentForbidden
	}
	if transaction.Status == "EXPIRED" {
		return ErrPaymentExpired
	}
	if transaction.Status != "REQUESTED" {
		return ErrPaymentAlreadyProcessed
	}
	if transaction.ExpiresAt == nil || !now.Before(*transaction.ExpiresAt) {
		if err := r.db.Model(&models.Transaction{}).
			Where("id = ? AND status = ?", trxID, "REQUESTED").
			Update("status", "EXPIRED").Error; err != nil {
			return err
		}
		return ErrPaymentExpired
	}
	return ErrPaymentAlreadyProcessed
}

func (r *TransactionRepository) UpdatePaymentResult(trxID, status, description string, paidAt *time.Time) error {
	result := r.db.Model(&models.Transaction{}).
		Where("id = ? AND type = ?", trxID, "PAYMENT").
		Updates(map[string]interface{}{
			"status":      status,
			"description": description,
			"paid_at":     paidAt,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

var (
	ErrTransactionNotFound     = errors.New("payment request not found")
	ErrPaymentForbidden        = errors.New("payment request belongs to another user")
	ErrPaymentExpired          = errors.New("payment request has expired")
	ErrPaymentAlreadyProcessed = errors.New("payment request is already being processed or completed")
)
