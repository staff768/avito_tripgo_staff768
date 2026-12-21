# Trip Service

Сервис TripGo создаёт и завершает поездки, принимает координаты водителя и отдаёт
маршрут. В лабораторной работе 3 добавлен фоновый опрос активных поездок без
свежих координат. Данные хранятся в PostgreSQL.

Лабораторная работа 2: разделение кода на слои, тесты, линтер, логи, метрики и
трейсы. API и схема БД остались как в первой работе. Задание со звёздочкой —
мутационное тестирование домена и usecase — выполнено.

В лабораторной работе 4 добавлены gRPC API и обмен сообщениями через Kafka.
Опрос координат использует gRPC-клиент Push Service. Задания со звёздочкой
добавляют поток координат и сквозную трассировку Kafka.

В лабораторной работе 5 добавлены повторы исходящих вызовов, ограничение
частоты запросов к Push Service и circuit breaker со звёздочкой. Выбран вариант B
с кешем поездок в памяти. При повторных открытиях одной поездки кеш
снижает нагрузку на PostgreSQL без дополнительного сервиса.

## Запуск

Нужны Go 1.27.1 или новее и `tripgoctl`. Окружение лабораторной 5 поднимает
PostgreSQL, Redpanda, телеметрию и заглушку Push Service. Проверить адреса
компонентов можно через `tripgoctl connect`.

```bash
tripgoctl cluster start
tripgoctl environment start
tripgoctl connect

make migrate
make run
```

Конфигурация только из окружения. `.env` дополняет уже заданные переменные и
не публикуется. Для запуска нужны `DATABASE_URL`, `OTEL_EXPORTER_OTLP_ENDPOINT`,
`PUSH_GRPC_ADDR` и `BROKER_BROKERS`. При старте сервис проверяет подключение
к PostgreSQL. HTTP и gRPC могут обслуживать запросы при недоступности брокера.

HTTP слушает `localhost:8080`, gRPC — `localhost:9091`. При Ctrl+C оба
транспорта дожидаются текущих запросов. Затем останавливаются фоновый пул,
Kafka consumer и очистка кеша, после чего закрываются клиенты и пул БД. Общий бюджет задаёт
`SHUTDOWN_TIMEOUT`.

## Переменные окружения

| Переменная | По умолчанию | Что настраивает |
|---|---|---|
| `HTTP_ADDR` | `:8080` | адрес HTTP-сервера |
| `HTTP_READ_TIMEOUT` | `5s` | таймаут чтения запроса |
| `HTTP_READ_HEADER_TIMEOUT` | `3s` | таймаут чтения заголовков |
| `HTTP_WRITE_TIMEOUT` | `10s` | таймаут записи ответа |
| `HTTP_IDLE_TIMEOUT` | `60s` | время жизни keep-alive соединения |
| `GRPC_ADDR` | `:9091` | адрес gRPC-сервера |
| `SHUTDOWN_TIMEOUT` | `10s` | бюджет на graceful shutdown |
| `LOG_LEVEL` | `info` | уровень логов |
| `DATABASE_URL` | — | **обязательная**, строка подключения к PostgreSQL |
| `DATABASE_MAX_CONNS` | `10` | максимум соединений в пуле |
| `DATABASE_MIN_CONNS` | `2` | минимум соединений в пуле |
| `DATABASE_MAX_CONN_LIFETIME` | `30m` | время жизни соединения |
| `DATABASE_CONNECT_TIMEOUT` | `5s` | таймаут подключения к БД на старте |
| `DATABASE_QUERY_TIMEOUT` | `3s` | таймаут запроса, BEGIN, COMMIT и ROLLBACK |
| `OTEL_SERVICE_NAME` | `trip-service` | имя сервиса в телеметрии |
| `OTEL_RESOURCE_ATTRIBUTES` | из `.env` | namespace и окружение сервиса |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | — | **обязательная**, адрес коллектора |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `http/protobuf` | протокол OTLP: HTTP/protobuf или gRPC |
| `OTEL_TRACES_SAMPLER` | `parentbased_always_on` | стратегия сэмплирования трейсов |
| `OTEL_TRACES_SAMPLER_ARG` | `1` | доля запросов для стратегий traceidratio |
| `OTEL_METRIC_EXPORT_INTERVAL_DURATION` | `5s` | период отправки метрик |
| `SERVICE_VERSION` | `local` | версия сборки в телеметрии |
| `PUSH_GRPC_ADDR` | из `.env` | адрес gRPC Push Service |
| `BROKER_BROKERS` | из `.env` | адреса брокеров через запятую |
| `BROKER_REQUEST_TIMEOUT` | `3s` | таймаут публикации, коммита оффсетов и чтения лага |
| `TRIP_EVENTS_TOPIC` | `trip.events.v1` | топик событий |
| `TRIP_COMMANDS_TOPIC` | `trip.commands.v1` | топик команд |
| `TRIP_COMMANDS_DLQ_TOPIC` | `trip.commands.v1.dlq` | топик необработанных команд |
| `CONSUMER_GROUP` | `trip-service` | группа Kafka consumer |

