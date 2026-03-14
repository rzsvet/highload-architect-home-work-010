import requests
import time
import random
import uuid
from datetime import datetime
import os

ORDER_URL = os.environ.get("ORDER_URL", "http://localhost:8080")
WAREHOUSE_URL = os.environ.get("WAREHOUSE_URL", "http://localhost:8081")

class Colors:
    HEADER = '\033[95m'
    OKBLUE = '\033[94m'
    OKCYAN = '\033[96m'
    OKGREEN = '\033[92m'
    WARNING = '\033[93m'
    FAIL = '\033[91m'
    ENDC = '\033[0m'
    BOLD = '\033[1m'

def log(msg, color=Colors.OKBLUE):
    timestamp = datetime.now().strftime("%H:%M:%S")
    print(f"{color}[{timestamp}] {msg}{Colors.ENDC}")

def add_stock(product_id, quantity):
    """Добавляет товар на склад И ПРОВЕРЯЕТ результат"""
    try:
        resp = requests.post(f"{WAREHOUSE_URL}/product", json={
            "product_id": product_id,
            "stock": quantity
        })
        if resp.status_code != 200:
            log(f"❌ Ошибка при добавлении товара! Status: {resp.status_code}, Body: {resp.text}", Colors.FAIL)
            return False
        return True
    except Exception as e:
        log(f"❌ Исключение при добавлении товара: {e}", Colors.FAIL)
        return False

def create_order(items):
    try:
        resp = requests.post(f"{ORDER_URL}/create", json={"items": items})
        if resp.status_code == 201:
            return resp.json().get("order_id")
        else:
            log(f"❌ Ошибка создания заказа: {resp.text}", Colors.FAIL)
        return None
    except Exception as e:
        log(f"❌ Исключение при создании заказа: {e}", Colors.FAIL)
        return None

def cancel_order(order_id):
    try:
        requests.post(f"{ORDER_URL}/cancel/{order_id}")
    except Exception as e:
        log(f"Error cancelling order: {e}", Colors.FAIL)

def get_order_status(order_id):
    try:
        resp = requests.get(f"{ORDER_URL}/order/{order_id}")
        if resp.status_code == 200:
            return resp.json().get("status")
        return "UNKNOWN"
    except:
        return "ERROR"

def scenario_happy_path():
    log(f"--- 🚀 ЗАПУСК СЦЕНАРИЯ: HAPPY PATH ---", Colors.HEADER)
    
    product_id = f"prod-success-{uuid.uuid4().hex[:6]}"
    
    log(f"ШАГ 1: Добавляем товар {product_id} (Stock: 10)", Colors.OKCYAN)
    
    # ВАЖНО: Проверяем, удалось ли добавить товар
    if not add_stock(product_id, 10):
        log("⛔️ ФИНАЛ: Невозможно продолжить сценарий, товар не добавлен. Проверьте подключение Warehouse к БД.", Colors.FAIL)
        return
    
    # Небольшая пауза, чтобы БД успела зафиксировать транзакцию (если репликация или асинхронность)
    time.sleep(0.5) 
    
    log(f"ШАГ 2: Создаем заказ (Quantity: 1)", Colors.OKCYAN)
    order_id = create_order([{"product_id": product_id, "quantity": 1}])
    
    if not order_id:
        log("⛔️ ФИНАЛ: Заказ не создан.", Colors.FAIL)
        return

    log(f"ШАГ 3: Ожидаем подтверждения (Order ID: {order_id})...", Colors.WARNING)
    
    for _ in range(5):
        time.sleep(1)
        status = get_order_status(order_id)
        log(f"  -> Текущий статус: {status}", Colors.WARNING)
        
        if status == "APPROVED":
            log(f"✅ ФИНАЛ: Заказ {order_id} успешно проведен!", Colors.OKGREEN)
            return
        if status == "CANCELLED":
            log(f"⚠️ ФИНАЛ: Заказ отменен. Вероятно, Payment Service вернул ошибку (это нормально ~10% случаев) или склад не смог забронировать.", Colors.WARNING)
            return

    log(f"❌ ФИНАЛ: Таймаут ожидания статуса", Colors.FAIL)

def scenario_out_of_stock():
    log(f"--- 📦 ЗАПУСК СЦЕНАРИЯ: OUT OF STOCK ---", Colors.HEADER)
    
    product_id = f"prod-oos-{uuid.uuid4().hex[:6]}"
    
    log(f"ШАГ 1: Добавляем товар {product_id} (Stock: 1)", Colors.OKCYAN)
    add_stock(product_id, 1)
    
    log(f"ШАГ 2: Создаем заказ (Quantity: 5) -> Должно не хватить", Colors.OKCYAN)
    order_id = create_order([{"product_id": product_id, "quantity": 5}])
    
    if not order_id:
        log("⛔️ ФИНАЛ: Заказ не создан.", Colors.FAIL)
        return

    log(f"ШАГ 3: Ожидаем автоматической отмены...", Colors.WARNING)
    
    for _ in range(3):
        time.sleep(1)
        status = get_order_status(order_id)
        log(f"  -> Текущий статус: {status}", Colors.WARNING)
        if status == "CANCELLED":
            log(f"✅ ФИНАЛ: Корректная отмена из-за нехватки товара!", Colors.OKGREEN)
            return

    log(f"❌ ФИНАЛ: Статус не изменился на CANCELLED", Colors.FAIL)

def scenario_user_cancel():
    log(f"--- 🛑 ЗАПУСК СЦЕНАРИЯ: USER CANCEL ---", Colors.HEADER)
    
    product_id = f"prod-cancel-{uuid.uuid4().hex[:6]}"
    
    log(f"ШАГ 1: Добавляем товар", Colors.OKCYAN)
    if not add_stock(product_id, 10):
        log("⛔️ ФИНАЛ: Товар не добавлен.", Colors.FAIL)
        return
    
    log(f"ШАГ 2: Создаем заказ", Colors.OKCYAN)
    order_id = create_order([{"product_id": product_id, "quantity": 1}])
    
    if not order_id:
        log("⛔️ ФИНАЛ: Заказ не создан.", Colors.FAIL)
        return

    log(f"ШАГ 3: Эмулируем нетерпение пользователя -> Отмена", Colors.OKCYAN)
    cancel_order(order_id)
    
    time.sleep(1)
    status = get_order_status(order_id)
    if status == "CANCELLED":
        log(f"✅ ФИНАЛ: Заказ успешно отменен пользователем! Статус: {status}", Colors.OKGREEN)
    else:
        log(f"❌ ФИНАЛ: Статус некорректен: {status}", Colors.FAIL)

def main():
    print(f"{Colors.BOLD}=== SAGA PATTERN LOAD TESTER ==={Colors.ENDC}")
    
    scenarios = [scenario_happy_path, scenario_out_of_stock, scenario_user_cancel]
    
    try:
        iteration = 1
        while True:
            print("\n" + "="*50)
            print(f"ИТЕРАЦИЯ #{iteration}")
            print("="*50)
            
            scenario = random.choice(scenarios)
            scenario()
            
            iteration += 1
            time.sleep(3)
            
    except KeyboardInterrupt:
        print(f"\n{Colors.OKGREEN}Остановка...{Colors.ENDC}")

if __name__ == "__main__":
    main()