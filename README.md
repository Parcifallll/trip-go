# Лабораторная работа 4

## gRPC и события

Сервис отдаёт те же операции по HTTP и по gRPC, публикует событие о завершённой поездке и принимает команды на создание поездки из брокера. Оба транспорта работают над одними и теми же usecase, бизнес-логика не дублируется.

### gRPC-сервер

Адрес: `GRPC_ADDR` (по умолчанию `:9091`). Контракт: `contracts/proto/trip/v1/trip_service.proto`, сгенерированный код лежит в `internal/generated/trip/v1` и закоммичен.

| Метод | Что делает | Usecase |
|---|---|---|
| `CreateTrip` | создать поездку | `trip/create` |
| `GetTrip` | получить поездку | `trip/get` |
| `FinishTrip` | завершить поездку | `trip/finish` |
| `AddPosition` | сохранить координату | `position/create` |
| `ListPositions` | маршрут поездки | `position/list` |
| `WatchTripPositions` | поток координат поездки (server-streaming) | `trip/get` для проверки, точки приходят из `position/create` |

Устройство пакетов повторяет HTTP: по одному пакету на метод в `internal/grpc/trip/<метод>` и `internal/grpc/tripposition/<метод>`, у каждого свой `contract.go` с интерфейсом usecase. Конвертация proto ↔ домен лежит в `internal/grpc/convert`, доменные структуры протобуфа не знают, а сгенерированные типы не попадают в usecase (это проверяет `depguard`).

`ListPositions` принимает необязательные `from`, `to` и `limit`. Usecase и HTTP-ручка их не знают, поэтому фильтры применяются в gRPC-слое к уже отсортированному списку. Это упрощение: при большом маршруте фильтрацию надо переносить в SQL.

**Маппинг ошибок** собран в одном месте, `internal/grpc/grpcerror` (аналог `domainerror` для HTTP):

| Доменная ошибка | gRPC | HTTP |
|---|---|---|
| ошибка валидации (`ValidationError`, невалидный UUID, нет обязательного поля) | `INVALID_ARGUMENT` | `400` |
| `ErrTripNotFound` | `NOT_FOUND` | `404` |
| `ErrTripCompleted` | `FAILED_PRECONDITION` | `409` |
| `ErrDriverBusy` | `ALREADY_EXISTS` | `409` |
| прочее | `INTERNAL` | `500` |

Для `INTERNAL` клиент получает общий текст, а исходная причина остаётся в ошибке (`Unwrap`) и попадает в лог и спан.

**Interceptor'ы** (порядок снаружи внутрь): трассировка (продолжает трейс из `traceparent` в метаданных), логирование (уровень `Error` для `INTERNAL`, `UNKNOWN`, `UNAVAILABLE` и подобных, запись одна на вызов), метрика `rpc.server.duration`, `recover` (ближе всех к обработчику, поэтому паника превращается в `INTERNAL`, а остальные interceptor'ы видят готовый ответ). Включены `grpc_health_v1` и reflection. Остановка: `GracefulStop`, при истечении `SHUTDOWN_TIMEOUT` принудительный `Stop`.

Проверка:

```bash
grpcurl -plaintext localhost:9091 list
grpcurl -plaintext -d '{"trip_id":"<id>"}' localhost:9091 tripgo.trip.v1.TripService/GetTrip
grpcurl -plaintext localhost:9091 grpc.health.v1.Health/Check
```

### Подписка на координаты: `WatchTripPositions`

Клиент подписывается на поездку и получает каждую координату по мере сохранения, без опроса `ListPositions` в цикле. Историю маршрута поток не отдаёт: приходят только новые точки.

Как устроено (`internal/watch`):

