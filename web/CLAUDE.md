# Frontend (web/)

Guía corta para una sesión de LLM que toque la PWA. Plan y rutas: `docs/PLAN.md` (sección 7).

## Stack (según `package.json`)

- Angular `^22.3` (core, router, forms…), TypeScript `~6.0`, RxJS `~7.8`, zone.js `~0.16`. Fuente `@fontsource/nunito`; iconos
  `simple-line-icons` en `src/assets/fonts`.
- Sin NgModules: todo standalone. Build con `@angular/build`; tests Karma + Jasmine (`karma.conf.js`, ChromeHeadless).
- Node: Angular 22 requiere Node `^22.22.3 || ^24.15.0 || >=26`.
- En Angular 22 el cambio de detección por defecto es OnPush: un componente que necesite el comportamiento antiguo declara
  `ChangeDetectionStrategy.Eager`.
- La salida del build es `../internal/webui/dist/browser`, que el binario Go embebe con `go:embed`.

## Estructura de `src/app`

- `core/`: `api/` (`ApiService`, `ApiError`), `auth/` (`SessionService`, `adminGuard`, `employeeGuard`,
  `unauthorizedInterceptor`), `catalog/`, `links/`, `rules/`, `uploads/`, `weeks/` (servicios de las rutas `/api/admin`),
  `me/` (`MyScheduleService` y `schedule-cache.ts`, que borra la caché del service worker al salir), `services/`
  (`theme`, `layout`), `storage.ts` (localStorage sin excepciones).
- `layout/`: `topnav`, `sidebar`, `breadcrumb`, `page-heading`.
- `pages/`: `login`, `recover`, `reset`, `my-schedule`, `home`, `rules`, `upload`, `review`, `weeks`, `week`, `staff` y
  `soon` (página "Próximamente").
- `shared/`: `stat-card`.

## Rutas (`app.routes.ts`)

- Públicas y sin layout de admin (`data.bare`): `/entrar`, `/recuperar`, `/restablecer`. `/mi-horario` también es `bare`
  pero con `employeeGuard`.
- Con `adminGuard`: `/inicio`, `/admin/reglas`, `/admin/subir`, `/admin/revision/:id`, `/admin/semanas`,
  `/admin/semana/:start`, `/admin/colaboradores`, `/proximamente/:section`.
- `''` y cualquier ruta desconocida redirigen a `/inicio`. Todas las páginas se cargan con `loadComponent`.

## PWA y service worker

- `provideServiceWorker('ngsw-worker.js')` solo fuera de modo desarrollo (`!isDevMode()`), registro `registerWhenStable:30000`.
- `ngsw-config.json`: grupo `app` (precarga de `index.html`, manifest, `*.css`, `*.js`), grupo `assets` (lazy) y
  data group `my-schedule` para `/api/me/schedule` (estrategia `freshness`, timeout 5 s, 28 días). Las rutas `/api/**`
  no se tratan como navegación.
- `src/manifest.webmanifest`: `start_url` `/mi-horario`, `display` `standalone`, iconos en `assets/icons`.
- `/mi-horario` muestra «Sin conexión» cuando responde la caché sin red; `clearScheduleCache()` borra las entradas
  `ngsw:*:data:*my-schedule*` al cerrar sesión.
- El servidor sirve `/index.html` con una CSP sin nonce (ver `README.md`): no metas scripts ni estilos en línea nuevos.
- Estilos globales en `src/styles/` (`_tokens`, `_palettes`, `_primitives`, `_base`).

## Convenciones

- Componentes standalone con `ChangeDetectionStrategy.OnPush`; estado con `signal`/`computed`, servicios `providedIn: 'root'`.
- Texto de la UI en **español**; identificadores, comentarios y commits en inglés. Rutas en español (`/inicio`, `/proximamente/…`)
  para no chocar con `/api`.
- SCSS con tokens: los componentes usan los semánticos `--color-*`, `--shadow-card`, `--radius*`; nunca colores sueltos. Los
  `--vien-*` los emite `_tokens.scss` por tema (`theme-light|theme-dark`) y paleta (`palette-*`) en `<html>`.
- Iconos: `<i class="simple-icon-menu" aria-hidden="true"></i>`. Reutiliza las primitivas de `_primitives.scss` antes de crear CSS.
- Tests `*.spec.ts` junto al componente o servicio; `src/test.ts` arranca el entorno.

## Cómo habla con la API

- Mismo origen que el binario Go; todas las rutas cuelgan de `/api` (`API_BASE`). `ApiService` convierte cada fallo HTTP en `ApiError`
  (`status`, `message` en español, `code` opcional): úsalo siempre, no `HttpClient` suelto.
- Autenticación por cookie de sesión. `provideHttpClient(withXsrfConfiguration(...))` lee la cookie `XSRF-TOKEN` y envía
  `X-XSRF-TOKEN` en las peticiones que mutan. No hay claves ni secretos en el frontend; no guardes tokens en `localStorage`.
- `localStorage`: `dwt.theme`, `dwt.palette`, `dwt.sidebarCollapsed`.
- `ng serve` (puerto 4200) usa `proxy.conf.json`, que reenvía solo `/api` a `http://127.0.0.1:8080`.

## Comandos (desde `web/`)

- `npm run build` (producción: sin source maps, sin CSS crítico inline —la CSP no admite el `onload` inline—, salida en
  `internal/webui/dist/browser`).
- `npm test -- --watch=false --browsers=ChromeHeadless` (una pasada; define `CHROME_BIN` si no hay Chrome/Edge).
- `npm start` para desarrollo con el proxy.
- Desde la raíz: `powershell -ExecutionPolicy Bypass -File scripts/verify.ps1` (npm + ng build + ng test + Go).

## Trampas

- Un `ng serve` en marcha bloquea `node_modules`: `npm ci` da `EPERM`. Páralo antes de reinstalar.
- `package-lock.json` se versiona. Si cambias `package.json`, edita las versiones a mano y regenera el lock con la suite.
- No se copian `web/Vien` ni `web/vien-ref` de `monolitic-go`; si hace falta un recurso, copia solo ese archivo a `src/assets/`.
- `node_modules/`, `.angular/` e `internal/webui/dist/*` están ignorados por git.
