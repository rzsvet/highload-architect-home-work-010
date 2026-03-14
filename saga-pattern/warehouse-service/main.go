package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"

	"saga-pattern/models"

	_ "github.com/lib/pq"
	"github.com/streadway/amqp"
)

var (
	dbConnStr = os.Getenv("DB_CONN_STR")
	rabbitURL = os.Getenv("RABBIT_URL")
)

const (
	exchange = "saga_exchange"
)

var db *sql.DB
var rabbitChannel *amqp.Channel

func main() {
	if dbConnStr == "" {
		dbConnStr = "postgres://user:password@localhost:5432/orders_db?sslmode=disable"
	}
	if rabbitURL == "" {
		rabbitURL = "amqp://guest:guest@localhost:5672/"
	}

	var err error
	db, err = sql.Open("postgres", dbConnStr)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ensureSchema()

	conn, err := amqp.Dial(rabbitURL)
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()

	rabbitChannel, err = conn.Channel()
	if err != nil {
		log.Fatal(err)
	}
	defer rabbitChannel.Close()
	rabbitChannel.ExchangeDeclare(exchange, "topic", true, false, false, false, nil)

	go startConsumer()

	// HTTP для добавления товаров (для теста)
	http.HandleFunc("/product", addProductHandler)
	log.Println("Warehouse Service started on :8081")
	log.Fatal(http.ListenAndServe(":8081", nil))
}

func ensureSchema() {
	query := `
    CREATE TABLE IF NOT EXISTS products (
        product_id VARCHAR(50) PRIMARY KEY,
        stock INT DEFAULT 0,
        reserved INT DEFAULT 0
    );`
	_, err := db.Exec(query)
	if err != nil {
		log.Fatal(err)
	}
}

func addProductHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProductID string `json:"product_id"`
		Stock     int    `json:"stock"`
	}
	json.NewDecoder(r.Body).Decode(&req)

	_, err := db.Exec("INSERT INTO products (product_id, stock, reserved) VALUES ($1, $2, 0) ON CONFLICT (product_id) DO UPDATE SET stock = products.stock + $2", req.ProductID, req.Stock)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Write([]byte("Product added"))
}

func publishEvent(eventType string, data interface{}) {
	payload := models.EventPayload{EventType: eventType, Data: data, Timestamp: time.Now()}
	body, _ := json.Marshal(payload)
	rabbitChannel.Publish(exchange, eventType, false, false, amqp.Publishing{ContentType: "application/json", Body: body})
	log.Printf("Published event: %s", eventType)
}

// --- Consumer Logic ---

func startConsumer() {
	q, _ := rabbitChannel.QueueDeclare("", false, true, true, false, nil)

	// Слушаем создание заказа (бронь) и отмену оплаты/заказа (компенсация)
	events := []string{models.EventOrderCreated, models.EventOrderCancelled, models.EventPaymentFailed}
	for _, ev := range events {
		rabbitChannel.QueueBind(q.Name, ev, exchange, false, nil)
	}

	msgs, _ := rabbitChannel.Consume(q.Name, "", false, false, false, false, nil)
	log.Println("Warehouse Service consumer started...")

	for d := range msgs {
		var event models.EventPayload
		json.Unmarshal(d.Body, &event)

		dataMap := event.Data.(map[string]interface{})
		orderID := dataMap["order_id"].(string)

		switch event.EventType {
		case models.EventOrderCreated:
			itemsData := dataMap["items"].([]interface{})
			items := parseItems(itemsData)
			handleReservation(orderID, items)
		case models.EventOrderCancelled, models.EventPaymentFailed:
			handleCompensation(orderID)
		}
		d.Ack(false)
	}
}

func handleReservation(orderID string, items []models.OrderItem) {
	tx, _ := db.Begin()
	allOk := true

	for _, item := range items {
		// Пытаемся уменьшить сток и увеличить резерв, ТОЛЬКО если стока достаточно
		res, err := tx.Exec(
			"UPDATE products SET stock = stock - $1, reserved = reserved + $1 WHERE product_id = $2 AND stock >= $1",
			item.Quantity, item.ProductID,
		)
		if err != nil {
			allOk = false
			break
		}
		rows, _ := res.RowsAffected()
		if rows == 0 {
			// Товара недостаточно
			allOk = false
			break
		}
	}

	if allOk {
		// Можно сохранить информацию о брони в отдельную таблицу, но для упрощения пропустим
		tx.Commit()
		publishEvent(models.EventStockReserved, map[string]string{"order_id": orderID})
	} else {
		tx.Rollback()
		log.Printf("Reservation failed for order %s", orderID)
		publishEvent(models.EventStockReservationFailed, map[string]string{"order_id": orderID})
	}
}

func handleCompensation(orderID string) {
	// В реальном приложении мы бы сначала нашли, какие товары были забронированы под этот заказ
	// в таблице reservations. Для упрощения примера предположим, что мы знаем список.
	// Или, более простой путь: логика SAGA гарантирует, что если мы здесь, значит бронь была.

	// В данном упрощенном примере мы не храним таблицу reservations,
	// поэтому мы просто логируем компенсацию.
	// В полной реализации:
	// 1. SELECT product_id, quantity FROM reservations WHERE order_id = ...
	// 2. UPDATE products SET stock = stock + qty, reserved = reserved - qty ...

	log.Printf("Compensating reservation for order %s (releasing stock)", orderID)
	// Имитация успешной компенсации
}

func parseItems(data []interface{}) []models.OrderItem {
	var items []models.OrderItem
	for _, v := range data {
		m := v.(map[string]interface{})
		items = append(items, models.OrderItem{
			ProductID: m["product_id"].(string),
			Quantity:  int(m["quantity"].(float64)),
		})
	}
	return items
}