Пример — в [`.env.example`](.env.example). Адреса БД и коллектора берутся из
рабочего `.env`, созданного `tripgoctl`. Некорректные таймауты, лимиты пула,
уровень логов и настройки OTel проверяются при старте.

## Makefile

| Цель | Что делает |
|---|---|
| `make generate` | генерация OpenAPI, protobuf, gRPC и gomock |
| `make migrate` | накатить миграции (`goose up`) |
| `make migrate-down` | откатить последнюю миграцию |
| `make migrate-status` | состояние миграций |
| `make run` | запустить сервис |
| `make build` | собрать бинарь в `bin/trip-service` |
| `make lint` | проверить код через golangci-lint |
| `make test` | все тесты, включая PostgreSQL и Redpanda, с `-race -count=2` и отчётом о покрытии |
| `make test-integration` | интеграционные тесты PostgreSQL и Redpanda с `-race -count=2` |
| `make test-mutation` | мутационные тесты домена и usecase |

Для `make lint` нужен `golangci-lint` v2.15.0:

```bash
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
```

OpenAPI генерируется через `oapi-codegen`, моки — через `go:generate`.
Для protobuf нужен `protoc` в `PATH`. Версии Go-генераторов закреплены в `go.mod`.

## API

| Метод | Путь | Ответы |
|---|---|---|
| `POST` | `/api/v1/trips` | `201`, `400`, `409`, `500` |
| `GET` | `/api/v1/trips/{tripId}` | `200`, `400`, `404`, `500` |
| `POST` | `/api/v1/trips/{tripId}/finish` | `200`, `400`, `404`, `409`, `500` |
| `POST` | `/api/v1/trips/{tripId}/positions` | `201`, `400`, `404`, `409`, `500` |
| `GET` | `/api/v1/trips/{tripId}/positions` | `200`, `400`, `404`, `500` |
| `GET` | `/health` | `200` |
| `GET` | `/ready` | `200`, `503` |

Источник истины — [OpenAPI-контракт](contracts/openapi/trip-service.openapi.yaml).
Типы и серверные интерфейсы генерируются из него и руками не правятся.

Ошибки — по RFC 9457 в `application/problem+json`, клиент смотрит на `code`:

| HTTP | `code` |
|---|---|
| `400` | `invalid_request` |
| `404` | `trip_not_found` |
| `409` | `trip_completed` |
| `409` | `driver_busy` |
| `500` | `internal_error` |

Успешные ответы — `application/json`. `/health` и `/ready` отдают `HealthResponse`
и в успешном, и в ошибочном случае.

```bash
curl -sS -X POST localhost:8080/api/v1/trips \
  -H 'content-type: application/json' \
  -d '{"user_id":"5cb72c04-7650-45c9-a79b-bcdba0631e0c",
       "driver_id":"8860b315-ec86-42eb-a17c-7c163d721ff5",
       "start_point":{"latitude":59.9398,"longitude":30.3146},
       "end_point":{"latitude":59.9290,"longitude":30.3626},
       "price":1450}'
```

Для следующих запросов подставь `id` из ответа:

