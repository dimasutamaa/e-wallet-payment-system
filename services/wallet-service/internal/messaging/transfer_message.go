package messaging

import "time"

type TransferMessage struct {
	TransactionID string `json:"transactionID"`
	FromUserID    string `json:"fromUserID"`
	ToUserID      string `json:"toUserID"`
	Amount        int64  `json:"amount"`
}

type TransferResult struct {
	TransactionID string `json:"transactionID"`
	Status        string `json:"status"`
	ErrorCode     string `json:"errorCode,omitempty"`
	Error         string `json:"error,omitempty"`
}

type PaymentMessage struct {
	TransactionID string    `json:"transactionID"`
	UserID        string    `json:"userID"`
	Amount        int64     `json:"amount"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

type PaymentResult struct {
	TransactionID string `json:"transactionID"`
	Status        string `json:"status"`
	ErrorCode     string `json:"errorCode,omitempty"`
	Error         string `json:"error,omitempty"`
	NewBalance    int64  `json:"newBalance"`
}
