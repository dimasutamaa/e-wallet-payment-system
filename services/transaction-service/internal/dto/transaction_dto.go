package dto

import "time"

type TopUpRequest struct {
	Amount int64 `json:"amount" binding:"required,min=10000"`
}

type TransferRequest struct {
	ToUserID string `json:"toUserID" binding:"required,uuid"`
	Amount   int64  `json:"amount" binding:"required,min=1"`
}

type TransferResponse struct {
	TransactionID string `json:"transactionID"`
	Status        string `json:"status"`
	Message       string `json:"message"`
}

type PayRequest struct {
	MerchantID  string `json:"merchantID" binding:"required,max=128"`
	Amount      int64  `json:"amount" binding:"required,min=1"`
	Description string `json:"description" binding:"required,max=500"`
}

type PaymentRequestResponse struct {
	TransactionID string    `json:"transactionID"`
	Status        string    `json:"status"`
	ExpiresAt     time.Time `json:"expiresAt"`
	Message       string    `json:"message"`
}

type PayResponse struct {
	TransactionID string `json:"transactionID"`
	Status        string `json:"status"`
	Message       string `json:"message"`
	NewBalance    int64  `json:"newBalance,omitempty"`
}
