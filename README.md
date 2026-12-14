# dailyworktime

Lee la imagen semanal de horarios de un equipo (una tabla tipo Excel con zonas y colores) y entrega a cada colaborador
su hora de entrada y su horario de comida de la semana.

Estado: esqueleto (servidor HTTP, configuración, base de datos y migraciones), motor de reglas, acceso de
administradores y subida de la imagen semanal con su cola de trabajos.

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
`migrate up` también crea y actualiza las tablas de la cola de trabajos (River, `river_*`) con ese mismo rol; el
servidor solo lee y escribe en ellas.

## Servidor

```sh
go run ./cmd/dailyworktime serve
curl http://127.0.0.1:8080/api/health
```

`GET /api/health` responde `{"status":"ok","database":"ok"}` (200) o `{"status":"degraded","database":"down"}` (503)
si la base no responde. El servidor se detiene de forma ordenada con Ctrl+C o `SIGTERM`.

Otros subcomandos: `dailyworktime version`.

## Administradores

El primer admin se crea desde el servidor. La contraseña nunca va en los argumentos: en una terminal se pide dos
veces sin eco y, si no hay terminal, se lee la primera línea de la entrada estándar.

```sh
go run ./cmd/dailyworktime admin create --email ana@example.org
go run ./cmd/dailyworktime admin list
go run ./cmd/dailyworktime admin reset-password --email ana@example.org   # cierra sus sesiones
```

Contraseñas: argon2id (formato PHC, 19 MiB, t=2, p=1), mínimo 12 caracteres y sin contraseñas comunes. Cada alta y
cambio queda en `audit_log`.

## Sesiones y CSRF

- `POST /api/auth/login` (`{"email","password"}`), `POST /api/auth/logout` y `GET /api/auth/me`. Un fallo responde
  siempre `401 Credenciales inválidas`, exista o no la cuenta.
- La sesión vive en la tabla `sessions` (solo el SHA-256 del token). Admin: 12 h como máximo y 2 h sin actividad.
  Iniciar sesión crea un token nuevo y cierra el anterior; salir borra la sesión en el servidor.
- Cookie `__Host-dwt_session` (`HttpOnly`, `Secure`, `SameSite=Lax`, `Path=/`). **Desarrollo**: si `PUBLIC_URL` es
  `http://` (por ejemplo `http://127.0.0.1:8080`), el navegador no acepta cookies `Secure` ni el prefijo `__Host-`, así
  que la cookie se llama `dwt_session` y va sin `Secure`. Con `https://` siempre se usa `__Host-dwt_session`.
- CSRF en capas: `SameSite=Lax`, `http.CrossOriginProtection` (Origin / `Sec-Fetch-Site`) y doble envío: la cookie
  `XSRF-TOKEN` (HMAC de la sesión con `SESSION_SECRET`) debe llegar igual en la cabecera `X-XSRF-TOKEN` en todo
  `POST`/`PUT`/`PATCH`/`DELETE` con sesión. El login queda fuera del token (aún no hay sesión): lo protegen el Origin y
  el límite.
- Límites: login 5/min por IP y por cuenta, el resto de `/api` 60/min por IP; al pasarse, `429` con `Retry-After`.
  La IP es la del par TCP; solo si ese par está en `TRUSTED_PROXY` se usa `X-Forwarded-For`.
- `/api/admin/*` exige sesión de admin y `/api/me/*` de empleado: sin sesión `401`, con otro rol `403`.

## Subida de horarios

- `POST /api/admin/uploads` (multipart, un solo campo `file`) recibe la imagen semanal. Se valida por contenido, no
  por el nombre ni el `Content-Type` del cliente: PNG, JPEG o WebP (`http.DetectContentType` y `image.DecodeConfig`).
  Más de 10 MB responde `413`; otro tipo, `415`; más de 8000 × 8000 píxeles (leído de la cabecera, sin decodificar la
  imagen), `413`.
