# Лабораторная работа 3
## Опрос устаревших поездок
 ![Схема опроса устаревших поездок](assets/lab3.png)

### Описание механики

Когда по поездке давно не поступают координаты (больше `POSITION_STALE_AFTER`), сервис инициирует запрос координат через Push Service. Для обработки десятков тысяч активных поездок используется схема **сканер → ограниченная очередь → пул воркеров фиксированного размера**, а не горутина на каждую поездку.

### Компоненты

1. **Сканер** - фоновая горутина с `time.Ticker` (период `POSITION_CHECK_INTERVAL`). На каждом тике:
   - Выполняет SQL-запрос выборки активных поездок без свежих координат
   - Пытается поставить каждую поездку в очередь
   - Учитывает результат в метрике `tripgo.stale_checks` (`queued` / `duplicate` / `dropped`)

2. **Очередь** - буферизованный канал ёмкостью `POSITION_QUEUE_SIZE`. Предотвращает неконтролируемый рост памяти при пиковых нагрузках.

3. **Пул воркеров** - `POSITION_WORKERS` горутин, разбирающих очередь:
   - Дедупликация: одна поездка не может быть в очереди дважды (структура `pending` с мьютексом)
   - Отмена: приход координаты убирает поездку из `pending`; воркер видит отмену и не ходит в Push Service
   - Таймаут запроса к Push Service: `PUSH_REQUEST_TIMEOUT`
   - После отправки команды — пауза до следующего тика сканера (защита от спама)

4. **Push Gateway** - HTTP-клиент за интерфейсом, с собственным `http.Client` и таймаутами.

### Параметры конфигурации

| Переменная | Описание | По умолчанию |
|---|---|---|
| `POSITION_CHECK_INTERVAL` | Период тикера сканера | `30s` |
| `POSITION_STALE_AFTER` | Через сколько считать поездку устаревшей | `60s` |
| `POSITION_WORKERS` | Количество воркеров в пуле | `4` |
| `POSITION_QUEUE_SIZE` | Размер очереди задач | `100` |
| `PUSH_HTTP_URL` | URL Push Service (генерируется `tripgoctl`) | - |
| `PUSH_REQUEST_TIMEOUT` | Таймаут запроса к Push Service | `1s` |

### Поведение при исчерпании очереди

Если очередь заполнена (`POSITION_QUEUE_SIZE` задач уже ждут):
- Сканер **не блокируется** - поездка не ставится в очередь
- Инкрементируется метрика `tripgo.stale_checks{result="dropped"}`
- Пишется лог уровня `Warn`: `position request dropped: queue is full`
- Поездка **не теряется** - она остаётся без свежих координат и попадёт в выборку на следующем тике

### Индекс для выборки

Для быстрой выборки устаревших поездок создан частичный индекс (миграция `00005`):

```sql
CREATE INDEX CONCURRENTLY IF NOT EXISTS trips_active_silent_since_idx
    ON trips ((COALESCE(last_position_at, started_at)), id)
    WHERE status = 'active';
```

`EXPLAIN (ANALYZE)` показывает `Index Scan` вместо `Seq Scan`.

### Метрики

| Метрика | Тип | Описание |
|---|---|---|
| `tripgo.stale_checks` | Counter | Результат попытки постановки: `queued`, `duplicate`, `dropped` |
| `tripgo.position_requests.queue.size` | Gauge | Текущий размер очереди |
| `tripgo.position_requests.workers.active` | Gauge | Количество занятых воркеров |
| `tripgo.position_requests` | Counter | Результат запроса к Push: `success`, `error`, `cancelled` |
| `tripgo.position_requests.duration` | Histogram | Длительность вызова Push Service |
| `tripgo.positions.saved` | Counter | Количество сохранённых координат |

### Трассировка

- Вызов Push Service — отдельный спан `push.send`
- Спан обработки задачи воркером связывается со спаном сканера через **span link** (не parent), так как обработка асинхронна и переживает исходный тик

## Запуск

Перед запуском добавить недостающие поля из env.example (пример переменных актуален для ЛР3)
```bash
# Поднять окружение
tripgoctl environment start
tripgoctl connect

# Применить миграции
make migrate

# Запустить сервис
make run

# Тесты
make test
make lint
```

## Структура проекта

```
cmd/service/              # Точка входа
internal/
  config/                 # Конфигурация
  container/              # DI-контейнер
  http/                   # HTTP-хендлеры, middleware
  usecase/                # Бизнес-логика
  repository/             # Репозитории (PostgreSQL)
  worker/positions/       # Сканер, очередь, worker pool
  gateway/push/           # Gateway в Push Service
  infra/telemetry/        # Метрики, логирование, трейсинг
  model/                  # Доменные модели
migrations/               # SQL-миграции (goose)
```
