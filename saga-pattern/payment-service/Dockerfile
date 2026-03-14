# payment-service/Dockerfile
FROM golang:1.22-alpine AS builder

WORKDIR /app
COPY main.go .
RUN go mod init payment-service && go mod tidy
RUN go build -o payment-service .

FROM alpine:latest
WORKDIR /root/
COPY --from=builder /app/payment-service .
CMD ["./payment-service"]