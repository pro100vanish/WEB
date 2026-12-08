// Package db хранит SQL-миграции схемы, встроенные в бинарник приложения.
package db

import "embed"

// Migrations содержит файлы вида NNN_описание.sql. Они применяются по порядку номеров.
//
//go:embed migrations/*.sql
var Migrations embed.FS

// Dir — каталог внутри Migrations.
const Dir = "migrations"