```bash
TRIP_ID='<id из ответа>'
curl -sS localhost:8080/api/v1/trips/$TRIP_ID
curl -i -X POST localhost:8080/api/v1/trips/$TRIP_ID/finish
```

### gRPC

`tripgo.trip.v1.TripService` предоставляет `CreateTrip`, `GetTrip`, `FinishTrip`,
`AddPosition` и `ListPositions`. Они вызывают те же usecase, что и HTTP.
`ListPositions` возвращает весь маршрут по `trip_id` в том же порядке, что HTTP.
Контракт использует `google.protobuf.Timestamp` и целые рубли в `int64`.

| Ошибка | gRPC | HTTP |
|---|---|---|
| Валидация | `INVALID_ARGUMENT` | `400` |
| Поездка не найдена | `NOT_FOUND` | `404` |
| Поездка завершена | `FAILED_PRECONDITION` | `409` |
| Водитель занят | `ALREADY_EXISTS` | `409` |
| Прочее | `INTERNAL` | `500` |

Reflection и стандартный gRPC Health Check позволяют вызвать сервис через
`grpcurl`. В последнем запросе используй `TRIP_ID` из примера HTTP.

```bash
grpcurl -plaintext localhost:9091 list
grpcurl -plaintext -d '{"service":"tripgo.trip.v1.TripService"}' \
  localhost:9091 grpc.health.v1.Health/Check
grpcurl -plaintext -d "{\"trip_id\":\"$TRIP_ID\"}" \
  localhost:9091 tripgo.trip.v1.TripService/GetTrip
```

Контракт — в [trip_service.proto](contracts/proto/trip/v1/trip_service.proto).

#### Подписка на координаты

`WatchTripPositions` открывает поток новых точек активной поездки. Точка
попадает в подписки этого экземпляра сервиса после коммита, независимо от
того, сохранил её HTTP или gRPC. Историю маршрута можно получить через
`ListPositions`.

Сохранение и завершение одной поездки выполняются по очереди внутри процесса.
Так успешная запись точки успевает попасть в буферы до закрытия подписок.

У каждого подписчика буфер на 16 точек. При переполнении его поток завершается
с `RESOURCE_EXHAUSTED`, остальные продолжают получать координаты. После
`FinishTrip` или HTTP-завершения сервер даёт до секунды на отправку точек
из буфера и закрывает поток. Отмена запроса и остановка сервиса тоже закрывают
подписку. Для уже завершённой поездки новый запрос вернёт `FAILED_PRECONDITION`.

Создай активную поездку и подставь её UUID вместо `TRIP_ID`. Запусти команду
в двух терминалах.

```bash
grpcurl -plaintext -d "{\"trip_id\":\"$TRIP_ID\"}" \
  localhost:9091 tripgo.trip.v1.TripService/WatchTripPositions
```

В третьем терминале с тем же `TRIP_ID` сохрани координату, затем заверши
поездку. Оба потока получат её и завершатся.

```bash
curl -fsS "http://localhost:8080/api/v1/trips/$TRIP_ID/positions" \
  -H 'content-type: application/json' \
  -d "{\"coordinates\":{\"latitude\":59.94,\"longitude\":30.31},\"recorded_at\":\"$(date -u +%FT%TZ)\"}"
curl -fsS -X POST "http://localhost:8080/api/v1/trips/$TRIP_ID/finish"
```

## Архитектура

| Пакет | Назначение |
|---|---|
| `cmd/trip-service` | конфигурация, запуск и обработка сигналов остановки |
| `internal/container` | создание и связывание зависимостей |
| `internal/domain/trip` | валидация, статусы, переходы и доменные ошибки |
| `internal/model` | структуры, передаваемые между слоями |
| `internal/usecase/trip/{create,get,finish,positions}` | бизнес-операции поездок и маршрута |
| `internal/http` | хендлеры по действиям, роутер, middleware и маппинг ошибок |
| `internal/grpc` | RPC-хендлеры, конвертация protobuf, интерсепторы и маппинг ошибок |
| `internal/consumer/tripcommands` | разбор и обработка команд, отправка в DLQ |
| `internal/repository/trip` | SQL-запросы поездок, точек маршрута и истории статусов |
| `internal/worker/positions` | сканер, очередь и пул воркеров |
| `internal/gateway/push` | gRPC-клиент Push Service, token bucket и circuit breaker |
| `internal/infra/retry` | общая политика повторов Push и Kafka |
| `internal/infra/cache` | шардированный кеш поездок |
| `internal/infra` | PostgreSQL, менеджер транзакций, Kafka, часы и телеметрия |
| `internal/generated` | код из OpenAPI и protobuf |