- `watch.Hub` держит подписки по `trip_id`. Usecase `position/create` после коммита вызывает `Publish(точка)`, и точка уходит всем подписчикам этой поездки. Usecase `trip/finish` после коммита вызывает `TripFinished(trip_id)`, и все потоки этой поездки закрываются.
- У каждого подписчика свой буфер (`POSITION_STREAM_BUFFER`, по умолчанию 16). `Publish` никогда не блокируется: если буфер подписчика переполнен, закрывается только его подписка, остальные получают точку как обычно, а память не растёт. Клиент получает `RESOURCE_EXHAUSTED`.
- Хаб не создаёт горутин: подписка это канал, а читает его сам gRPC-обработчик потока. Поэтому на отвалившегося клиента ничего не остаётся: контекст потока отменяется, обработчик выходит и снимает подписку (`goleak` в тестах чистый).
- Обработчик сначала подписывается, потом проверяет поездку. Так завершение между проверкой и подпиской не теряется.

Когда поток закрывается:

| Причина | Что получает клиент |
|---|---|
| поездка завершена | поток заканчивается чисто (`io.EOF`) |
| клиент отключился | поток отменён, подписка снята |
| клиент не успевает читать | `RESOURCE_EXHAUSTED` |
| сервис останавливается | `UNAVAILABLE`; хаб закрывается раньше `GracefulStop`, иначе тот ждал бы открытые потоки до `SHUTDOWN_TIMEOUT` |
| поездка не найдена / уже завершена | `NOT_FOUND` / `FAILED_PRECONDITION` до начала потока |

Для потоков есть свои interceptor'ы (`recover`, трассировка, лог, метрика `rpc.server.duration`): они повторяют обычные, но работают со `grpc.ServerStream`.

Проверка:

```bash
grpcurl -plaintext -d '{"trip_id":"<id>"}' localhost:9091 tripgo.trip.v1.TripService/WatchTripPositions
# в другом терминале: отправить координату через HTTP или AddPosition, затем завершить поездку
```

Ограничение: хаб живёт в памяти одного экземпляра сервиса. При нескольких репликах подписчик увидит только точки, сохранённые на той же реплике. Для этого нужен общий канал (брокер, `LISTEN/NOTIFY`), это вне задачи.

### Push Service по gRPC

Заменена только реализация `internal/gateway/push`; интерфейс `pusher` в воркере и сам воркер не менялись. Клиент создаётся один раз при старте (`grpc.NewClient`, соединение ленивое и переиспользуется), на каждый вызов накладывается `PUSH_REQUEST_TIMEOUT`. Трейс передаётся в метаданных (`traceparent`).

Коды ответа различаются: ошибка вызова приходит как `*push.CallError` с полем `Code` (`UNAVAILABLE`, `DEADLINE_EXCEEDED`, `RESOURCE_EXHAUSTED` и т. д.), код пишется в текст ошибки в логе воркера и в метрику `rpc.client.duration` (атрибут `rpc.grpc.status_code`).

HTTP-реализация гейтвея **удалена** (вместе с клиентом `pushapi`): держать два пути к одному сервису ради учебной работы нет смысла.

Единственное изменение в `internal/usecase` связано не с гейтвеем, а с событием: в `trip/finish` добавлена публикация `TripCompletedEvent`.

### События

Оба топика в JSON, схемы описаны в `contracts/events/README.md`.

| | `trip.events.v1` | `trip.commands.v1` | `trip.commands.v1.dlq` |
|---|---|---|---|
| Кто пишет | сервис | руками через Redpanda Console | сервис |
| Кто читает | внешние потребители | сервис (группа `trip-service`) | человек |
| Ключ | `trip_id` | `driver_id` | как у исходного сообщения |
| Заголовки | `event_type`, `event_id`, `content-type` | `content-type` | исходные плюс `dlq.*` |

**Producer** (`internal/publisher/tripevents` над клиентом из `internal/infra/kafka`). Событие публикуется после коммита завершения поездки. `event_id` один раз генерируется на событие и совпадает в заголовке и теле. Ошибка публикации пишется в лог уровнем `Error` и в метрику `tripgo.events.published{result="error"}`, но поездка остаётся завершённой, клиент получает успешный ответ. Публикация идёт с таймаутом `BROKER_PUBLISH_TIMEOUT`, поэтому недоступный брокер не подвешивает ручку завершения.

