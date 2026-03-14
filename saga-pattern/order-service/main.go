package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"saga-pattern/models"

	"os"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/streadway/amqp"
)

var (
	dbConnStr = os.Getenv("DB_CONN_STR")
	rabbitURL = os.Getenv("RABBIT_URL")
)

const (
	exchange   = "saga_exchange"
	listenPort = ":8080"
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

	// 1. Подключение к БД
	var err error
	db, err = sql.Open("postgres", dbConnStr)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	// Создание таблиц
	ensureSchema()

	// 2. Подключение к RabbitMQ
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

	// Объявляем Exchange (если еще не создан)
	err = rabbitChannel.ExchangeDeclare(exchange, "topic", true, false, false, false, nil)
	if err != nil {
		log.Fatal(err)
	}

	// 3. Запуск потребителя событий (в отдельной горутине)
	go startConsumer()

	// 4. Запуск HTTP сервера
	http.HandleFunc("/create", createOrderHandler)
	http.HandleFunc("/cancel/", cancelOrderHandler)
	http.HandleFunc("/order/", getOrderHandler)

	log.Println("Order Service started on port", listenPort)
	log.Fatal(http.ListenAndServe(listenPort, nil))
}

func ensureSchema() {
	query := `
    CREATE TABLE IF NOT EXISTS orders (
        id UUID PRIMARY KEY,
        status VARCHAR(20),
        created_at TIMESTAMP
    );
    CREATE TABLE IF NOT EXISTS order_items (
        id SERIAL,
        order_id UUID REFERENCES orders(id),
        product_id VARCHAR(50),
        quantity INT
    );`
	_, err := db.Exec(query)
	if err != nil {
		log.Fatal(err)
	}
}

// --- HTTP Handlers ---

func createOrderHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items []models.OrderItem `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}

	orderID := uuid.New().String()

	// Сохраняем заказ в БД
	tx, _ := db.Begin()
	_, err := tx.Exec("INSERT INTO orders (id, status, created_at) VALUES ($1, $2, $3)", orderID, models.StatusPending, time.Now())
	if err != nil {
		tx.Rollback()
		http.Error(w, err.Error(), 500)
		return
	}

	for _, item := range req.Items {
		_, err = tx.Exec("INSERT INTO order_items (order_id, product_id, quantity) VALUES ($1, $2, $3)", orderID, item.ProductID, item.Quantity)
		if err != nil {
			tx.Rollback()
			http.Error(w, err.Error(), 500)
			return
		}
	}
	tx.Commit()

	// Публикуем событие OrderCreated
	publishEvent(models.EventOrderCreated, map[string]interface{}{
		"order_id": orderID,
		"items":    req.Items,
	})

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"order_id": orderID})
}

func cancelOrderHandler(w http.ResponseWriter, r *http.Request) {
	orderID := r.URL.Path[len("/cancel/"):]

	// Сразу отменяем локально
	_, err := db.Exec("UPDATE orders SET status = $1 WHERE id = $2", models.StatusCancelled, orderID)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	// Отправляем событие отмены, чтобы другие сервисы откатились
	publishEvent(models.EventOrderCancelled, map[string]string{"order_id": orderID})

	w.Write([]byte("Order cancellation initiated"))
}

func getOrderHandler(w http.ResponseWriter, r *http.Request) {
	orderID := r.URL.Path[len("/order/"):]
	var status string
	err := db.QueryRow("SELECT status FROM orders WHERE id = $1", orderID).Scan(&status)
	if err != nil {
		http.Error(w, "Order not found", 404)
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"id": orderID, "status": status})
}

// --- RabbitMQ Logic ---

func publishEvent(eventType string, data interface{}) {
	payload := models.EventPayload{
		EventType: eventType,
		Data:      data,
		Timestamp: time.Now(),
	}
	body, _ := json.Marshal(payload)

	err := rabbitChannel.Publish(
		exchange,  // exchange
		eventType, // routing key (имя события)
		false,     // mandatory
		false,     // immediate
		amqp.Publishing{
			ContentType: "application/json",
			Body:        body,
		},
	)
	if err != nil {
		log.Printf("Failed to publish event %s: %v", eventType, err)
	} else {
		log.Printf("Published event: %s", eventType)
	}
}

func startConsumer() {
	// Создаем эксклюзивную очередь для этого сервиса
	q, err := rabbitChannel.QueueDeclare(
		"",    // name (пустое имя = случайное)
		false, // durable
		true,  // delete when unused
		true,  // exclusive
		false, // no-wait
		nil,   // arguments
	)
	if err != nil {
		log.Fatal(err)
	}

	// Подписываемся на события, важные для Order Service
	events := []string{models.EventPaymentSuccess, models.EventPaymentFailed, models.EventStockReservationFailed}
	for _, ev := range events {
		rabbitChannel.QueueBind(q.Name, ev, exchange, false, nil)
	}

	msgs, _ := rabbitChannel.Consume(q.Name, "", false, false, false, false, nil)

	log.Println("Order Service consumer started...")

	for d := range msgs {
		var event models.EventPayload
		json.Unmarshal(d.Body, &event)

		log.Printf("Received event: %s", event.EventType)

		dataMap, ok := event.Data.(map[string]interface{})
		if !ok {
			d.Ack(false)
			continue
		}

		orderID, _ := dataMap["order_id"].(string)

		switch event.EventType {
		case models.EventPaymentSuccess:
			log.Printf("Order %s approved successfully", orderID)
			db.Exec("UPDATE orders SET status = $1 WHERE id = $2", models.StatusApproved, orderID)

		case models.EventPaymentFailed, models.EventStockReservationFailed:
			log.Printf("Order %s failed/compensated", orderID)
			db.Exec("UPDATE orders SET status = $1 WHERE id = $2", models.StatusCancelled, orderID)
		}

		d.Ack(false)
	}
}
