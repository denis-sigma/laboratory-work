# TripGo — репозиторий для лабораторных работ

Заготовка курса «Разработка микросервисов на Go». Здесь вы делаете все пять
работ: каждая следующая продолжает предыдущую, переписывать сервис с нуля не
нужно.

## Как получить проект

Для запуска версии с лабораторными работами 1–4 откройте Ubuntu в WSL:

```bash
git clone --branch homework/04 https://github.com/denis-sigma/laboratory-work.git
cd laboratory-work
```

Дальше — [`homework/docs/getting-started.md`](https://github.com/course-go-autumn-2026/course/blob/main/homework/docs/getting-started.md)
в репозитории курса: инструменты, окружение, миграции, вид сданной работы.

## Где что лежит

| Что | Где |
|---|---|
| Задания, документация, контракты | [`course-go-autumn-2026/course`](https://github.com/course-go-autumn-2026/course) |
| Слайды и записи лекций | [`lections/`](https://github.com/course-go-autumn-2026/course/tree/main/lections) |
| Как оценивают, дедлайны, порядок сдачи | [`homework/docs/grading.md`](https://github.com/course-go-autumn-2026/course/blob/main/homework/docs/grading.md) |
| Локальное окружение и утилита `tripgoctl` | [`course-go-autumn-2026/course-infra`](https://github.com/course-go-autumn-2026/course-infra) |

Задания появляются по мере курса, каждое — после своей пары лекций.

## Как сдавать

Ветка `homework/NN` от `main`, pull request в `main` своего форка, ссылка
ментору до дедлайна. Подробно — в `grading.md` репозитория курса.

## Чужие работы

Форки видны всем, включая ваши. Смотреть чужие решения, пока идёт курс, —
плохая идея: одинаковый код виден сразу, а разбираться на защите придётся
самому.

## Лабораторная работа 1

### Требования

- Go 1.27.1+
- Docker Desktop
- WSL2 Ubuntu
- tripgoctl

### Запуск окружения

```bash
tripgoctl cluster start
tripgoctl environment start
tripgoctl connect
```

`tripgoctl connect` показывает адреса сервисов стенда, в том числе
PostgreSQL, Prometheus и Redpanda Console. Используйте адреса из его вывода
для текущей лабораторной. Настоящий `.env` содержит адреса стенда.

После подключения добавьте недостающие HTTP-таймауты из `.env.example`.
Этот блок можно выполнять повторно. Он сохраняет уже заданные значения
и адреса компонентов.

```bash
while IFS='=' read -r name value; do
  if ! grep -q "^${name}=." .env; then
    printf '\n%s=%s\n' "$name" "$value" >> .env
  fi
done < <(grep -E '^HTTP_(READ|READ_HEADER|WRITE|IDLE)_TIMEOUT=' .env.example | tr -d '\r')
```

Если `tripgoctl` пересоздал `.env`, повторите этот блок перед запуском.

### Миграции

```bash
make migrate
```

### Запуск сервиса

```bash
make run
```

HTTP-сервер слушает адрес из `HTTP_ADDR`, а gRPC-сервер — из `GRPC_ADDR`.
Оставьте терминал с `make run` открытым.

### Проверка

```bash
curl http://localhost:8080/health
curl http://localhost:8080/ready
```

### Тесты

```bash
make test
```

### Генерация API

```bash
make generate
```

### Переменные окружения

Настройки описаны в `.env.example`.

Настоящий `.env` создаётся локальным окружением и в Git не добавляется.

### Решения

- Для транзакций выбран уровень изоляции `ReadCommitted`: для операций этой
  работы достаточно видеть только зафиксированные данные, а PostgreSQL
  блокирует конфликтующие изменения строк.
- `TxManager` открывает транзакцию и кладёт её в `context.Context`. Репозитории
  берут исполнителя запросов из контекста: при наличии транзакции используют её,
  иначе работают через пул соединений.
- Создание поездки и запись первого перехода статуса выполняются внутри одной
  транзакции. Ошибка любой вставки приводит к откату обеих операций.
- Запрет двух активных поездок одного водителя обеспечивается частичным
  уникальным индексом `trips_active_driver_uidx` по `driver_id` для строк со
  статусом `active`. Ошибка PostgreSQL `23505` преобразуется в `driver_busy`.

Для запуска в `.env` должны быть заданы `HTTP_ADDR`, `LOG_LEVEL`,
`SHUTDOWN_TIMEOUT`, `DATABASE_URL`, `DATABASE_MAX_CONNS`, `DATABASE_MIN_CONNS`,
`DATABASE_MAX_CONN_LIFETIME`, `DATABASE_CONNECT_TIMEOUT`,
`DATABASE_QUERY_TIMEOUT`, а также таймауты HTTP-сервера:
`HTTP_READ_TIMEOUT`, `HTTP_READ_HEADER_TIMEOUT`, `HTTP_WRITE_TIMEOUT` и
`HTTP_IDLE_TIMEOUT`.

## Лабораторная работа 2

### Архитектура

Сервис разделён на слои:

- `internal/domain` — доменные модели и ошибки;
- `internal/usecase` — бизнес-логика поездок и интерфейсы зависимостей;
- `internal/repository` — работа с данными поездок;
- `internal/infra` — PostgreSQL, транзакции, логирование, трассировка и метрики;
- `internal/transport/http` — HTTP-обработчики, middleware и преобразование ошибок;
- `internal/container` — сборка зависимостей приложения.

Зависимости создаются в `internal/container`. Бизнес-логика не зависит напрямую
от PostgreSQL, HTTP и OpenTelemetry.

### HTTP middleware

Middleware подключены в следующем порядке:

```text
Recover → Tracing → Logging → Metrics → HTTP router
```

- `Recover` перехватывает `panic` и возвращает `500`;
- `Tracing` создаёт OpenTelemetry trace для HTTP-запроса;
- `Logging` записывает метод, путь, статус, длительность, `trace_id` и `span_id`;
- `Metrics` записывает длительность, количество активных запросов и HTTP-статус.

### Observability

Сервис использует OpenTelemetry:

- трассировки отправляются в Jaeger через OTLP;
- HTTP-запросы и PostgreSQL-запросы представлены отдельными spans;
- метрики отправляются в Prometheus через OTel Collector;
- логи выводятся в JSON-формате через `log/slog`;
- бизнес-метрики показывают количество созданных и завершённых поездок.

Основные метрики:

```text
http_server_request_duration_seconds
http_server_active_requests
tripgo_trips_created_total
tripgo_trips_completed_total
```

### Проверка лабораторной работы 2

```bash
make test
make test-integration
make lint
```

Проверка HTTP-метрик в Prometheus:

```promql
http_server_request_duration_seconds_count
```

Проверка бизнес-метрик:

```promql
tripgo_trips_created_total
tripgo_trips_completed_total
```

## Лабораторная работа 3

В проект добавлены координаты поездок, миграция `trip_positions`, атомарное сохранение
с защитой от устаревших данных, HTTP-клиент Push Service, периодический scanner,
bounded queue и worker pool фиксированного размера. Фоновые компоненты запускаются
через контейнер и корректно останавливаются при завершении сервиса.

Проверка:

```bash
make migrate
go test ./...
go test -race ./...
make test-integration
make lint
```

Инструменты observability доступны по адресам:

```text
Jaeger:     http://localhost:22686
Prometheus: http://localhost:22909
Grafana:    http://localhost:22300
```

## Лабораторная работа 4: gRPC и события

В этой лабораторной работе добавлены:

- protobuf-контракты для `TripService` и `PushService`;
- gRPC API поездок: `CreateTrip`, `GetTrip`, `FinishTrip`, `AddPosition`, `ListPositions`;
- gRPC interceptors для recovery, логирования, tracing и метрик;
- gRPC-клиент Push Service без изменения интерфейса usecase;
- публикация `TripCompletedEvent` в Kafka topic `trip.events.v1`;
- consumer команд из `trip.commands.v1` с manual commit;
- идемпотентность команд через таблицу `processed_commands`;
- DLQ `trip.commands.v1.dlq` для невалидных и необработанных сообщений;
- метрики публикации событий, обработки команд, задержки consumer и gRPC-запросов.

### Kafka-контракт

| Topic | Key | Consumer group | Назначение |
| --- | --- | --- | --- |
| `trip.events.v1` | `trip_id` | — | события завершения поездок |
| `trip.commands.v1` | `driver_id` | `trip-service` | команды создания поездок |
| `trip.commands.v1.dlq` | исходный key | — | сообщения с ошибкой обработки |

Команда создаётся идемпотентно: запись в `processed_commands` и создание поездки выполняются в одной транзакции. Повторная команда не создаёт вторую поездку. После успешной обработки consumer фиксирует Kafka offset. Для DLQ сохраняются заголовки `dlq.reason`, `dlq.error`, `dlq.original_topic`, `dlq.original_partition`, `dlq.original_offset` и `dlq.occurred_at`.

Публикация события выполняется после успешного завершения поездки. Ошибка публикации логируется и отражается в метриках, но не откатывает уже завершённую поездку.

### Проверки ЛР4

```bash
make generate
go test -race ./...
make test-integration
make lint
```

### Задания со звёздочкой

- `WatchTripPositions` открывает gRPC-поток новых координат активной поездки.
  Подписчики получают точки после сохранения через HTTP или gRPC. Историю
  можно получить через `ListPositions`. Для каждого подписчика выделена
  очередь из 16 точек. При переполнении поток завершается с
  `RESOURCE_EXHAUSTED`. Завершение поездки и остановка сервиса закрывают
  потоки штатно. Отмена запроса снимает подписку.
- gRPC принимает и передаёт W3C TraceContext через метаданные. Kafka producer
  передаёт контекст через заголовки сообщения, consumer извлекает его перед
  обработкой. Интеграционный тест публикует команду в отдельный топик и проверяет
  цепочку `publish → consume → PostgreSQL` с одним `trace_id`.

Открыть подписку на существующую активную поездку:

```bash
grpcurl -plaintext -d '{"trip_id":"<UUID поездки>"}' \
  localhost:9091 tripgo.trip.v1.TripService/WatchTripPositions
```

Для просмотра тестового трейса в Jaeger запустите в окружении ЛР4:

```bash
TRIPGO_TEST_EXPORT_TRACES=1 GOFLAGS="-count=1 -v" make test-integration
```

Найдите в выводе теста `TestConsumerKafkaToPostgres` строку с `trace_id`
и откройте этот трейс в Jaeger.

Дополнительно вручную проверены:

- gRPC reflection и вызов `TripService/CreateTrip`;
- сообщение о завершении поездки в `trip.events.v1`;
- успешная обработка команды и запись в `processed_commands`;
- повторная команда без создания дубликата;
- отправка некорректной команды в `trip.commands.v1.dlq` с диагностическими заголовками.

### Дополнение по ЛР4: контракт и обработка ошибок

#### Маппинг ошибок

| Доменная ошибка | gRPC-код | HTTP-код |
| --- | --- | --- |
| `ErrTripNotFound` | `NOT_FOUND` | `404` |
| `ErrTripCompleted` | `FAILED_PRECONDITION` | `409` |
| `ErrDriverBusy` | `ALREADY_EXISTS` | `409` |
| ошибка валидации входа | `INVALID_ARGUMENT` | `400` |
| прочая ошибка | `INTERNAL` | `500` |

#### Kafka headers и обработка consumer

Producer `trip.events.v1` публикует JSON с ключом `trip_id` и заголовками:

```text
event_type=trip.completed
event_id=<UUID события>
content-type=application/json
```

Consumer обрабатывает команды по следующей схеме:

```text
валидная команда
  -> транзакция: trips + processed_commands
  -> commit offset

повторный command_id
  -> result=duplicate
  -> commit offset без DLQ

битый JSON / невалидные поля / driver_busy / ошибка БД
  -> запись в trip.commands.v1.dlq с шестью DLQ headers
  -> commit offset только после успешной записи в DLQ
```

При сбое записи в DLQ или коммита оффсета reader переподключается и возобновляет
чтение с подтверждённых оффсетов группы. Kafka может доставить ту же команду
повторно. Уже созданная поездка защищена `processed_commands`, а после сбоя
коммита записи в DLQ могут дублироваться.

HTTP-клиент Push Service удалён. Сервис подключается через gRPC по
`PUSH_GRPC_ADDR` и использует `PUSH_REQUEST_TIMEOUT`.

#### Где может потеряться событие

Событие публикуется после успешного commit завершения поездки в PostgreSQL.
Поэтому между commit транзакции `Finish` и `PublishTripCompleted` существует
окно отказа: при падении процесса или недоступности Kafka поездка останется
`completed` в базе, но событие не попадёт в `trip.events.v1`. Ошибка публикации
логируется и отражается в метрике, но не откатывает завершение поездки.
Надёжная повторная публикация решается transactional outbox в ЛР5.

Для генерации нужен системный `protoc`. Команда устанавливает плагины и
`mockgen` из версий в `go.mod`, затем генерирует protobuf, OpenAPI и моки.

```bash
make generate
```

## Защита проекта

[Презентация TripGo к защите (PowerPoint)](docs/exam/TripGo-defense.pptx)

Подготовьте стенд и запустите TripGo по инструкции выше. Демо использует
стандартные локальные порты `8080` для HTTP и `9091` для gRPC. Если в
`.env` заданы другие порты, подставьте их в команды. Для демо нужны
`curl` и `grpcurl`, а для нагрузочной проверки — Python 3.10 или новее.

### Демо одной поездки

**Терминал №1.** Оставьте здесь `make run`. В другом терминале проверьте
готовность сервера:

```bash
curl -fsS http://localhost:8080/health
curl -fsS http://localhost:8080/ready
```

**Терминал №2.** Создайте поездку с новым тестовым водителем через gRPC.
Если `grpcurl` ещё не установлен, выполните
`go install github.com/fullstorydev/grpcurl/cmd/grpcurl@v1.9.4`.

```bash
grpcurl_bin=$(go env GOBIN)
export PATH="$PATH:${grpcurl_bin:-$(go env GOPATH)/bin}"
DRIVER_ID=$(cat /proc/sys/kernel/random/uuid)

grpcurl -plaintext -d "{
  \"user_id\": \"5cb72c04-7650-45c9-a79b-bcdba0631e0c\",
  \"driver_id\": \"$DRIVER_ID\",
  \"start_point\": {\"latitude\": 59.9398, \"longitude\": 30.3146},
  \"end_point\": {\"latitude\": 59.929, \"longitude\": 30.3626},
  \"price\": 1450
}" localhost:9091 tripgo.trip.v1.TripService/CreateTrip
```

Ожидаемый статус — `TRIP_STATUS_ACTIVE`. Скопируйте поле `id` из ответа
и подставьте его в переменную перед запуском подписки в том же терминале.
Команда будет ждать новую точку.

```bash
TRIP_ID='подставьте ID из CreateTrip'
grpcurl -plaintext -d "{\"trip_id\":\"$TRIP_ID\"}" \
  localhost:9091 tripgo.trip.v1.TripService/WatchTripPositions
```

**Терминал №3.** Введите тот же ID и отправьте текущую координату через HTTP.
Покажите `201 Created` в терминале №3 и пришедшую точку в терминале №2.

```bash
TRIP_ID='подставьте тот же ID из CreateTrip'
curl -sS -i "http://localhost:8080/api/v1/trips/$TRIP_ID/positions" \
  -H 'Content-Type: application/json' \
  -d "{\"coordinates\":{\"latitude\":59.935,\"longitude\":30.34},\"recorded_at\":\"$(date -u +%FT%TZ)\"}"
```

Завершите поездку в терминале №3. В ответе появится
`TRIP_STATUS_COMPLETED`, а подписка в терминале №2 закроется.

```bash
grpcurl_bin=$(go env GOBIN)
export PATH="$PATH:${grpcurl_bin:-$(go env GOPATH)/bin}"
grpcurl -plaintext -d "{\"trip_id\":\"$TRIP_ID\"}" \
  localhost:9091 tripgo.trip.v1.TripService/FinishTrip
```

**Браузер.** Откройте Redpanda Console по адресу из `tripgoctl connect`.
В **Topics → `trip.events.v1` → Messages** найдите сообщение по ключу
`TRIP_ID`. Раскройте **Value** и покажите `event_type: trip.completed`
и `trip_id` той же поездки.

### HTTP под нагрузкой

Запускайте [скрипт нагрузки](docs/exam/load_test.py) при работающем TripGo в
лабораторном окружении. Каждый из 32 клиентов выполняет 50 цепочек
«создать поездку → сохранить точку → завершить поездку». Скрипт разносит
старты клиентов и планирует новую цепочку для каждого каждые 0,32 с.
В БД и Kafka остаются тестовые поездки и события.

```bash
set -o pipefail
python3 docs/exam/load_test.py | tee /tmp/tripgo-load-result.json
```

Для другого локального HTTP-порта используйте `--port`. Скрипт выводит
HTTP-статусы, число полных цепочек и p95 времени ответа со стороны клиента.
Код завершения отличен от нуля, если есть неожиданные ответы или незавершённые
цепочки.

На локальном стенде с PostgreSQL и Redpanda получены следующие результаты:

| Показатель | Результат |
|---|---:|
| Клиенты | 32 |
| Завершённые цепочки | 1600 из 1600 |
| HTTP-запросы | 4800, из них 3200 с `201` и 1600 с `200` |
| Неожиданные ответы | 0 |
| Длительность | 16,01 с |
| Средняя частота | 299,8 запроса/с |
| p95 времени ответа | 8,29 мс |

Это короткий прогон описанного сценария на лабораторном стенде.

![Вывод нагрузочного теста с 32 клиентами в WSL](docs/exam/load-32.png)

### Проверка отказа Push Service

Остановите обычный экземпляр TripGo в терминале №1 через **Ctrl+C** и
дождитесь выхода. Оставьте PostgreSQL и Kafka запущенными. Запустите TripGo
с недоступным локальным gRPC-адресом Push Service. Короткие интервалы
позволяют быстро дождаться фонового запроса.

```bash
(
  set -a
  . ./.env
  set +a
  export PUSH_GRPC_ADDR=127.0.0.1:1
  export POSITION_CHECK_INTERVAL=1s POSITION_STALE_AFTER=1s
  go run ./cmd/trip-service
)
```

Создайте новую поездку по сценарию демо и пока не отправляйте координату.
Дождитесь в логе воркера ошибки `Unavailable` для её `trip_id`. В
терминале №3 введите ID и проверьте список точек:

```bash
TRIP_ID='подставьте ID новой поездки'
curl -fsS "http://localhost:8080/api/v1/trips/$TRIP_ID/positions"
```

Список будет пуст. Затем отправьте точку через HTTP, повторите запрос
списка и завершите поездку по сценарию демо. В проверке `/ready` вернул
`200`, создание и добавление точки — `201`, завершение — `200`. До
ручной отправки точек было 0, после появилась 1. При таком отказе TripGo
продолжает принимать запросы поездки. Карта ждёт новую точку от водителя.
После проверки остановите этот экземпляр через **Ctrl+C** и запустите
обычный `make run`. Параметры отказа действуют только внутри показанного
блока запуска.

![Вывод проверки отказа Push Service в WSL](docs/exam/push-failure.png)

Дополнительные результаты на GitHub:

- [ЛР2: тесты, метрики и трейсы](https://github.com/denis-sigma/laboratory-work/pull/2).
- [ЛР3: EXPLAIN и метрики пула под нагрузкой](https://github.com/denis-sigma/laboratory-work/pull/3#issuecomment-7225123200).
- [ЛР4: интеграционные проверки и скриншот DLQ](https://github.com/denis-sigma/laboratory-work/pull/4).
