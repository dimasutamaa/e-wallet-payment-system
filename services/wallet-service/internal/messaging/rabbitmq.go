package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"

	"wallet-service/internal/repositories"
	"wallet-service/internal/services"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	transferCommandQueue = "transaction.transfers"
	transferResultQueue  = "transaction.transfer-results"
	paymentCommandQueue  = "transaction.payments"
	paymentResultQueue   = "transaction.payment-results"
)

type RabbitMQ struct {
	connection    *amqp.Connection
	channel       *amqp.Channel
	publishMu     sync.Mutex
	walletService *services.WalletService
}

func NewRabbitMQ(url string, walletService *services.WalletService) (*RabbitMQ, error) {
	conn, err := amqp.Dial(url)
	if err != nil {
		return nil, err
	}

	ch, err := conn.Channel()
	if err != nil {
		conn.Close()
		return nil, err
	}

	r := &RabbitMQ{
		connection:    conn,
		channel:       ch,
		walletService: walletService,
	}

	for _, queue := range []string{
		transferCommandQueue,
		transferResultQueue,
		paymentCommandQueue,
		paymentResultQueue,
	} {
		if _, err = ch.QueueDeclare(queue, true, false, false, false, nil); err != nil {
			r.Close()
			return nil, err
		}
	}

	return r, nil
}

func (r *RabbitMQ) ConsumeTransferCommands() error {
	channel, err := r.connection.Channel()
	if err != nil {
		return err
	}
	defer channel.Close()
	// Process one message at a time
	if err := channel.Qos(1, 0, false); err != nil {
		return err
	}

	messages, err := channel.Consume(
		transferCommandQueue,
		"",
		false, // Manual acknowledgment
		false,
		false,
		false,
		nil,
	)
	if err != nil {
		return err
	}

	for message := range messages {
		var transfer TransferMessage

		if err := json.Unmarshal(message.Body, &transfer); err != nil {
			log.Println("Invalid transfer message:", err)
			message.Nack(false, false)
			continue
		}

		if transfer.TransactionID == "" {
			log.Println("Invalid transfer message: missing transaction ID")
			message.Nack(false, false)
			continue
		}

		result, err := r.processTransfer(transfer)
		if err != nil {
			log.Println("Transfer processing failed:", err)
			message.Nack(false, true)
			continue
		}

		if err := r.publishTransferResult(context.Background(), result); err != nil {
			log.Println("Failed to publish transfer result:", err)
			message.Nack(false, true)
			continue
		}

		message.Ack(false)
	}

	return fmt.Errorf("transfer consumer stopped")
}

func (r *RabbitMQ) processTransfer(message TransferMessage) (TransferResult, error) {
	transfer, err := r.walletService.Transfer(
		message.TransactionID,
		message.FromUserID,
		message.ToUserID,
		message.Amount,
	)

	switch {
	case errors.Is(err, services.ErrSameWallet), errors.Is(err, services.ErrTransferDetails):
		return TransferResult{
			TransactionID: message.TransactionID,
			Status:        "FAILED",
			ErrorCode:     "INVALID_REQUEST",
			Error:         err.Error(),
		}, nil
	case errors.Is(err, repositories.ErrTransferIDConflict):
		return TransferResult{
			TransactionID: message.TransactionID,
			Status:        "FAILED",
			ErrorCode:     "TRANSACTION_ID_CONFLICT",
			Error:         err.Error(),
		}, nil
	}

	if err != nil {
		return TransferResult{}, err
	}

	var result TransferResult
	result.TransactionID = transfer.TransactionID
	result.Status = transfer.Status
	if transfer.ErrorCode != nil {
		result.ErrorCode = *transfer.ErrorCode
	}
	if transfer.Error != nil {
		result.Error = *transfer.Error
	}

	return result, nil
}

func (r *RabbitMQ) publishTransferResult(ctx context.Context, result TransferResult) error {
	body, err := json.Marshal(result)
	if err != nil {
		return err
	}

	r.publishMu.Lock()
	defer r.publishMu.Unlock()
	return r.channel.PublishWithContext(
		ctx,
		"",
		transferResultQueue,
		false,
		false,
		amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			MessageId:    result.TransactionID,
			Body:         body,
		},
	)
}

func (r *RabbitMQ) ConsumePaymentCommands() error {
	channel, err := r.connection.Channel()
	if err != nil {
		return err
	}
	defer channel.Close()
	if err := channel.Qos(1, 0, false); err != nil {
		return err
	}

	messages, err := channel.Consume(paymentCommandQueue, "", false, false, false, false, nil)
	if err != nil {
		return err
	}
	for message := range messages {
		var paymentMessage PaymentMessage

		if err := json.Unmarshal(message.Body, &paymentMessage); err != nil {
			log.Println("Invalid payment message:", err)
			message.Nack(false, false)
			continue
		}

		if paymentMessage.TransactionID == "" {
			log.Println("Invalid payment message: missing transaction ID")
			message.Nack(false, false)
			continue
		}

		result, err := r.processPayment(paymentMessage)
		if err != nil {
			log.Println("Payment processing failed:", err)
			message.Nack(false, true)
			continue
		}

		if err := r.publishPaymentResult(context.Background(), result); err != nil {
			log.Println("Failed to publish payment result:", err)
			message.Nack(false, true)
			continue
		}

		if err := message.Ack(false); err != nil {
			log.Println("Failed to acknowledge payment:", err)
		}
	}
	return fmt.Errorf("payment consumer stopped")
}

func (r *RabbitMQ) processPayment(paymentMessage PaymentMessage) (PaymentResult, error) {
	payment, err := r.walletService.ProcessPayment(
		paymentMessage.TransactionID,
		paymentMessage.UserID,
		paymentMessage.Amount,
		paymentMessage.ExpiresAt,
	)

	switch {
	case errors.Is(err, repositories.ErrPaymentIDConflict):
		return PaymentResult{
			TransactionID: paymentMessage.TransactionID,
			Status:        "FAILED",
			ErrorCode:     "TRANSACTION_ID_CONFLICT",
			Error:         err.Error(),
		}, nil
	case errors.Is(err, services.ErrPaymentDetails):
		return PaymentResult{
			TransactionID: paymentMessage.TransactionID,
			Status:        "FAILED",
			ErrorCode:     "INVALID_REQUEST",
			Error:         "Payment details are invalid",
		}, nil
	}

	if err != nil {
		return PaymentResult{}, err
	}

	var result PaymentResult
	result.TransactionID = payment.TransactionID
	result.Status = payment.Status
	if payment.ErrorCode != nil {
		result.ErrorCode = *payment.ErrorCode
	}
	if payment.Error != nil {
		result.Error = *payment.Error
	}
	if payment.NewBalance != nil {
		result.NewBalance = *payment.NewBalance
	}

	return result, nil
}

func (r *RabbitMQ) publishPaymentResult(ctx context.Context, result PaymentResult) error {
	body, err := json.Marshal(result)
	if err != nil {
		return err
	}

	r.publishMu.Lock()
	defer r.publishMu.Unlock()
	return r.channel.PublishWithContext(
		ctx,
		"",
		paymentResultQueue,
		false,
		false,
		amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			MessageId:    result.TransactionID,
			Body:         body,
		},
	)
}

func (r *RabbitMQ) Close() {
	r.channel.Close()
	r.connection.Close()
}
