package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"math/rand"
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

	rand.Seed(time.Now().UnixNano())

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
	go startTimeoutWorker() // Запуск воркера для проверки просроченных платежей

	log.Println("Payment Service started...")
	select {} // Блокируем main, чтобы сервис не упал
}

func ensureSchema() {
	query := `
    CREATE TABLE IF NOT EXISTS payments (
        id SERIAL PRIMARY KEY,
        order_id VARCHAR(50) UNIQUE,
        status VARCHAR(20),
        created_at TIMESTAMP
    );`
	_, err := db.Exec(query)
	if err != nil {
		log.Fatal(err)
	}
}

func publishEvent(eventType string, data interface{}) {
	payload := models.EventPayload{EventType: eventType, Data: data, Timestamp: time.Now()}
	body, _ := json.Marshal(payload)
	rabbitChannel.Publish(exchange, eventType, false, false, amqp.Publishing{ContentType: "application/json", Body: body})
	log.Printf("Published event: %s", eventType)
}

func startConsumer() {
	q, _ := rabbitChannel.QueueDeclare("", false, true, true, false, nil)
	events := []string{models.EventStockReserved, models.EventOrderCancelled}
	for _, ev := range events {
		rabbitChannel.QueueBind(q.Name, ev, exchange, false, nil)
	}

	msgs, _ := rabbitChannel.Consume(q.Name, "", false, false, false, false, nil)
	log.Println("Payment Service consumer started...")

	for d := range msgs {
		var event models.EventPayload
		json.Unmarshal(d.Body, &event)

		dataMap := event.Data.(map[string]interface{})
		orderID := dataMap["order_id"].(string)

		switch event.EventType {
		case models.EventStockReserved:
			// Имитация создания платежа
			_, err := db.Exec("INSERT INTO payments (order_id, status, created_at) VALUES ($1, $2, $3)", orderID, models.StatusPending, time.Now())
			if err != nil {
				log.Println("Payment already exists or error:", err)
				d.Ack(false)
				continue
			}

			// Имитация взаимодействия с внешним шлюзом (успех 90%)
			if rand.Intn(100) > 10 {
				log.Printf("Payment for order %s successful", orderID)
				db.Exec("UPDATE payments SET status = $1 WHERE order_id = $2", models.StatusApproved, orderID)
				publishEvent(models.EventPaymentSuccess, map[string]string{"order_id": orderID})
			} else {
				// Симуляция немедленного отказа (например, нет денег на карте)
				log.Printf("Payment for order %s failed immediately", orderID)
				db.Exec("UPDATE payments SET status = $1 WHERE order_id = $2", models.StatusFailed, orderID)
				publishEvent(models.EventPaymentFailed, map[string]string{"order_id": orderID})
			}

		case models.EventOrderCancelled:
			// Если пользователь отменил заказ вручную
			db.Exec("DELETE FROM payments WHERE order_id = $1", orderID)
			log.Printf("Payment for order %s removed due to cancellation", orderID)
		}
		d.Ack(false)
	}
}

// Worker для отмены оплаты по таймауту (30 минут -> 1 минута для демо)
func startTimeoutWorker() {
	ticker := time.NewTicker(10 * time.Second) // Проверяем каждые 10 секунд
	log.Println("Timeout worker started (checking for stale payments)")

	for range ticker.C {
		// Ищем платежи, которые висят в PENDING более 1 минуты (для теста)
		// В проде: INTERVAL '30 minutes'
		query := `
            UPDATE payments SET status = $1 
            WHERE status = $2 AND created_at < NOW() - INTERVAL '1 minute'
            RETURNING order_id
        `

		rows, err := db.Query(query, models.StatusFailed, models.StatusPending)
		if err != nil {
			continue
		}

		for rows.Next() {
			var orderID string
			rows.Scan(&orderID)
			log.Printf("Payment for order %s timed out!", orderID)

			// Отправляем событие о неудаче, чтобы запустить откат в SAGA
			publishEvent(models.EventPaymentFailed, map[string]string{"order_id": orderID})
		}
		rows.Close()
	}
}
