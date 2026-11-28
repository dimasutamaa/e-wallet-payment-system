package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"
	"transaction-service/internal/repositories"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	transferCommandQueue = "transaction.transfers"
	transferResultQueue  = "transaction.transfer-results"
	paymentCommandQueue  = "transaction.payments"
	paymentResultQueue   = "transaction.payment-results"
)

type RabbitMQ struct {
	connection *amqp.Connection
	channel    *amqp.Channel
	repository *repositories.TransactionRepository

	publishMu sync.Mutex

	paymentResultChannelsMu sync.Mutex
	paymentResultChannels   map[string]chan PaymentResult
}

func NewRabbitMQ(url string, repository *repositories.TransactionRepository) (*RabbitMQ, error) {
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
		connection:            conn,
		channel:               ch,
		repository:            repository,
		paymentResultChannels: make(map[string]chan PaymentResult),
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

func (r *RabbitMQ) PublishTransfer(ctx context.Context, message TransferMessage) error {
	body, err := json.Marshal(message)
	if err != nil {
		return err
	}

	r.publishMu.Lock()
	defer r.publishMu.Unlock()
	return r.channel.PublishWithContext(
		ctx,
		"",
		transferCommandQueue,
		false,
		false,
		amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			Body:         body,
		},
	)
}

func (r *RabbitMQ) PublishRequestPayment(ctx context.Context, message PaymentMessage) (PaymentResult, error) {
	// Create a channel to receive the payment result
	resultChannel := make(chan PaymentResult, 1)

	// Register the channel using the transaction ID
	r.paymentResultChannelsMu.Lock()
	if _, exists := r.paymentResultChannels[message.TransactionID]; exists {
		r.paymentResultChannelsMu.Unlock()
		return PaymentResult{}, errors.New("payment result is already being awaited")
	}
	r.paymentResultChannels[message.TransactionID] = resultChannel
	r.paymentResultChannelsMu.Unlock()

	body, err := json.Marshal(message)
	if err != nil {
		r.removePaymentResultChannel(message.TransactionID, resultChannel)
		return PaymentResult{}, err
	}

	r.publishMu.Lock()
	err = r.channel.PublishWithContext(
		ctx,
		"",
		paymentCommandQueue,
		false,
		false,
		amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			Body:         body,
		},
	)
	r.publishMu.Unlock()
	if err != nil {
		r.removePaymentResultChannel(message.TransactionID, resultChannel)
		return PaymentResult{}, errors.Join(ErrPaymentPublish, err)
	}

	// Wait for payment result or context cancellation
	select {
	case result := <-resultChannel:
		return result, nil
	case <-ctx.Done():
		r.removePaymentResultChannel(message.TransactionID, resultChannel)
		return PaymentResult{}, ctx.Err()
	}
}

// Remove a payment result channel from the map
func (r *RabbitMQ) removePaymentResultChannel(transactionID string, resultChannel chan PaymentResult) {
	r.paymentResultChannelsMu.Lock()
	defer r.paymentResultChannelsMu.Unlock()
	if r.paymentResultChannels[transactionID] == resultChannel {
		delete(r.paymentResultChannels, transactionID)
	}
}

func (r *RabbitMQ) ConsumeTransferResults() error {
	channel, err := r.connection.Channel()
	if err != nil {
		return err
	}
	defer channel.Close()

	messages, err := channel.Consume(
		transferResultQueue,
		"",
		false,
		false,
		false,
		false,
		nil,
	)
	if err != nil {
		return err
	}

	for message := range messages {
		var result TransferResult

		if err := json.Unmarshal(message.Body, &result); err != nil {
			log.Println("Invalid message:", err)
			message.Nack(false, false)
			continue
		}

		err := r.repository.UpdateStatus(result.TransactionID, result.Status, result.Error)
		if err != nil {
			log.Println("Failed to update transaction:", err)
			message.Nack(false, true)
			continue
		}

		message.Ack(false)
	}

	return fmt.Errorf("consumer stopped")
}

func (r *RabbitMQ) ConsumePaymentResults() error {
	channel, err := r.connection.Channel()
	if err != nil {
		return err
	}
	defer channel.Close()

	messages, err := channel.Consume(
		paymentResultQueue,
		"",
		false,
		false,
		false,
		false,
		nil,
	)
	if err != nil {
		return err
	}

	for message := range messages {
		var result PaymentResult
		if err := json.Unmarshal(message.Body, &result); err != nil {
			log.Println("Invalid payment result:", err)
			message.Nack(false, false)
			continue
		}
		if result.Status != "SUCCESS" && result.Status != "FAILED" && result.Status != "EXPIRED" {
			log.Println("Invalid payment result status:", result.Status)
			message.Nack(false, false)
			continue
		}

		var paidAt *time.Time
		if result.Status == "SUCCESS" {
			now := time.Now()
			paidAt = &now
		}
		if err := r.repository.UpdatePaymentResult(result.TransactionID, result.Status, result.Error, paidAt); err != nil {
			log.Println("Failed to update payment:", err)
			message.Nack(false, true)
			continue
		}

		// Find the channel waiting for the payment result
		r.paymentResultChannelsMu.Lock()
		resultChannel := r.paymentResultChannels[result.TransactionID]
		delete(r.paymentResultChannels, result.TransactionID)
		r.paymentResultChannelsMu.Unlock()

		// Send the result to RequestPayment()
		if resultChannel != nil {
			resultChannel <- result
		}

		message.Ack(false)
	}

	return fmt.Errorf("payment result consumer stopped")
}

func (r *RabbitMQ) Close() {
	r.channel.Close()
	r.connection.Close()
}

var ErrPaymentPublish = errors.New("could not publish payment")
