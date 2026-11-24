# PostgreSQL MCP через Docker

В проекте MCP-сервер PostgreSQL настроен в `.codex/config.toml` и запускается командой `docker run`. Он подключается к базе `postgres` в сети Compose `backend_default` и работает в режиме `restricted`.

Перед первым подключением запустите базу из корня проекта:

```sh
docker compose -f backend/docker-compose.yml up -d postgres
```

Для настройки используется Docker-образ `crystaldba/postgres-mcp:latest`. Docker скачает его при первом запуске MCP-сервера. Если меняете учётные данные PostgreSQL в `backend/docker-compose.yml`, обновите URI подключения в `.codex/config.toml` теми же значениями.

Конфигурация рассчитана на локальный Compose-пароль по умолчанию. Не используйте его для общей или production-базы.
