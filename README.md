# dailyworktime

Lee la imagen semanal de horarios de un equipo (una tabla tipo Excel con zonas y colores) y entrega a cada colaborador
su hora de entrada y su horario de comida de la semana.

Estado: esqueleto inicial (servidor HTTP, configuración, base de datos y migraciones).

## Requisitos

- Go 1.26
- Docker (para el PostgreSQL 17 de desarrollo)

## Configuración

Copia `.env.example` a `.env` y cambia las contraseñas `change-me`. El archivo `.env` es opcional, se lee del
directorio actual y nunca sobrescribe variables de entorno ya definidas. No lo subas al repositorio.

## PostgreSQL de desarrollo

```sh
docker compose --env-file .env -f deploy/docker-compose.dev.yml up -d
```

Otros comandos (todos llevan `--env-file .env`; sin él fallan por las variables obligatorias):

```sh
docker compose --env-file .env -f deploy/docker-compose.dev.yml logs -f
docker compose --env-file .env -f deploy/docker-compose.dev.yml exec postgres psql -U postgres
docker compose --env-file .env -f deploy/docker-compose.dev.yml stop
```

Escucha solo en `127.0.0.1:5442`. En el primer arranque crea dos roles:

- `dwt_migrate`: dueño del esquema; aplica las migraciones.
- `dwt_app`: el que usa el servidor; solo lee y escribe datos (sin crear ni alterar tablas) y con un límite de 15 s
  por consulta.

Las contraseñas salen de `DWT_MIGRATE_PASSWORD` y `DWT_APP_PASSWORD`, y deben coincidir con las de
`MIGRATE_DATABASE_URL` y `DATABASE_URL`.

## Migraciones

```sh
go run ./cmd/dailyworktime migrate up      # aplica las pendientes
go run ./cmd/dailyworktime migrate status  # lista las aplicadas y pendientes
```

Usan `MIGRATE_DATABASE_URL` si existe; si no, `DATABASE_URL`. Las migraciones van embebidas en el binario.

## Servidor

```sh
go run ./cmd/dailyworktime serve
curl http://127.0.0.1:8080/api/health
```

`GET /api/health` responde `{"status":"ok","database":"ok"}` (200) o `{"status":"degraded","database":"down"}` (503)
si la base no responde. El servidor se detiene de forma ordenada con Ctrl+C o `SIGTERM`.

Otros subcomandos: `dailyworktime version`.

## Pruebas

```sh
go test ./...
```

Las pruebas de integración usan `TEST_DATABASE_URL` y se saltan sin ella. Cada una crea su propio esquema y lo borra
al terminar, así que la base de pruebas puede ser compartida:

```sh
TEST_DATABASE_URL=postgres://usuario@127.0.0.1:5432/base_de_pruebas?sslmode=disable go test ./...
```

En Windows, `scripts/verify.ps1` corre la suite completa del proyecto.

## CI

`.github/workflows/ci.yml` corre en cada PR, en cada push a `main` y una vez por semana, con el token en solo lectura:

- `go`: `go mod tidy` (falla si cambian `go.mod` o `go.sum`), build, vet, tests con PostgreSQL 17, `gosec` y `govulncheck`.
- `web`: `npm ci`, build, tests con ChromeHeadless, `npm audit --omit=dev --audit-level=high` y `knip` (`web/knip.json`).
- `secrets`: `gitleaks` sobre todo el historial.

`.github/dependabot.yml` revisa cada semana `gomod`, `npm`, `github-actions` y `docker`.