Хендлеры знают только интерфейсы своих usecase. Usecase работают с доменом и
получают внешние зависимости через интерфейсы. Домен не импортирует HTTP,
драйвер БД или OpenTelemetry. Ограничения импортов проверяет `depguard`.

Интерфейсы неэкспортируемые и лежат в `contract.go` у потребителя: он определяет,
какие методы ему нужны. Моки генерируются рядом в `mocks_test.go`. Конкретные
реализации связываются в контейнере, который вызывается из `main`.

## Решения

### Домен и ошибки

В домене находятся валидация поездки и переход `active → completed`. Метод
`Finish` проверяет статус и выставляет время завершения. HTTP-хендлер разбирает
запрос и преобразует ответ; доменные ошибки переводятся в `Problem` в одном
пакете `internal/http/domainerror`. Внутренние ошибки БД в ответ не попадают.

### Транзакции и конкурентные запросы

Менеджер транзакций находится в `internal/infra/postgres/transaction`.
`Do` открывает транзакцию с уровнем `read committed` и передаёт её через контекст.
Успешный вызов заканчивается COMMIT, ошибка — ROLLBACK. При панике транзакция
откатывается, затем паника передаётся дальше. Для отката используется
`context.WithoutCancel` с таймаутом, вложенный `Do` присоединяется к текущей
транзакции.

Создание и завершение поездки записывают данные в `trips` и
`trip_status_history` внутри одного `Do`. Если запись истории падает, изменение
поездки тоже откатывается.

Две активные поездки одного водителя запрещает уникальный частичный индекс.
Его нарушение переводится в `409 driver_busy`. Два одновременных завершения
защищены условием `status = 'active'` в UPDATE: строку изменит только один запрос,
второй получит `409 trip_completed`, время завершения не перезапишется.

Координата сохраняется вместе с `trips.last_position_at` в одном `Do`. Условный
`UPDATE` блокирует активную строку до commit и сериализует запись с завершением
поездки. `GREATEST` сохраняет максимальное время устройства при запоздалой
доставке. Маршрут возвращается по возрастанию `recorded_at`, затем `id`.

### `/health` и `/ready`

`/health` не ходит в БД и отвечает, пока работает процесс. `/ready` пингует БД
с таймаутом `DATABASE_QUERY_TIMEOUT` и отдаёт `503`, если она недоступна.

## Опрос устаревших поездок

```text
сканер → ограниченная приоритетная очередь → воркеры → Push Service
```

Один сканер на каждом тике читает из PostgreSQL устаревшие активные поездки
порциями. Запрос сравнивает `COALESCE(last_position_at, started_at)` с порогом
свежести в SQL. Курсор содержит время и UUID последней прочитанной поездки.
Частичный индекс по этим полям поддерживает сортировку и запрос с продолжением.

Воркер берёт поездку, которая дольше всего ждёт координату. Сохранение точки
удаляет ожидающую задачу из очереди и сразу освобождает место. Синхронизированный
список задач защищает от дубликатов среди ожидающих и выполняемых задач.