**Consumer** (`internal/consumer/tripcommands` над циклом чтения из `internal/infra/kafka`):

- группа `trip-service`, автокоммит выключен, оффсет коммитится вручную только после обработки сообщения;
- партиции одной выборки обрабатываются параллельно, внутри партиции строго по порядку;
- остановка по общему shutdown: текущее сообщение дорабатывается, оффсет коммитится, остальные остаются на следующий запуск.

Ключ команд `driver_id`: все команды по одному водителю попадают в одну партицию и обрабатываются по порядку, а значит, две команды на одного водителя не гонятся друг с другом. Ключ событий `trip_id`: порядок событий одной поездки сохраняется для потребителей.

**Идемпотентность.** Consumer работает по схеме at-least-once, поэтому команда может прийти дважды. Таблица `processed_commands` (`command_id` первичный ключ) хранит уже обработанные команды. Проверка `command_id`, создание поездки и вставка `command_id` идут в одной транзакции (`trip/createfromcommand`, поверх обычного `trip/create`). Порядок важен: сначала проверяется `command_id`, и только потом создаётся поездка. Иначе повтор упёрся бы в уникальный индекс активной поездки водителя и был бы принят за конфликт, а не за дубль. Если два одинаковых сообщения обрабатываются одновременно, второе упадёт на первичном ключе и тоже будет считаться дублем.

**Схема обработки сообщения:**

| Что пришло | Что делаем | Метрика `commands.consumed` |
|---|---|---|
| валидная команда, `command_id` новый | создаём поездку, коммитим оффсет | `ok` |
| `command_id` уже есть | поездку не создаём, коммитим оффсет | `duplicate` |
| не JSON, нет `command_id`, невалидные поля | DLQ, коммитим оффсет | `dlq` (`dlq.reason=invalid_message` или `validation`) |
| водитель занят | DLQ, коммитим оффсет | `dlq` (`driver_busy`) |
| любая другая ошибка (например, БД) | DLQ, коммитим оффсет | `dlq` (`internal`) |
| не удалось записать в DLQ | оффсет не коммитится, партиция откатывается на это сообщение и через секунду оно приходит снова | |

В DLQ сообщение уезжает как есть, плюс заголовки `dlq.reason`, `dlq.error`, `dlq.original_topic`, `dlq.original_partition`, `dlq.original_offset`, `dlq.occurred_at`. Необработанное сообщение никогда не остаётся в партиции: иначе оффсет не двигается, и вся партиция встаёт. Ретраев с backoff нет (упрощение этой работы): команда, не прошедшая из-за временного сбоя БД, тоже попадёт в DLQ.

### Где может потеряться событие `trip.completed`

Публикация происходит после коммита транзакции завершения и не атомарна с ней. Событие теряется, если:

1. процесс упал между коммитом поездки и отправкой сообщения;
2. брокер недоступен или не ответил за `BROKER_PUBLISH_TIMEOUT`: ретраев нет, остаётся только запись в лог и метрика `result="error"`;
3. запрос клиента отменён: публикация идёт на контексте без отмены, но ограничена тем же таймаутом.

Эту проблему закрывает transactional outbox (ЛР5).

### Конфигурация ЛР4

| Переменная | Описание | По умолчанию |
|---|---|---|
| `GRPC_ADDR` | Адрес gRPC-сервера | `:9091` |
| `PUSH_GRPC_ADDR` | Адрес gRPC Push Service (генерируется `tripgoctl`) | - |
| `BROKER_BROKERS` | Адреса брокеров через запятую (генерируется `tripgoctl`) | - |
| `BROKER_PUBLISH_TIMEOUT` | Таймаут публикации сообщения | `2s` |
| `TRIP_EVENTS_TOPIC` | Топик событий | `trip.events.v1` |
| `TRIP_COMMANDS_TOPIC` | Топик команд | `trip.commands.v1` |
| `TRIP_COMMANDS_DLQ_TOPIC` | Топик DLQ | `trip.commands.v1.dlq` |
| `CONSUMER_GROUP` | Consumer-группа | `trip-service` |
| `CONSUMER_HANDLE_TIMEOUT` | Максимальное время обработки одного сообщения | `30s` |
| `POSITION_STREAM_BUFFER` | Буфер одного подписчика `WatchTripPositions` | `16` |

