package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"transaction-service/internal/client"
	"transaction-service/internal/dto"
	"transaction-service/internal/repositories"
	"transaction-service/internal/services"

	"github.com/gin-gonic/gin"
)

type TransactionHandler struct {
	transactionService *services.TransactionService
}

func NewTransactionHandler(transactionService *services.TransactionService) *TransactionHandler {
	return &TransactionHandler{transactionService: transactionService}
}

// POST /transactions/topup
func (h *TransactionHandler) Topup(c *gin.Context) {
	userID := c.GetHeader("X-User-ID")
	if userID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing required header: X-User-ID"})
		return
	}

	var request dto.TopUpRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := h.transactionService.Topup(userID, request.Amount)
	if err != nil {
		switch {
		case errors.Is(err, client.ErrWalletServiceUnavailable):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Wallet service unavailable"})
		case errors.Is(err, client.ErrWalletService):
			c.JSON(http.StatusBadGateway, gin.H{"error": "Wallet service error"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Unexpected error occured"})
		}
		return
	}

	c.JSON(http.StatusOK, result)
}

// POST /transactions/transfer
func (h *TransactionHandler) Transfer(c *gin.Context) {
	fromUserID := c.GetHeader("X-User-ID")
	if fromUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing required header: X-User-ID"})
		return
	}

	var request dto.TransferRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := h.transactionService.Transfer(c.Request.Context(), fromUserID, request.ToUserID, request.Amount)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrSelfTransfer):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, services.ErrTransferPublish):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Transfer could not be queued"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Unexpected error occured"})
		}
		return
	}

	c.JSON(http.StatusAccepted, result)
}

// POST /transactions/pay
func (h *TransactionHandler) CreatePaymentRequest(c *gin.Context) {
	userID := c.GetHeader("X-User-ID")
	if userID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing required header: X-User-ID"})
		return
	}

	var request dto.PayRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := h.transactionService.CreatePaymentRequest(userID, request)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not create payment request"})
		return
	}

	c.JSON(http.StatusCreated, result)
}

// POST /transactions/pay/:transactionID
func (h *TransactionHandler) Pay(c *gin.Context) {
	userID := c.GetHeader("X-User-ID")
	if userID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing required header: X-User-ID"})
		return
	}

	result, err := h.transactionService.Pay(c.Request.Context(), userID, c.Param("transactionID"))
	if err != nil {
		switch {
		case errors.Is(err, repositories.ErrTransactionNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "Payment request not found"})
		case errors.Is(err, repositories.ErrPaymentForbidden):
			c.JSON(http.StatusForbidden, gin.H{"error": "Payment request belongs to another user"})
		case errors.Is(err, repositories.ErrPaymentExpired):
			c.JSON(http.StatusGone, gin.H{"error": "Payment request has expired"})
		case errors.Is(err, repositories.ErrPaymentAlreadyProcessed):
			c.JSON(http.StatusConflict, gin.H{"error": "Payment request is already being processed or completed"})
		case errors.Is(err, services.ErrInsufficientFunds):
			c.JSON(http.StatusPaymentRequired, gin.H{"error": "Insufficient wallet balance"})
		case errors.Is(err, services.ErrPaymentQueue):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Payment could not be queued"})
		case errors.Is(err, services.ErrPaymentFailed):
			c.JSON(http.StatusBadGateway, gin.H{"error": "Wallet service could not process payment"})
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			c.JSON(http.StatusGatewayTimeout, gin.H{"error": "Timed out waiting for wallet payment result"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Unexpected error occurred"})
		}
		return
	}

	c.JSON(http.StatusOK, result)
}

// GET /transactions/pay/:transactionID
func (h *TransactionHandler) GetPaymentRequest(c *gin.Context) {
	userID := c.GetHeader("X-User-ID")
	if userID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing required header: X-User-ID"})
		return
	}

	result, err := h.transactionService.GetPaymentRequest(userID, c.Param("transactionID"))
	if err != nil {
		switch {
		case errors.Is(err, repositories.ErrTransactionNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "Payment request not found"})
		case errors.Is(err, repositories.ErrPaymentForbidden):
			c.JSON(http.StatusForbidden, gin.H{"error": "Payment request belongs to another user"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Unexpected error occurred"})
		}
		return
	}
	c.JSON(http.StatusOK, result)
}

// GET /transactions/history
func (h *TransactionHandler) GetTransactionHistory(c *gin.Context) {
	userID := c.GetHeader("X-User-ID")
	if userID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing required header: X-User-ID"})
		return
	}

	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "page must be a positive integer"})
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "10"))
	if err != nil || limit < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be a positive integer"})
		return
	}

	result, err := h.transactionService.GetTransactionHistory(userID, page, limit)
	if err != nil {
		log.Println("[ERROR] " + err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not retrieve transaction history"})
		return
	}
	c.JSON(http.StatusOK, result)
}