При заполнении очереди более старая поездка вытесняет самую свежую задачу.
При равном или более свежем времени дропается новая задача. Сканер учитывает
дропнутую поездку в `result=dropped`, пишет `Warn` и завершает текущий тик.
Следующий тик начинается с первой порции. Воркеры вызывают `SendPush` по gRPC
с таймаутом на каждый вызов. Push-гейтвей использует одно соединение для всех
воркеров. Период сканера задаёт расписание повторных опросов.

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `POSITION_CHECK_INTERVAL` | `30s` | период проверки |
| `POSITION_STALE_AFTER` | `60s` | порог устаревания координаты |
| `POSITION_WORKERS` | `4` | число воркеров |
| `POSITION_QUEUE_SIZE` | `100` | ёмкость приоритетной очереди |
| `POSITION_SCAN_BATCH_SIZE` | `100` | максимальное число строк на SQL-запрос |
| `PUSH_GRPC_ADDR` | из `.env` | обязательный адрес gRPC Push Service |
| `PUSH_REQUEST_TIMEOUT` | `1s` | общий бюджет задачи с повторами и ожиданием |
| `SHUTDOWN_TIMEOUT` | `10s` | общий бюджет остановки |

Планы первой порции и запроса с курсором проверены на 10 000 поездок.
[EXPLAIN (ANALYZE)](reports/lab3/explain.txt)

Нагрузочный прогон приоритетной очереди проводился с 200 активными поездками,
четырьмя воркерами и очередью на 10 задач.
[Графики Prometheus](screenshots/lab3-position-worker-pool.jpg)

## Устойчивость

Вызовы Push и публикация в Kafka, включая DLQ, используют одну политику повторов.
Номер первой задержки равен нулю. Базовая задержка равна
`min(max, initial × multiplier^n)`. К ней добавляется случайное отклонение
в пределах заданной доли, итоговая пауза ограничена сверху значением `max`.
При штатных настройках первая пауза составляет 80–120 мс, вторая 160–240 мс.
Jitter распределяет повторы воркеров во времени.

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `PUSH_RETRY_MAX_ATTEMPTS` | `3` | максимум попыток с учётом первой |
| `PUSH_BACKOFF_INITIAL` | `100ms` | первая базовая задержка |
| `PUSH_BACKOFF_MAX` | `2s` | потолок вычисленной задержки |
| `PUSH_BACKOFF_MULTIPLIER` | `2.0` | множитель роста |
| `PUSH_BACKOFF_JITTER` | `0.2` | доля случайного отклонения |
| `PUSH_RATE_LIMIT_RPS` | `20` | пополнение токенов за секунду |
| `PUSH_RATE_LIMIT_BURST` | `40` | вместимость корзины |
| `PUSH_BREAKER_FAILURES` | `5` | последовательные временные ошибки до открытия |
| `PUSH_BREAKER_OPEN_TIMEOUT` | `10s` | пауза перед пробами |
| `PUSH_BREAKER_SUCCESSES` | `2` | успешные пробы до закрытия |

Для Push общий бюджет задаёт `PUSH_REQUEST_TIMEOUT`, для публикации в Kafka —
`BROKER_REQUEST_TIMEOUT`. Перед попыткой оставшееся время делится на число
оставшихся попыток. Паузы тоже входят в бюджет. Отмена контекста прерывает
ожидание. Повтор сохраняет исходный `request_id` или `event_id`.

Push вызывается по gRPC. Повторяем таймауты, `DEADLINE_EXCEEDED`, `UNAVAILABLE`,
`INTERNAL` и `RESOURCE_EXHAUSTED`. Для последнего, аналога HTTP 429, значение
`retry-after` из заголовков или трейлеров gRPC задаёт паузу в секундах или
дату HTTP. Общий дедлайн сохраняется. `INVALID_ARGUMENT` и другие ошибки
входных данных требуют исправления запроса, повторять их бессмысленно.
В Kafka повторяем временные ошибки брокера и сети, отмеченные franz-go,
и таймауты доставки. Ошибка прав доступа завершает публикацию сразу.

Каждая попытка Push проходит через общий для воркеров circuit breaker.
В `closed` он считает временные ошибки подряд. В `open` воркер возвращает
ошибку без сетевого вызова. По окончании паузы следующий запрос переводит
брейкер в `half-open`. Число одновременных проб ограничено оставшимся числом
нужных успехов. При сбое пробы брейкер снова открывается. После нужного числа
успехов он закрывается. Ответы от вызовов предыдущего состояния не меняют счётчики.

