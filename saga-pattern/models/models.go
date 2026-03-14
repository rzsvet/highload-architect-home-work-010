package models

import "time"

// Статусы
const (
	StatusPending   = "PENDING"
	StatusApproved  = "APPROVED"
	StatusCancelled = "CANCELLED"
	StatusFailed    = "FAILED"
)

// Названия событий (Routing Keys для RabbitMQ)
const (
	EventOrderCreated           = "order.created"
	EventOrderCancelled         = "order.cancelled"
	EventStockReserved          = "stock.reserved"
	EventStockReservationFailed = "stock.reservation_failed"
	EventPaymentSuccess         = "payment.success"
	EventPaymentFailed          = "payment.failed"
)

// OrderItem — позиция в заказе
type OrderItem struct {
	ProductID string `json:"product_id"`
	Quantity  int    `json:"quantity"`
}

// Order — структура заказа (для БД)
type Order struct {
	ID        string      `json:"id"`
	Status    string      `json:"status"`
	Items     []OrderItem `json:"items"`
	CreatedAt time.Time   `json:"created_at"`
}

// EventPayload — обертка для сообщений в RabbitMQ
type EventPayload struct {
	EventType string      `json:"event_type"`
	Data      interface{} `json:"data"`
	Timestamp time.Time   `json:"timestamp"`
}

// InventoryItem — товар на складе
type InventoryItem struct {
	ProductID string `json:"product_id"`
	Stock     int    `json:"stock"`
	Reserved  int    `json:"reserved"`
}
