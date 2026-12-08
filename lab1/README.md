# ЛР 1. Окружение и первый HTTP-сервер

## Что сделано
- HTTP-сервер на Go (стандартная библиотека `net/http`).
- `GET /health` для проверки живости, `/echo` показывает метод, путь, query, заголовки и тело запроса.
- Graceful shutdown (корректное завершение по SIGTERM).
- Multi-stage `Dockerfile` и `docker-compose.yml` с healthcheck.

## Запуск

```bash
go mod tidy                 # один раз: скачать зависимости
go run ./cmd/server         # сервер на http://localhost:8080
```

Через Docker:

```bash
docker compose up --build
```

## Проверка
```bash
curl localhost:8080/health
curl -i -X POST 'localhost:8080/echo?x=1' -H 'X-Demo: hello' -d 'привет'
```

## Контрольные вопросы
1. **Из чего состоит HTTP-запрос?** Стартовая строка (метод, путь, версия), заголовки, пустая строка, необязательное тело.
2. **Из чего состоит ответ?** Строка статуса (версия, код, причина), заголовки, тело.
3. **Зачем multi-stage Dockerfile?** В образ попадает только бинарник, без компилятора: образ меньше и безопаснее.
4. **Зачем graceful shutdown?** При `docker stop` сервер дожидается текущих запросов, а не обрывает их.
5. **Чем `docker run` отличается от `docker compose up`?** Compose хранит настройки в файле, запуск воспроизводим одной командой.