Перед каждым выходом в сеть воркер берёт токен из общей корзины. Под мьютексом
она пополняется на `RPS × прошедшие секунды` до `burst`. Если токена нет,
воркер сразу освобождается, а задача учитывается как ошибка. Это оставляет
воркеров доступными для остальных поездок. Сканер вернётся к поездке на следующем
тике, если координаты по-прежнему устарели. Локальный отказ лимитера не считается
ошибкой Push для брейкера.

### Проверка отказов Push

Для быстрого прогона после миграций запусти сервис с короткими интервалами.

```bash
POSITION_CHECK_INTERVAL=1s POSITION_STALE_AFTER=2500ms PUSH_RATE_LIMIT_RPS=5 \
  PUSH_RATE_LIMIT_BURST=6 PUSH_BREAKER_OPEN_TIMEOUT=4s go run ./cmd/trip-service
```

Во втором терминале создай несколько поездок с разными водителями без координат.
Команда ниже включает задержку и ошибки. После наблюдения за метриками выполни
второй запрос для сброса. Для отдельной проверки брейкера задай
`{"fail_rate":1,"latency_ms":0}` и снова сбрось настройки.

```bash
source .env
ADMIN=${PUSH_ADMIN_URL:-$PUSH_HTTP_URL}
curl -fsS -X POST "$ADMIN/admin/behaviour" -H 'content-type: application/json' \
  -d '{"fail_rate":0.5,"latency_ms":2000}'
```

```bash
curl -fsS -X POST "$ADMIN/admin/behaviour" -H 'content-type: application/json' \
  -d '{"fail_rate":0,"latency_ms":0}'
```

Сравни `rpc.client.duration`, длину очереди и число занятых воркеров.
В `open` счётчик сетевых вызовов перестаёт расти до пробного запроса.
После восстановления виден переход из `half-open` в `closed`.

## Вариант B. In-memory кеш поездок

HTTP GET поездки и gRPC `GetTrip` читают через общий кеш. В транзакциях
используется PostgreSQL напрямую. Кеш локален для экземпляра сервиса.
При нескольких репликах изменения на другой реплике могут быть видны с задержкой до TTL.

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `CACHE_SHARDS` | `16` | количество независимых шардов |
| `CACHE_MAX_ENTRIES` | `10000` | общий предел записей, минимум по одной на шард |
| `CACHE_TTL` | `30s` | срок жизни с момента загрузки и период фоновой очистки |

Хеш UUID выбирает шард. У каждого шарда свой мьютекс, таблица и список LRU.
Лимит делится поровну, остаток распределяется по одной записи на шард.
Чтение перемещает запись в начало списка без продления TTL. При заполнении
шарда вытесняется запись из конца списка. Просроченные записи удаляются
при чтении и одной фоновой горутиной на весь кеш.

При одновременном промахе по одному UUID первый запрос идёт в БД без удержания
мьютекса. Остальные ждут общий результат или отмену своего контекста.
Ошибки не кешируются. После коммита создания (включая команды Kafka),
сохранения точки или завершения поездки ключ удаляется. Начатое до сброса
чтение уже не может записать старое значение обратно.

Для проверки укажи `TRIP_ID` новой активной поездки. При последовательных
запросах в пределах TTL ожидается один промах и 99 попаданий. Сравни число
операций SELECT по `trips` в `db.client.operation.duration` с числом GET.
Последний запрос должен сразу показать `completed`.

```bash
TRIP_URL="http://localhost:8080/api/v1/trips/$TRIP_ID"
for i in {1..100}; do
  curl -fsS "$TRIP_URL" -o /dev/null || break
done
curl -fsS -X POST "$TRIP_URL/finish"
curl -fsS "$TRIP_URL"
```

## Kafka

| Топик | Сообщение | Ключ | Заголовки |
|---|---|---|---|
| `trip.events.v1` | `trip.completed` | `trip_id` | `event_type`, `event_id`, `content-type: application/json` |
| `trip.commands.v1` | `CreateTripCommand` | `driver_id` | `content-type: application/json` |
| `trip.commands.v1.dlq` | исходная команда | исходный ключ | исходные заголовки и `dlq.*` |

