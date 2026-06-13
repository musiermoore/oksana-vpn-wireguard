# Oksana VPN WireGuard Agent

HTTP-агент на Go для установки и управления WireGuard через локальный API с `Basic Auth`.

## Что уже есть

- идемпотентная установка WireGuard и подготовка `wg0.conf`
- SQLite-хранилище клиентов
- создание, удаление, включение и отключение клиентов
- синхронизация активной конфигурации через `wg syncconf`
- резервные копии `wg0.conf` перед каждым изменением
- HTTP API на `chi`

## Запуск

```bash
go run ./cmd/oksana-wg -config ./configs/config.yml
```

Рабочий локальный конфиг хранится в `configs/config.yml`.
Шаблон для него находится в `configs/config.yml.example`.

## Docker Build

Docker используется только для сборки бинарника, не для запуска агента.

```bash
docker build -f build/Dockerfile -t oksana-wg-builder .
docker create --name oksana-wg-build oksana-wg-builder
docker cp oksana-wg-build:/out/oksana-wg ./bin/oksana-wg
docker rm oksana-wg-build
```

## API

- `POST /api/v1/install`
- `POST /api/v1/clients`
- `GET /api/v1/clients/{name}/config`
- `DELETE /api/v1/clients/{name}`
- `POST /api/v1/clients/{name}/disable`
- `POST /api/v1/clients/{name}/enable`
- `GET /api/v1/clients`
- `GET /api/v1/status`

## curl example

```bash
curl -u admin:change-me \
  http://127.0.0.1:8090/api/v1/clients/user_123/config
```
