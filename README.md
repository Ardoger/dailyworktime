# dailyworktime

Lee la imagen semanal de horarios de un equipo (una tabla tipo Excel con zonas y colores) y entrega a cada colaborador
su hora de entrada y su horario de comida de la semana.

Un administrador sube la imagen semanal, revisa lo que se leyó (OCR local con Tesseract o, opcional, visión de Claude),
publica la semana y cada colaborador recibe su horario por Telegram (PNG) o por correo (si dio su consentimiento) y lo
ve en la web (PWA `/mi-horario`). Todo corre en un solo binario Go que embebe la app Angular (`web/`); la base es
PostgreSQL y la cola de trabajos, River. Producción: `deploy/README.md`.

## Arranque local

1. Base de datos: `docker compose --env-file .env -f deploy/docker-compose.dev.yml up -d` (ver abajo).
2. Copia `.env.example` a `.env`, cambia `change-me` y define `SESSION_SECRET` (mínimo 32 caracteres aleatorios).
3. `go run ./cmd/dailyworktime migrate up`.
4. `go run ./cmd/dailyworktime admin create --email ana@example.org`.
5. Web (otra terminal, desde `web/`): `npm ci` y `npm start` (http://localhost:4200, reenvía `/api` al 8080); o
   `npm run build` y el servidor Go sirve la UI embebida.
6. `go run ./cmd/dailyworktime serve` (http://127.0.0.1:8080).

## Variables de entorno

Definidas en `internal/config/config.go`; ejemplo comentado en `.env.example`. Las variables reales mandan sobre `.env`.

| Variable | Para qué sirve |
| --- | --- |
| `DATABASE_URL` | Rol de la aplicación (`dwt_app`). |
| `MIGRATE_DATABASE_URL` | Dueño del esquema para `migrate`; vacío usa `DATABASE_URL`. |
| `HTTP_ADDR` | Dirección de escucha (por defecto `127.0.0.1:8080`). |
| `PUBLIC_URL` | URL pública; `https://` activa HSTS y la cookie `__Host-`; obligatoria con `SMTP_HOST`. |
| `STORAGE_DIR` | Originales (`uploads/`), PNG (`renders/`) y fotos de productos (`skus/`); por defecto `storage`. |
| `SESSION_SECRET` | Mínimo 32 caracteres; firma el `XSRF-TOKEN`. |
| `TRUSTED_PROXY` | IP o CIDR (separados por coma) del proxy cuyo `X-Forwarded-For` se acepta. |
| `TEXT_READER` | `ocr` (por defecto) o `claude`. |
| `TESSERACT_PATH` | Binario de Tesseract; vacío lo busca en el `PATH`. |
| `ANTHROPIC_API_KEY`, `CLAUDE_MODEL` | Solo con `TEXT_READER=claude`. |
| `TELEGRAM_BOT_TOKEN` | Token de BotFather; vacío apaga el bot. |
| `TELEGRAM_BOT_USERNAME` | Nombre público del bot, para el botón de `/entrar`. |
| `TELEGRAM_LOGIN_MAX_AGE` | Antigüedad máxima de la respuesta del login de Telegram (por defecto `24h`). |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASSWORD`, `SMTP_FROM` | Correo; sin `SMTP_HOST` está apagado; puerto 587 por defecto. |
| `CHROMIUM_PATH`, `CHROMIUM_NO_SANDBOX` | Chromium para los PNG y su modo sin sandbox (solo en contenedor). |

## Rutas de la web

`/entrar`, `/recuperar` y `/restablecer` (públicas), `/sku`, `/sku/agregar` y `/sku/agregar/:sku` (colaborador y admin; `/sku` es la
pantalla principal tras entrar), `/mi-horario` (colaborador), `/inicio` (admin) y, de admin, `/admin/reglas`, `/admin/subir`, `/admin/revision/:id`, `/admin/semanas`, `/admin/semana/:start`,
`/admin/colaboradores` y `/proximamente/:section`. Detalle de la app: `web/CLAUDE.md`.

## API (resumen)

Todo cuelga de `/api`. Sesión por cookie; las peticiones que mutan llevan `X-XSRF-TOKEN`.

- Auth (públicas): `GET /health`, `POST /auth/login`, `POST /auth/logout`, `GET /auth/me`, `GET /auth/telegram`,
  `POST /auth/telegram` (solo con el bot activo), `POST /auth/recover` y `POST /auth/reset` (solo con SMTP).
- Admin, subidas: `POST|GET /admin/uploads`, `GET /admin/uploads/{id}`, `GET .../{id}/image`, `PUT .../{id}/cells`,
  `PUT .../{id}/rows`, `PUT .../{id}/week`, `POST .../{id}/publish`.
- Admin, semanas: `GET /admin/weeks`, `GET /admin/weeks/{start}`, `POST .../recalculate`, `GET .../deliveries`.
- Admin, renders: `GET /admin/weeks/{start}/employees/{file}` (PNG) y `GET /admin/weeks/{start}/export.zip`.
- Admin, vínculos: `GET /admin/links`, `POST /admin/links/{id}/approve|reject|revoke`.
- Admin, catálogos: `/admin/config/day-rules`, `/admin/config/settings`, `/admin/config/mutators`,
  `/admin/config/statuses`, `/admin/zones` y `/admin/employees`. `DELETE /api/admin/zones/{id}` y
  `DELETE /api/admin/employees/{id}` eliminan solo registros sin historial publicado; si tienen referencias responden 409.
- Colaborador: `GET /me/schedule?week=current|next` y `GET /me/schedule.png` (este último solo con el render activo).
- SKU (colaborador o admin): `GET /skus?q={sku}`, `GET /skus/list?limit=3&before={cursor}&text={palabras}&zone={zona}`,
  `GET /skus/zones`, `GET /skus/{sku}/history`, `GET /skus/{id}/photo`, `POST /skus` y `PUT /skus/{sku}/texts`.
- Sin sesión `401`; con otro rol `403`.

## PWA

La app se compila con service worker (`web/ngsw-config.json`, solo en builds de producción) y
`manifest.webmanifest` (`start_url` `/sku`, `display` `standalone`). Se instala desde el navegador (Chrome/Edge:
«Instalar»; iOS: «Añadir a pantalla de inicio»). El shell se precarga y las respuestas de `/api/me/schedule` se
guardan hasta 28 días: sin red, `/mi-horario` muestra el último horario con el aviso «Sin conexión». Al cerrar sesión
se borra esa caché. Los precios y fotos de `/api/skus` nunca se guardan: la sección SKU necesita conexión.

## Correo

Con `SMTP_HOST` el servidor envía el enlace de recuperación de contraseña (`/recuperar` → `/restablecer`, construido
con `PUBLIC_URL`) y el PNG del horario a quien tiene correo y consentimiento. TLS es obligatorio: el puerto 465 usa
TLS implícito y cualquier otro exige STARTTLS.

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

Otros subcomandos: `dailyworktime version` y `dailyworktime healthcheck`, que pide `GET /api/health` al servidor
local (`HTTP_ADDR`; un host vacío, `0.0.0.0` o `::` se consulta por loopback) y sale con 0 si responde 200 y con 1 en
cualquier otro caso. Es el `HEALTHCHECK` de la imagen Docker, así que no hace falta `curl` ni un shell.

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

## Bot de Telegram

Con `TELEGRAM_BOT_TOKEN` definido, `serve` arranca el bot en modo *long polling* (sin webhook ni puerto expuesto); sin
él, el bot queda apagado. Para que un admin use el bot, se registra su id numérico de Telegram (no el `@usuario`):

```sh
go run ./cmd/dailyworktime admin set-telegram ana@example.org 123456789
```

- Colaboradores: `/start`, `/vincular` (zona y nombre con botones; queda una solicitud pendiente que vence a los 7
  días), `/horario` y `/siguiente` (su PNG, solo con la vinculación aprobada) y `/desvincular`. Una cuenta de Telegram
  tiene a lo más una vinculación activa y un colaborador a lo más una aprobada. También guardan precios de productos
  (ver abajo).
- Admins: reciben cada solicitud con botones Aprobar/Rechazar (se comprueba que quien pulsa es admin y que la solicitud
  sigue pendiente y vigente; cada decisión queda en `audit_log`). Enviar la imagen semanal (mejor como archivo que como
  foto) crea una subida con las mismas validaciones que la web y el bot responde con el enlace a `/admin/revision/{id}`.
- Límites: 10 mensajes o botones por minuto y usuario, 10 imágenes de horario por hora y admin, 60 productos por hora y
  usuario (contados aparte de los de la web) y 10 MB por imagen. Se ignoran grupos, canales y bots. El token nunca aparece en logs ni errores.
- Entrar en la web: `/entrar` muestra el botón «Entrar con Telegram» si además se define `TELEGRAM_BOT_USERNAME`
  (nombre público del bot). El botón es nuestro: carga `telegram-widget.js` sin atributos `data-*` y llama a
  `Telegram.Login.auth({bot_id, request_access})` con su propia función de respuesta, porque el `data-onauth` del widget
  se convierte en código con `new Function` y la CSP (sin `unsafe-eval`) lo bloquea. `GET /api/auth/telegram` entrega
  el nombre y el id numérico del bot (la parte pública del token, antes de los dos puntos). **La prueba real necesita
  el dominio de `PUBLIC_URL` registrado en BotFather (`/setdomain`)**: sin él la ventana de Telegram responde «Bot
  domain invalid»; en local no se puede probar de punta a punta. `POST /api/auth/telegram` comprueba la
  firma (HMAC-SHA256 con la clave SHA-256 del token, en tiempo constante) y que `auth_date` no tenga más de
  `TELEGRAM_LOGIN_MAX_AGE` (24 h por defecto) ni esté en el futuro; solo con una vinculación aprobada abre la sesión de
  colaborador (30 días como máximo, 7 sin actividad). Si no, responde 403 y pide vincular primero con `/vincular`.
  Mismos límites que el login de admin (por IP y por cuenta) y cada entrada o rechazo verificado queda en `audit_log`.
  La CSP solo admite `https://telegram.org` en `script-src` y `https://oauth.telegram.org` en `connect-src` (la
  consulta de respaldo del script si la ventana se cierra sin responder); `frame-src` es `'none'`.
  `Cross-Origin-Opener-Policy` es `same-origin-allow-popups` para que la ventana de Telegram pueda responder.
- CSP: cada página que entrega el servidor (`/` y las rutas de la app) lleva un nonce aleatorio nuevo, que el
  servidor pone en `app-root` (`ngCspNonce`) y en sus `<script>`/`<style>`. `/index.html`, la copia que guarda el
  service worker con sus cabeceras, se sirve tal cual se compiló y sin nonce: su CSP permite los scripts en línea por
  su hash SHA-256 (calculado al arrancar) y, solo ahí, `style-src 'unsafe-inline'`, porque Angular añade los estilos
  de los componentes al ejecutarse y sin red no hay nonce fresco que darles.

### Guardar un precio desde el bot

Un colaborador con la vinculación aprobada, o un admin, envía la foto del producto (como foto o como archivo) con el SKU y
el precio en el pie de foto. El bot responde con el SKU, el precio y quién lo guardó, y la captura queda en el historial
igual que las de la web (ver «SKU: precios y fotos de productos»). Formatos aceptados:

```text
517262 1299
517262 $1,299.50
SKU 517262 1299
/sku 517262 1299
```

- El SKU son de 1 a 32 dígitos; con menos de 5 hay que escribir `SKU` delante, porque «14 20» puede ser una semana. En el
  precio, el punto separa los centavos (máximo 2) y la coma solo los miles: `1,50` y `1.299` se rechazan por ambiguos.
- Si el pie no se entiende, o un colaborador envía la foto sin pie, el bot explica el formato y no guarda nada. Sin una
  vinculación aprobada indica `/vincular` y no descarga la foto.
- **Horarios**: la imagen de un admin sin pie, o con un pie que no intenta ser un producto («Semana del 14 al 20»,
  «14/12/2026»), sigue siendo el horario semanal. Nunca lo es si el pie menciona SKU o `$`, lleva un número de 5 dígitos o
  más que no sea una fecha, o son solo números que no forman una fecha: si no es un producto válido, el bot explica el
  formato.
- En un álbum, Telegram pone el pie en una sola foto: se guarda esa, y las demás de un admin no se toman como horario. Por
  eso las imágenes de horario enviadas en álbum tardan 2 segundos más.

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
  Además, espera creciente: tras 5 fallos seguidos (login de admin, entrada con Telegram, peticiones de recuperación
  o enlaces de restablecimiento inválidos) la IP y la cuenta esperan 1 min, y cada fallo más dobla la espera hasta
  15 min. Un login correcto la reinicia, y una hora sin fallos también. Una cuenta inexistente espera igual que una
  real, así que la espera no revela si existe.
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
  El trabajo `extract` detecta la cuadrícula y lee el texto (OCR o Claude, ver abajo); el resultado queda en la
  revisión con sus avisos (confianza baja, día o leyenda dudosos). Si no se detecta la tabla, la subida pasa igual a
  `review` con un aviso para capturar a mano.
- Límites: 10 subidas por hora por admin y un tope diario de extracciones (`max_extractions_per_day` en
  `/api/admin/config/settings`, 20 por defecto, por día de la zona horaria configurada). Ambos responden `429` con
  `Retry-After`.
- Zonas inactivas: el ajuste `include_inactive_zones` (mismo endpoint, opcional en el `PUT`, `false` por defecto) decide si
  se publican también las filas de zonas inactivas. En `false` esas filas se ignoran (no se asignan, no se publican y no
  cuentan para los conflictos); en `true` hay que asignar a todas las personas de la imagen.
- Publicación automática: el ajuste `auto_publish` (mismo endpoint, opcional en el `PUT`, `true` por defecto aunque la clave
  no exista) hace que, al terminar la extracción, la semana se publique sola solo si la imagen se leyó completa: `workflow.Build` no devuelve pendientes, la subida
  no tiene avisos (cuadrícula no detectada, columnas o filas que no cuadran, texto no leído, lector no disponible…; solo la
  «Leyenda dudosa» es informativa), y ninguna celda a publicar tiene aviso, error de lectura, confianza sin medir o menor que
  0.5 (el umbral «Baja confianza» de la web). Tampoco puede haber filas a publicar con nombre dudoso, alta propuesta o que
  falten en la cuadrícula o en el texto. Los conflictos de comida y descansos no la impiden y las filas de zonas inactivas
  ignoradas no cuentan. Si no es elegible queda en `review`. Se encola con el admin que subió la imagen,
  se audita como `upload.auto_publish` y la subida expone `auto_published` (migración 00013) hasta que un admin la publique
  de nuevo.
- `GET /api/admin/uploads` lista las 20 últimas y `GET /api/admin/uploads/{id}` da estado, semana y error.
- `serve` arranca los workers de River y, al apagarse, les da el tiempo restante del apagado ordenado; los que no
  terminan se reintentan en el siguiente arranque. River UI no se incluye.

## SKU: precios y fotos de productos

Cada captura (SKU, precio, foto, fecha y quién la guardó) es una fila nueva de `sku_entries` (migración 00014): nada se
sobrescribe. Todas las rutas piden sesión de colaborador activo o de admin.

Cada producto tiene además una sola fila en `sku_products` (migración 00016), que se crea con su primera captura, por la web o
por el bot:

- `description`: nombre del artículo, escrito a mano. `com_title`: título del producto en coppel.com; lo pega una persona, la
  aplicación nunca consulta ese sitio. Los dos están vacíos al principio y admiten hasta 200 caracteres. Volver a capturar el
  SKU los conserva.
- `zone`: la calcula la base a partir del SKU y no se puede escribir. Con más de 7 dígitos es `udi` si empieza con 9 y `ropa`
  si no; con 7 o menos es su primer dígito, de `0` a `9`. Ejemplos: 912345678 → `udi`, 756234010 → `ropa`, 5717553 → `5`.

En la web, `/sku` sin búsqueda lista los productos con foto, del capturado más recientemente al más antiguo, y carga de 3 en 3
al desplazarse (o con el botón «Cargar más»). Con `?q={sku}` busca por número y muestra la captura más reciente: el precio y la fecha van en azul si
son de hoy, en amarillo si son de ayer y en rojo, con el aviso «Quizá cambió el precio», si son más viejos. Desde ahí se
ven los datos anteriores, la página del producto en Coppel y el alta (`/sku/agregar/:sku`) de un SKU nuevo o de otro precio.

- `GET /api/skus?q={sku}` responde `{"latest", "history_count"}`: la captura más reciente y el total de capturas del SKU;
  `404` si no hay ninguna. `GET /api/skus/{sku}/history` responde `{"items"}` con las 50 más recientes. Cada captura lleva
  `id`, `sku`, `description`, `com_title`, `zone`, `price` (texto con 2 decimales), `saved_by`, `created_at`, `photo_url` y `age_status` (`today`, `yesterday`
  u `older`, por día natural); la fecha y la antigüedad usan la zona horaria de las reglas.
- `GET /api/skus/list?limit=3&before={cursor}` responde `{"items", "next"}`: una captura por SKU, la más reciente, de la más
  nueva a la más antigua (índice de la migración 00015). `limit` va de 1 a 30 (3 por defecto) y `before` es el `next` de la
  página anterior, un cursor opaco; `next` es `null` en la última. Un parámetro inválido responde `400`. Las capturas que
  llegan entre dos páginas no repiten ni saltan otros SKU: el que se vuelve a capturar pasa al principio de la lista.
  Dos filtros opcionales, que se combinan entre sí y se repiten en cada página:
  - `text` (hasta 100 caracteres): todas sus palabras deben aparecer, en cualquier orden y también como parte de otra palabra,
    en `description` o en `com_title`, sin distinguir mayúsculas ni acentos. `%`, `_` y `\` se buscan tal cual; vacío no filtra.
  - `zone`: de `0` a `9`, `ropa` o `udi`.
- `GET /api/skus/zones` responde `{"items": [{"zone", "total"}]}`: las zonas que tienen productos y cuántos, de `0` a `9`,
  `ropa` y `udi`.
- `PUT /api/skus/{sku}/texts` con `{"description", "com_title"}` sustituye los dos textos (ambos campos son obligatorios;
  `""` lo deja vacío) y responde con `sku`, `description`, `com_title` y `zone`. Recorta y junta los espacios; más de 200
  caracteres o caracteres de control responden `400`, y un SKU sin capturas, `404`. Lleva `X-XSRF-TOKEN` y admite 60 cambios
  por hora y persona, aparte de las capturas. Los de un admin quedan en `audit_log` como `sku.texts`.
- `GET /api/skus/{id}/photo` entrega la foto optimizada (JPEG); `{id}` es el de la captura, no el SKU.
- `POST /api/skus` (multipart con `sku`, `price` y `photo`, una vez cada uno, y `description` opcional; cualquier otro campo
  responde `400`) guarda una captura y responde `201` con ella. `description` vacía o ausente conserva la que había. SKU: de 1 a 32 dígitos. Precio: de 0 a 9999999999.99, con punto y máximo 2
  decimales. Foto: PNG, JPEG o WebP por contenido, máximo 10 MB, 8000 píxeles por lado y 32 megapíxeles (`413`; otro
  tipo, `415`). Lleva `X-XSRF-TOKEN` como toda escritura y admite 60 capturas por hora y persona (`429` con `Retry-After`).
- El autor sale siempre de la sesión. `saved_by` es el nombre del colaborador y se conserva aunque se elimine; las
  capturas de un admin dicen «Administrador» (su correo no se muestra) y quedan en `audit_log` como `sku.create`.
- La foto se reduce a 1280 píxeles como máximo por lado, se endereza según su orientación EXIF, se aplana sobre blanco y se
  guarda como JPEG sin metadatos en `STORAGE_DIR/skus/` con un nombre aleatorio. Si la captura no se puede guardar en la
  base, la foto se borra. El respaldo de `deploy/backup/backup.sh` copia todo el volumen de `STORAGE_DIR`, así que incluye
  esta carpeta.

### Lector de código de barras

«Escanear código de barras», en la búsqueda y en el alta, lee con la cámara (la trasera, si hay) códigos EAN-13, EAN-8, UPC-A,
UPC-E, Code 128, Code 39 e ITF; no lee QR. En la búsqueda el código se busca solo; en el alta rellena el SKU. Solo valen códigos
de 1 a 32 dígitos: con otro contenido avisa y sigue leyendo. El SKU siempre se puede escribir a mano.

- **Necesita HTTPS**: los navegadores solo dan la cámara en páginas seguras. `http://localhost` y `http://127.0.0.1` también
  valen para desarrollo, pero no la IP de la red local (`http://192.168.…`): para probar en un teléfono hace falta HTTPS.

  | Navegador | Cómo lee |
  | --- | --- |
  | Los que tienen `BarcodeDetector` con los siete formatos (Chrome y Edge en Android) | Detector del navegador |
  | El resto: Safari y los demás de iPhone y iPad, Firefox y los de escritorio sin ese detector | `@zxing/library` |

- `@zxing/library` es JavaScript puro, sin WebAssembly ni `eval`, y se sirve desde el propio servidor: la CSP no cambia. Va en un
  archivo aparte que la página pide solo al abrir el lector en un navegador que lo necesita (el service worker, ya instalado, lo
  descarga en segundo plano como el resto de la app).
- UPC-E lo lee un decodificador propio (`web/src/app/core/scanner/upc-e-reader.ts`), porque el de `@zxing/library` 0.21.3 no
  funciona. Entrega los 8 dígitos impresos.
- Con `@zxing/library`, un ITF se lee si tiene 6, 8, 10, 12, 14 o más dígitos: uno de 2 o 4 puede ser un trozo de otro más largo,
  así que se ignora y hay que escribirlo a mano.
- La imagen de la cámara no sale del dispositivo ni se guarda. La cámara se apaga al leer un código, al cerrar, al cambiar de
  página y cuando la app pasa a segundo plano.
- Sin permiso, sin cámara o sin HTTPS, el lector explica el motivo. El permiso se cambia en los ajustes del navegador para el sitio.

## Lectura del texto con OCR local (por defecto)

- `TEXT_READER=ocr` (valor por defecto) lee el texto sin IA ni red con `internal/ocr`: usa la cuadrícula de
  `internal/extract` para recortar cada celda, nombre, encabezado de día y etiqueta de la leyenda; quita el color de
  fondo (el del mutador), umbraliza, amplía 2–3× con margen blanco y llama a **Tesseract** como subproceso.
- Requisitos: el binario `tesseract` con los datos `spa` (Debian/Ubuntu: `apt install tesseract-ocr tesseract-ocr-spa`;
  Windows: el instalador de Tesseract y `spa.traineddata`). `TESSERACT_PATH` indica el binario; vacío lo busca en el
  `PATH`.
- Seguridad: sin shell, con argumentos fijos, la imagen por stdin, un límite de 20 s por recorte y salida acotada.
- Celdas de horario: una línea (`--psm 7`) con lista blanca de dígitos, `:`, `-`, `/` y las letras de los status
  activos (p. ej. `D`, `V`). Nombres, zonas, días y leyenda: una línea en español (`-l spa`). Solo se normaliza la forma
  (`O` → `0` en horas, espacios, guiones raros); la interpretación sigue siendo del motor de reglas.
- Confianza: con la salida TSV de Tesseract (confianza por palabra; menos de 75 es dudosa) y, en las celdas de horario,
  si lo leído no tiene la forma de PLAN 2.2 (status configurado, hora o rango con horas de 1 a 12), la celda sale con
  **confianza baja** y aviso en la revisión. Los nombres dudosos también llevan aviso; luego se buscan en el catálogo
  como siempre.
- Sin Tesseract el servidor arranca igual: cada subida llega a la revisión con el aviso «El lector de texto (OCR) no
  está disponible…» y el texto se captura a mano.

## Lectura con Claude (visión, opcional)

- Solo con `TEXT_READER=claude` y `ANTHROPIC_API_KEY`; con `claude` y sin clave se usa el OCR local.
- `internal/vision` envía a la API de Claude (Anthropic) **solo la imagen del horario** (completa, en base64) y un
  prompt fijo que pide transcribir la tabla sin interpretar ni inventar. No se envían cuentas, correos, teléfonos ni
  otros datos de la base; los nombres que aparecen son los que ya están escritos en la imagen.
- Configuración: `ANTHROPIC_API_KEY` (obligatoria para leer) y `CLAUDE_MODEL` (por defecto `claude-opus-5-5`).
- La respuesta es JSON con esquema (`days`, `rows` con `kind` `zone`/`employee`/`empty`, `name` y 7 `cells`, y
  `legend`). Si Claude se niega (`refusal`), la respuesta no cumple el esquema o la imagen no es válida, el error es
  tipado y la subida queda para revisión; un timeout o un fallo de la API se deja a los reintentos de River.
- Ni la clave ni la imagen ni el cuerpo de la respuesta se escriben en los registros ni en los mensajes de error.

## Imagen de horario (PNG)

- `internal/render` arma la página de cada persona con `html/template` (todo texto leído de la imagen se escapa) y
  los valores de los tokens de estilo de la web copiados en su CSS: nombre, zona, semana, tabla Día / Entrada / Hora de
  comida / Actividad-Nota, guiones en descansos y status, indicador de comida tentativa y fecha de publicación (en la
  zona horaria de las reglas de esa versión). Sin scripts, recursos externos ni fuentes remotas.
- La captura usa un solo Chromium headless (`chromedp`, `CHROMIUM_PATH` o el Chrome/Chromium del sistema) con un
  límite de 30 s por imagen: 1080 px de ancho y el alto de la página completa. El documento se carga desde memoria y
  toda petición de red que intente la pestaña se rechaza.
- Al publicar, el trabajo `publish` encola un trabajo `render` por colaborador. El PNG se guarda en
  `STORAGE_DIR/renders/` con un nombre aleatorio y la tabla `renders` guarda el SHA-256 del contenido: solo se vuelve a
  capturar si cambió lo que esa persona ve (la fecha de publicación no cuenta, así la imagen conserva la fecha de su
  último cambio).
- `GET /api/admin/weeks/{start}/employees/{id}.png` y `GET /api/admin/weeks/{start}/export.zip` (solo admin) usan la
  última versión publicada de la semana. Si el PNG aún no existe o quedó viejo, **se genera en la petición** (no se
  responde `409`); si la captura falla, `503` con un mensaje genérico. Semana sin publicar o persona fuera de ella:
  `404`. El ZIP genera primero todas las imágenes y luego se envía en streaming, una entrada `zona-nombre.png` por
  persona (sin acentos ni separadores de ruta; `-2`, `-3`… si dos nombres coinciden). Respuestas con `Content-Type`
  correcto, `Content-Disposition: attachment` con nombre saneado, `nosniff` y `Cache-Control: no-store`.
- El ZIP de una semana grande puede tardar más que el `WriteTimeout` del servidor (60 s): esa ruta fija su propio
  límite de escritura de 15 minutos con `http.ResponseController`, así el archivo no se corta. El resto de las rutas
  conserva los 60 s.

## Imagen Docker

El `Dockerfile` de la raíz construye la imagen de producción en tres etapas:

1. `node:26.15.0-slim`: `npm ci` y `ng build` de producción hacia `internal/webui/dist` (sin source maps; la etapa
   falla si aparece algún `.map`).
2. `golang:1.27`: compila con `CGO_ENABLED=0`, `-trimpath` y `-ldflags "-s -w -X main.version=…"` para la
   arquitectura destino (compilación cruzada, sin emulación).
3. `debian:trixie-slim`: Chromium, Tesseract con datos `spa`, fuentes DejaVu, Liberation y Noto Color Emoji
   (acentos y emoji básicos), `tzdata` y `ca-certificates`. Corre como el usuario sin privilegios `10001:10001`; se
   quitan los shells, Perl y las herramientas de `apt`/`dpkg`, así que la imagen no tiene shell (`docker exec` solo
   sirve para `dailyworktime`).

Construir localmente (desde la raíz del repositorio):

```sh
docker build -t dailyworktime --build-arg VERSION=dev .
# o para la VM ARM64 desde otra arquitectura:
docker buildx build --platform linux/arm64 -t dailyworktime --build-arg VERSION=dev .
```

Probarla (sin `.env` en la imagen: la configuración llega por variables de entorno; la base debe ser accesible desde
el contenedor):

```sh
docker run --rm -p 127.0.0.1:8080:8080 -v dwt-storage:/var/lib/dailyworktime \
  -e DATABASE_URL=... -e PUBLIC_URL=http://127.0.0.1:8080 -e SESSION_SECRET=... dailyworktime
docker run --rm -e DATABASE_URL=... -e MIGRATE_DATABASE_URL=... dailyworktime migrate up
```

Valores que fija la imagen: `HTTP_ADDR=0.0.0.0:8080` (`EXPOSE 8080`; publícalo solo hacia el proxy),
`STORAGE_DIR=/var/lib/dailyworktime` (volumen), `TEXT_READER=ocr`, `TESSERACT_PATH=/usr/bin/tesseract`,
`CHROMIUM_PATH=/usr/lib/chromium/chromium` (el binario real; `/usr/bin/chromium` es un script) y
`CHROMIUM_NO_SANDBOX=true`. `HEALTHCHECK` ejecuta `dailyworktime healthcheck` cada 30 s. El `.dockerignore` deja fuera
`.git`, `node_modules`, `docs`, `_ref`, `testdata`, `.env*`, `storage`, `backups` y las salidas de build.

### Chromium y su sandbox

El sandbox de Chromium necesita crear *user namespaces*, y el perfil seccomp por defecto de Docker lo impide a un
proceso sin `CAP_SYS_ADMIN`. Para no dar esa capacidad (ni `--privileged`, ni `seccomp=unconfined`), la imagen fija
`CHROMIUM_NO_SANDBOX=true` y Chromium arranca con `--no-sandbox` **solo dentro del contenedor**; fuera de él la
variable vale `false` por defecto y el servidor lo avisa en el registro al arrancar si está activa. El límite pasa a ser
el contenedor:

- usuario sin privilegios (`10001`), sin shell ni gestor de paquetes en la imagen;
- perfil seccomp por defecto de Docker (no se desactiva); en Compose, además, `cap_drop: [ALL]`,
  `security_opt: [no-new-privileges:true]` y `read_only: true` con un `tmpfs` en `/tmp` (lo configura el paso de
  despliegue de F4);
- las páginas que se capturan son HTML generado por el servidor con `html/template`, sin scripts, y la pestaña
  rechaza toda petición de red.

Quien prefiera el sandbox de Chromium puede arrancar el contenedor con un perfil seccomp que permita `clone`/`unshare`
con `CLONE_NEWUSER` y `CHROMIUM_NO_SANDBOX=false`. Chromium usa además `--disable-dev-shm-usage` (Docker da 64 MB a
`/dev/shm`).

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

Las pruebas de `internal/ocr` que llaman a Tesseract se saltan si no está instalado: una tabla sintética dibujada con
las fuentes Go y, si existe `testdata/horario_ejemplo.png`, la imagen real comparada con
`testdata/vision/horario_ejemplo.json` (lo que difiera debe salir con confianza baja). Las del subproceso (timeout,
binario inexistente, salida vacía) usan un Tesseract falso y corren siempre. El CI instala `tesseract-ocr` y
`tesseract-ocr-spa`.

En Windows, `scripts/verify.ps1` corre la suite completa del proyecto.

## CI

`.github/workflows/ci.yml` corre en cada PR, en cada push a `main` y una vez por semana, con el token en solo lectura:

- `go`: `gofmt -l .` (falla si lista archivos), `go mod tidy` (falla si cambian `go.mod` o `go.sum`), build, vet, tests con PostgreSQL 17 y el Chrome del runner (capturas de `internal/render`), `gosec` y `govulncheck`.
- `web`: `npm ci`, build, tests con ChromeHeadless, `npm audit --omit=dev --audit-level=high` y `knip` (`web/knip.json`).
- `secrets`: `gitleaks` sobre todo el historial.
- `docker`: construye la imagen para `linux/amd64` y `linux/arm64` con QEMU y Buildx **sin publicarla**; con la de
  amd64 comprueba usuario, Tesseract `spa`, Chromium y que no haya shell ni `apt`/`dpkg`; con un PostgreSQL 17
  temporal corre `migrate up` y `serve` desde la imagen, exige `/api/health` 200 y `healthcheck` en 0, pide las rutas
  sensibles de SEGURIDAD 18 (`/.env`, `/.git/config`, `/main.js.map`…: 404 o la SPA, nunca el archivo) y, al detener
  la base, exige que `healthcheck` falle. Después corre `trivy image` (la última versión publicada, o
  `TRIVY_VERSION` si se fija en el workflow; la descarga se verifica con su archivo de sumas) con severidad `HIGH,CRITICAL`, `--ignore-unfixed`, `--ignorefile .trivyignore` (excepciones con fecha de caducidad; hoy solo CVE-2026-150246, hasta 2027-01-31) y escaneo de secretos: falla si hay
  vulnerabilidades con corrección o algún secreto.

- `deploy`: `shellcheck` sobre `deploy/**/*.sh`, `docker compose config` de `deploy/docker-compose.yml` con
  `deploy/.env.example` y `caddy validate` del `Caddyfile`. La guía de despliegue está en `deploy/README.md`.
- `exposed`: compila la UI y el binario, corre `migrate up` y `serve` contra un PostgreSQL de servicio y ejecuta
  `deploy/check-exposed.sh` contra `127.0.0.1` (el job `docker` usa el mismo script).

La ejecución semanal (lunes 06:00 UTC) repite `govulncheck`, `npm audit` y `trivy` aunque no haya cambios.

`.github/dependabot.yml` revisa cada semana `gomod`, `npm`, `github-actions` y `docker` (imágenes base del
`Dockerfile` y de `deploy/`).