Сервис публикует событие после коммита завершения поездки. UUID события совпадает
в теле и заголовке. При ошибке публикации сервис пишет лог уровня `Error` и
увеличивает `tripgo.events.published{result="error"}`. Клиент получает успешный
ответ. Событие может потеряться между коммитом PostgreSQL и записью в Kafka,
например при падении процесса или недоступности брокера. Для устранения этого
окна понадобился бы transactional outbox.

Consumer группы `trip-service` обрабатывает разные партиции параллельно,
до восьми записей на опрос. Внутри партиции он обрабатывает записи по оффсету.
Ключ `driver_id` сохраняет порядок команд одного водителя. PostgreSQL хранит
`command_id` в `processed_commands` в одной транзакции с созданием поездки.
При повторной доставке результат — `duplicate`, и consumer коммитит оффсет.

Битый JSON, ошибка валидации или ошибка создания поездки приводят к
публикации сообщения в DLQ. Consumer сохраняет тело и ключ и добавляет
`dlq.reason`, `dlq.error`, `dlq.original_topic`, `dlq.original_partition`,
`dlq.original_offset` и `dlq.occurred_at`. Оффсет коммитится после успешной
обработки, дубликата или подтверждённой записи в DLQ. Если запись в DLQ либо
коммит недоступны, неподтверждённый оффсет остаётся доступен для повторной доставки.

Проверка через Redpanda Console по адресу из `tripgoctl connect`. Открой
`trip.commands.v1`, выбери **Produce record**, задай ключ равным `driver_id`,
формат значения JSON и заголовок `content-type: application/json`. Для нового
прогона подставь свежие UUID команды и водителя.

```json
{
  "command_id": "3a7c1e55-2f90-4b6d-9a11-6d4e0f2b8c73",
  "user_id": "5cb72c04-7650-45c9-a79b-bcdba0631e0c",
  "driver_id": "8860b315-ec86-42eb-a17c-7c163d721ff5",
  "start_point": {"latitude": 59.9398, "longitude": 30.3146},
  "end_point": {"latitude": 59.9290, "longitude": 30.3626},
  "price": 1450,
  "issued_at": "2026-09-25T13:00:00Z"
}
```

После первой отправки лог `trip created` содержит UUID поездки. При повторе
с тем же `command_id` увеличивается счётчик `result=duplicate`. Для проверки
DLQ отправь значение `{` в режиме Text. Открой `trip.commands.v1.dlq` и
проверь исходное тело и заголовки. После завершения созданной поездки её событие
должно появиться в `trip.events.v1`.

Скриншот тестовой записи с заголовками — в `screenshots/lab4-dlq.jpg`.

## Тесты

Unit-тесты проверяют доменные правила, usecase с gomock, валидацию, маппинг
ошибок и хендлеры через httptest. Тесты пула используют управляемый тикер и
`goleak`. `make test` создаёт `coverage.out` и печатает покрытие.

Для интеграционных тестов нужна БД из `.env` или `DATABASE_URL` с правом создавать
схемы. Тесты отделены тегом `integration`. Каждый тест создаёт отдельную схему,
применяет миграции через Goose и удаляет схему после проверки. Проверяются
жизненный цикл поездки, конфликты, конкурентные операции, выборка устаревших
поездок, продолжение между порциями с одинаковым временем, порядок точек
и атомарность сохранения координат.
Данные основной схемы не затрагиваются.

Тесты gRPC запускают пять методов через сетевой интерфейс gRPC в памяти.
Kafka-интеграция использует `BROKER_BROKERS` и временные топики, автоматически
проверяет дубликат, конфликт активного водителя, DLQ, обработку следующей команды
и закоммиченный оффсет. Она также проверяет родительские связи спанов
`publish → consume → INSERT trips`. Тесты подписок проверяют рассылку нескольким
клиентам, завершение поездки, отключение, остановку сервиса и переполнение при
заблокированной отправке. Перед `make test` подними окружение лабораторной 5.