- El original se guarda en `STORAGE_DIR/uploads/` con un nombre aleatorio generado por el servidor. El servidor no
  publica esa carpeta: solo sirve la UI embebida.
- Una imagen ya subida (mismo SHA-256) responde `409` con el `id` existente y no se duplica; si aquella falló, se
  puede subir de nuevo.
- La semana se calcula con la zona horaria y la hora de corte de las reglas (domingo desde las 20:00 → semana
  siguiente).
- Cada subida encola el trabajo `extract` en River en la misma transacción y queda en `audit_log`. Estados: `queued`,
  `extracting`, `review`, `published`, `failed` (con un mensaje genérico; el detalle va al registro del servidor).
  Por ahora el trabajo solo pasa la subida a `review`: la extracción llega en un paso posterior.
- Límites: 10 subidas por hora por admin y un tope diario de extracciones (`max_extractions_per_day` en
  `/api/admin/config/settings`, 20 por defecto, por día de la zona horaria configurada). Ambos responden `429` con
  `Retry-After`.
- `GET /api/admin/uploads` lista las 20 últimas y `GET /api/admin/uploads/{id}` da estado, semana y error.
- `serve` arranca los workers de River y, al apagarse, les da el tiempo restante del apagado ordenado; los que no
  terminan se reintentan en el siguiente arranque. River UI no se incluye.

## Lectura con Claude (visión)

- `internal/vision` envía a la API de Claude (Anthropic) **solo la imagen del horario** (completa, en base64) y un
  prompt fijo que pide transcribir la tabla sin interpretar ni inventar. No se envían cuentas, correos, teléfonos ni
  otros datos de la base; los nombres que aparecen son los que ya están escritos en la imagen.
- Configuración: `ANTHROPIC_API_KEY` (obligatoria para leer) y `CLAUDE_MODEL` (por defecto `claude-opus-5-5`).
- La respuesta es JSON con esquema (`days`, `rows` con `kind` `zone`/`employee`/`empty`, `name` y 7 `cells`, y
  `legend`). Si Claude se niega (`refusal`), la respuesta no cumple el esquema o la imagen no es válida, el error es
  tipado y la subida queda para revisión; un timeout o un fallo de la API se deja a los reintentos de River.
- Ni la clave ni la imagen ni el cuerpo de la respuesta se escriben en los registros ni en los mensajes de error.

## Pruebas

```sh
go test ./...
```

Las pruebas de integración usan `TEST_DATABASE_URL` y se saltan sin ella. Cada una crea su propio esquema y lo borra
al terminar, así que la base de pruebas puede ser compartida:

```sh
TEST_DATABASE_URL=postgres://usuario@127.0.0.1:5432/base_de_pruebas?sslmode=disable go test ./...
```

Las pruebas de `internal/vision` no usan la red: un servidor falso imita la API y devuelve la respuesta grabada
`testdata/vision/horario_ejemplo.json`. La prueba real (una llamada de pago con `testdata/horario_ejemplo.png`, que no
está en git) solo corre con `DWT_VISION_LIVE=1` y `ANTHROPIC_API_KEY`, y compara el resultado con la grabación:

```sh
DWT_VISION_LIVE=1 ANTHROPIC_API_KEY=... go test ./internal/vision -run TestReadLive
```

En Windows, `scripts/verify.ps1` corre la suite completa del proyecto.

## CI

`.github/workflows/ci.yml` corre en cada PR, en cada push a `main` y una vez por semana, con el token en solo lectura:

- `go`: `gofmt -l .` (falla si lista archivos), `go mod tidy` (falla si cambian `go.mod` o `go.sum`), build, vet, tests con PostgreSQL 17, `gosec` y `govulncheck`.
- `web`: `npm ci`, build, tests con ChromeHeadless, `npm audit --omit=dev --audit-level=high` y `knip` (`web/knip.json`).
- `secrets`: `gitleaks` sobre todo el historial.

`.github/dependabot.yml` revisa cada semana `gomod`, `npm`, `github-actions` y `docker`.
