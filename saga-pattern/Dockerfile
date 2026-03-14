# ===================
# STAGE 1: Builder
# ===================
# Используем официальный образ Golang для компиляции
FROM golang:1.24-alpine AS builder

# Устанавливаем рабочую директорию
WORKDIR /app

# Копируем файлы go.mod и go.sum для кэширования зависимостей
# Это ускорит пересборку, если зависимости не менялись
COPY go.mod go.sum ./
RUN go mod download

# Копируем исходный код проекта
# Копируем общие модели
COPY models ./models
# Копируем все сервисы (чтобы builder имел доступ к пакетам)
COPY order-service ./order-service
COPY warehouse-service ./warehouse-service
COPY payment-service ./payment-service

# Аргумент, который будет передан при сборке (order-service, warehouse-service или payment-service)
ARG SERVICE_NAME

# Собираем приложение
# CGO_ENABLED=0 создает статический бинарник, необходимый для работы в Alpine/Scratch
RUN CGO_ENABLED=0 GOOS=linux go build -o /app/main ./${SERVICE_NAME}

# ===================
# STAGE 2: Runner
# ===================
# Используем минимальный образ Alpine Linux для запуска
FROM alpine:latest

WORKDIR /app

# Устанавливаем сертификаты CA (нужно для HTTPS запросов, если сервисы будут звонить наружу)
# И timezone данные (полезно для работы со временем)
RUN apk --no-cache add ca-certificates tzdata

# Копируем скомпилированный бинарник из этапа Builder
COPY --from=builder /app/main .

# Аргумент нужен только на этапе сборки, в финальном образе он не нужен, но можно оставить для мета-данных
ARG SERVICE_NAME
LABEL service=${SERVICE_NAME}

# Открываем порты (информативно)
# Order Service: 8080
# Warehouse Service: 8081
# Payment Service: 8082
EXPOSE 8080 8081 8082

# Команда запуска
CMD ["./main"]