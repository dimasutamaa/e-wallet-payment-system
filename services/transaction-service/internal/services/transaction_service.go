package services

import (
	"context"
	"errors"
	"time"
	"transaction-service/internal/client"
	"transaction-service/internal/dto"
	"transaction-service/internal/messaging"
	"transaction-service/internal/models"
	"transaction-service/internal/repositories"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type TransactionService struct {
	trxRepository *repositories.TransactionRepository
	walletClient  *client.WalletClient
	rabbitMQ      *messaging.RabbitMQ
}

func NewTransactionService(trxRepo *repositories.TransactionRepository, walletClient *client.WalletClient, rabbitMQ *messaging.RabbitMQ) *TransactionService {
	return &TransactionService{trxRepository: trxRepo, walletClient: walletClient, rabbitMQ: rabbitMQ}
}

func (s *TransactionService) Topup(userID string, amount int64) (any, error) {
	newBalance, err := s.walletClient.Credit(userID, amount)
	if err != nil {
		return nil, err
	}

	transaction := &models.Transaction{
		ID:     uuid.NewString(),
		UserID: userID,
		Amount: amount,
		Type:   "TOPUP",
		Status: "SUCCESS",
	}

	if err := s.trxRepository.Create(transaction); err != nil {
		return nil, err
	}

	return map[string]any{
		"transactionID": transaction.ID,
		"message":       "Top-up successful",
		"newBalance":    newBalance,
	}, nil
}

func (s *TransactionService) Transfer(ctx context.Context, fromUserID, toUserID string, amount int64) (*dto.TransferResponse, error) {
	if fromUserID == toUserID {
		return nil, ErrSelfTransfer
	}

	transaction := &models.Transaction{
		ID:       uuid.NewString(),
		UserID:   fromUserID,
		ToUserID: &toUserID,
		Amount:   amount,
		Type:     "TRANSFER",
		Status:   "PENDING",
	}
	if err := s.trxRepository.Create(transaction); err != nil {
		return nil, err
	}

	message := messaging.TransferMessage{
		TransactionID: transaction.ID,
		FromUserID:    fromUserID,
		ToUserID:      toUserID,
		Amount:        amount,
	}
	if err := s.rabbitMQ.PublishTransfer(ctx, message); err != nil {
		if updateErr := s.trxRepository.UpdateStatus(transaction.ID, "FAILED", ErrTransferPublish.Error()); updateErr != nil {
			return nil, errors.Join(ErrTransferPublish, err, updateErr)
		}
		return nil, errors.Join(ErrTransferPublish, err)
	}

	return &dto.TransferResponse{
		TransactionID: transaction.ID,
		Status:        "PENDING",
		Message:       "Transfer initiated successfully.",
	}, nil
}

func (s *TransactionService) CreatePaymentRequest(userID string, request dto.PayRequest) (*dto.PaymentRequestResponse, error) {
	expiresAt := time.Now().Add(10 * time.Minute)
	transaction := &models.Transaction{
		ID:          uuid.NewString(),
		UserID:      userID,
		MerchantID:  &request.MerchantID,
		Amount:      request.Amount,
		Type:        "PAYMENT",
		Status:      "REQUESTED",
		Description: &request.Description,
		ExpiresAt:   &expiresAt,
	}
	if err := s.trxRepository.Create(transaction); err != nil {
		return nil, err
	}

	return &dto.PaymentRequestResponse{
		TransactionID: transaction.ID,
		Status:        transaction.Status,
		ExpiresAt:     expiresAt,
		Message:       "Payment request created",
	}, nil
}

func (s *TransactionService) Pay(ctx context.Context, userID, transactionID string) (*dto.PayResponse, error) {
	transaction, err := s.trxRepository.GetByID(transactionID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && transaction.Type != "PAYMENT") {
		return nil, repositories.ErrTransactionNotFound
	}
	if err != nil {
		return nil, err
	}
	if transaction.UserID != userID {
		return nil, repositories.ErrPaymentForbidden
	}
	if err := s.trxRepository.StartPayment(transactionID, userID, time.Now()); err != nil {
		return nil, err
	}

	result, err := s.rabbitMQ.PublishRequestPayment(ctx, messaging.PaymentMessage{
		TransactionID: transaction.ID,
		UserID:        userID,
		Amount:        transaction.Amount,
		ExpiresAt:     *transaction.ExpiresAt,
	})
	if err != nil {
		if errors.Is(err, messaging.ErrPaymentPublish) {
			updateErr := s.trxRepository.UpdatePaymentResult(transactionID, "FAILED", err.Error(), nil)
			if updateErr != nil {
				return nil, errors.Join(err, updateErr)
			}
			return nil, errors.Join(ErrPaymentQueue, err)
		}
		return nil, err
	}

	response := &dto.PayResponse{
		TransactionID: transactionID,
		Status:        result.Status,
		NewBalance:    result.NewBalance,
		Message:       "Payment processed",
	}
	switch result.Status {
	case "SUCCESS":
		response.Message = "Payment successful"
	case "EXPIRED":
		return nil, repositories.ErrPaymentExpired
	case "FAILED":
		if result.ErrorCode == "INSUFFICIENT_FUNDS" {
			return nil, ErrInsufficientFunds
		}
		return nil, ErrPaymentFailed
	default:
		return nil, ErrPaymentFailed
	}
	return response, nil
}

func (s *TransactionService) GetPaymentRequest(userID, transactionID string) (*dto.PaymentRequestResponse, error) {
	transaction, err := s.trxRepository.GetByID(transactionID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && transaction.Type != "PAYMENT") {
		return nil, repositories.ErrTransactionNotFound
	}
	if err != nil {
		return nil, err
	}
	if transaction.UserID != userID {
		return nil, repositories.ErrPaymentForbidden
	}
	if transaction.ExpiresAt == nil {
		return nil, errors.New("payment request is missing its expiry")
	}
	if transaction.Status == "REQUESTED" && !time.Now().Before(*transaction.ExpiresAt) {
		if err := s.trxRepository.UpdatePaymentResult(transactionID, "EXPIRED", "Payment request has expired", nil); err != nil {
			return nil, err
		}
		transaction.Status = "EXPIRED"
	}
	return &dto.PaymentRequestResponse{
		TransactionID: transaction.ID,
		Status:        transaction.Status,
		ExpiresAt:     *transaction.ExpiresAt,
		Message:       "Payment request status",
	}, nil
}

var (
	ErrSelfTransfer      = errors.New("sender and recipient must be different")
	ErrTransferPublish   = errors.New("could not queue transfer")
	ErrPaymentQueue      = errors.New("payment could not be queued")
	ErrPaymentFailed     = errors.New("wallet could not process payment")
	ErrInsufficientFunds = errors.New("insufficient wallet balance")
)
