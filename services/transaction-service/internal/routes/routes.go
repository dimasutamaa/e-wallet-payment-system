package routes

import (
	"transaction-service/internal/handlers"

	"github.com/gin-gonic/gin"
)

func SetupRouter(router *gin.Engine, transactionHandler *handlers.TransactionHandler) {
	api := router.Group("/transactions")
	{
		api.POST("/topup", transactionHandler.Topup)
		api.POST("/transfer", transactionHandler.Transfer)
		api.POST("/pay", transactionHandler.CreatePaymentRequest)
		api.POST("/pay/:transactionID", transactionHandler.Pay)
		api.GET("/pay/:transactionID", transactionHandler.GetPaymentRequest)
		api.GET("/history", transactionHandler.GetTransactionHistory)
	}
}