Тесты ЛР 5 используют виртуальное время `testing/synctest`. В
`internal/usecase/trip/get/cache_test.go` один мок репозитория обслуживает
100 одновременных промахов. Там же проверяются TTL, LRU, инвалидация во время
чтения и остановка очистки с `goleak`. Отдельно измерить покрытие кеша можно
через `go test -race -coverpkg=./internal/infra/cache ./internal/usecase/trip/get`.

Для мутационных тестов нужны Python 3 и закреплённая версия `go-mutesting`.
Команда установки, результаты до/после и разбор всех выживших мутаций —
в [отчёте](reports/mutation/README.md).

## Логи, метрики и трейсы

Middleware идут в порядке `Recover → Tracing → Logging → Metrics → router`.
На HTTP-запрос пишется одна JSON-запись в stdout: метод, шаблон маршрута, статус,
длительность, `trace_id` и `span_id`. Создание и завершение поездки логируются
отдельно после commit. Recover ловит панику, пишет стек и отдаёт
`500 internal_error`.

HTTP инструментирован через `otelhttp`, пул БД — через `otelpgx`. Контекст
передаётся через W3C TraceContext. Трейсы и метрики уходят по OTLP в коллектор.

В gRPC входящий контекст читается из метаданных, в том числе у
`WatchTripPositions`. Исходящий Push-вызов передаёт контекст через те же
метаданные. Kafka producer записывает контекст спана `publish` в
`traceparent` и, при наличии, `tracestate`. Consumer извлекает эти заголовки
до запуска `consume`, поэтому операции PostgreSQL продолжают тот же трейс.
При отправке в DLQ исходные заголовки сохраняются. Новый `traceparent`
добавляется последним и указывает на спан публикации в DLQ.

Для проверки полной цепочки интеграционный тест отправляет
`CreateTripCommand` через этот producer и сверяет спаны после чтения из
Redpanda. В локальном окружении Jaeger открывается по адресу из
`tripgoctl connect`. Если отправить команду через Console, спаны `consume` и
PostgreSQL будут видны в Jaeger по `trace_id` из лога `trip created`.

| Метрика | Тип |
|---|---|
| `http.server.request.duration` | histogram |
| `http.server.active_requests` | up-down counter |
| `db.client.operation.duration` | histogram |
| `tripgo.trips.created` | counter |
| `tripgo.trips.completed` | counter |
| `tripgo.trips.active` | gauge |
| `tripgo.positions.saved` | counter |
| `tripgo.stale_checks{result}` | counter |
| `tripgo.stale_checks.rows_read` | histogram |
| `tripgo.position_requests.queue.size` | gauge |
| `tripgo.position_requests.workers.active` | gauge |
| `tripgo.position_requests{result}` | counter |
| `tripgo.position_requests.duration{result}` | histogram |
| `rpc.server.duration{rpc.method,rpc.grpc.status_code}` | histogram, секунды |
| `rpc.client.duration{rpc.method,rpc.grpc.status_code}` | histogram, секунды |
| `messaging.publish.duration{messaging.destination.name}` | histogram, секунды |
| `tripgo.events.published{event_type,result}` | counter |
| `tripgo.commands.consumed{result}` | counter |
| `tripgo.consumer.lag` | gauge |
| `tripgo.retry.attempts{operation,outcome}` | counter, `retry`, `success`, `exhausted` |
| `tripgo.ratelimit.decisions{operation,result}` | counter, `allowed`, `throttled` |
| `tripgo.breaker.transitions{from,to}` | counter, переходы между состояниями |
| `tripgo.cache.requests{result}` | counter, `hit`, `miss` |
| `tripgo.cache.size` | gauge, число записей во всех шардах |
| `tripgo.cache.evictions{reason}` | counter, `ttl`, `size` |

В Jaeger спан `positions.process` связан со спаном сканирования через span link.
Вызов Push Service отображается дочерним спаном `push.request_position`.

Ссылки на Jaeger и Grafana выводит `tripgoctl connect`. В Jaeger выбери
`trip-service` или найди трейс по `trace_id` из лога. В Grafana Explore выбери
Prometheus; примеры запросов — `tripgo_trips_created_total` и
`http_server_request_duration_seconds_count`. Скриншоты — в [screenshots/](screenshots/).