### Метрики ЛР4

| Метрика | Тип | Описание |
|---|---|---|
| `rpc.server.duration` | Histogram | длительность входящих gRPC-вызовов (`rpc.method`, `rpc.grpc.status_code`) |
| `rpc.client.duration` | Histogram | длительность вызовов Push Service |
| `messaging.publish.duration` | Histogram | длительность публикации (`messaging.destination.name`) |
| `tripgo.events.published` | Counter | опубликованные события (`event_type`, `result=ok\|error`) |
| `tripgo.commands.consumed` | Counter | итог обработки команды (`result=ok\|duplicate\|dlq`) |
| `tripgo.consumer.lag` | Gauge | отставание группы по прочитанным партициям (оценка по последним выборкам) |
| `tripgo.position_streams.active` | Gauge | открытые потоки `WatchTripPositions` |
| `tripgo.position_streams.slow_closed` | Counter | потоки, закрытые из-за медленного клиента |

### Сквозная трассировка

Контекст W3C TraceContext (`traceparent`, `baggage`) проходит через все границы:

- **gRPC:** сервер достаёт контекст из входящих метаданных (`interceptor.Tracing` и `StreamTracing`), клиент Push Service кладёт его в исходящие (`internal/gateway/push`).
- **Kafka:** producer (`infra/kafka.Producer`) создаёт спан `publish <топик>` с `messaging.destination.name` и записывает контекст в заголовки сообщения. Consumer достаёт его из заголовков и продолжает тот же трейс спаном `consume <топик>`, а не начинает новый. DLQ-сообщение уходит из-под спана `consume`, поэтому тоже остаётся в трейсе.
- **Внутри процесса** контекст идёт по `ctx`, поэтому SQL-спаны pgx становятся дочерними.

В Jaeger по одному `trace_id` видна цепочка: `publish` → `consume` → создание поездки в БД. Для завершения поездки: запрос `POST .../finish` → `publish trip.events.v1`. Ручной проброс `trace_id` строкой в теле сообщения не используется.

Цепочка `publish → consume` проверена тестом `TestConsumer_ContinuesTheTraceOfThePublisher` (тот же `trace_id`, родитель `consume` это спан `publish`, вид спана consumer).

Команды, которые кладут руками через Redpanda Console, заголовка `traceparent` не несут, поэтому их трейс начинается со спана `consume`.

### Генерация кода

```bash
go get -tool google.golang.org/protobuf/cmd/protoc-gen-go
go get -tool google.golang.org/grpc/cmd/protoc-gen-go-grpc
make generate        # openapi, proto (нужен protoc), моки
```

## Запуск

Перед запуском добавить недостающие поля из .env.example (пример переменных актуален для ЛР4)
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
  grpc/                   # gRPC-сервер: хендлеры по методам, interceptor'ы, маппинг ошибок
  consumer/tripcommands/  # Обработчик команд из брокера, DLQ
  watch/                  # Рассылка координат подписчикам WatchTripPositions
  publisher/tripevents/   # Публикация событий о поездках
  usecase/                # Бизнес-логика
  repository/             # Репозитории (PostgreSQL)
  worker/positions/       # Сканер, очередь, worker pool
  gateway/push/           # gRPC-клиент Push Service
  infra/kafka/            # Producer и consumer-цикл (franz-go)
  infra/telemetry/        # Метрики, логирование, трейсинг
  model/                  # Доменные модели
migrations/               # SQL-миграции (goose)
```
