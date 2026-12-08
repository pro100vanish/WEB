# ЛР 2. REST API для CRUD

## Что сделано
- CRUD для сущности `User` (`id`, `name`, `email`, `createdAt`), данные в памяти.
- Правильные статус-коды: 201 + `Location`, 200, 204, 400, 404.
- OpenAPI-спецификация: `cmd/server/openapi.yaml`, отдаётся на `/openapi.yaml`; `/docs` показывает её в Swagger UI (нужен интернет для CDN).

| Метод  | Путь          | Успех        | Ошибки   |
|--------|---------------|--------------|----------|
| POST   | /users        | 201          | 400      |
| GET    | /users        | 200          |          |
| GET    | /users/{id} | 200          | 400, 404 |
| PUT    | /users/{id} | 200          | 400, 404 |
| DELETE | /users/{id} | 204          | 400, 404 |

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
curl -i -X POST localhost:8080/users -d '{"name":"Анна","email":"anna@example.com"}'
curl localhost:8080/users/1
curl -X PUT localhost:8080/users/1 -d '{"name":"Анна К","email":"ak@example.com"}'
curl -i -X DELETE localhost:8080/users/1
```

## Контрольные вопросы
1. **PUT и PATCH?** PUT заменяет ресурс целиком, PATCH меняет часть полей.
2. **Идемпотентность?** GET, PUT, DELETE идемпотентны (повтор даёт то же состояние), POST нет.
3. **Почему DELETE возвращает 204?** Успех есть, возвращать нечего.
4. **Зачем `Location` у 201?** Клиент узнаёт адрес созданного ресурса.
5. **400 или 404 для `/users/abc`?** 400: запрос некорректен. 404 только когда id верный, но записи нет.
