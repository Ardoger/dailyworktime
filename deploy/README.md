# Despliegue en Oracle Cloud Always Free (Ampere, ARM64)

Guía paso a paso. Los nombres de usuario, dominios y claves de los ejemplos son ficticios: sustitúyelos por los tuyos y
no los guardes en el repositorio.

Arquitectura (`deploy/docker-compose.yml`): `caddy` (únicos puertos 80 y 443, TLS automático) → `app` (el binario con
Chromium y Tesseract) → `postgres` 17. `migrate` es un servicio de un solo uso que corre `dailyworktime migrate up` antes
de `app`. Postgres, River UI y las métricas nunca se publican: Postgres solo vive en la red interna `backend`.

## 1. Cuenta y máquina virtual

1. Crea la cuenta de Oracle Cloud y **pásala a *Pay As You Go*** (sigue sin costo dentro de los límites Always Free; evita
   que Oracle recupere instancias con poco uso).
2. Crea una instancia **VM.Standard.A1.Flex** (Ampere, ARM64) con 2 OCPU y 12 GB como punto de partida, imagen Ubuntu LTS
   y tu llave pública SSH (no uses contraseña).
   Si sale *Out of capacity*, reintenta más tarde (la capacidad se libera a ratos) o baja a 1 OCPU y 6 GB; se amplía
   después con *Edit shape*. Con la cuenta en *Pay As You Go* el error es mucho menos frecuente.
3. Reserva una **IP pública** (*Networking → Reserved public IPs*) y asígnala a la instancia, para que no cambie.
4. En la *Security List* (o *Network Security Group*) de la subred deja entrada **solo para TCP 22, 80 y 443** (y UDP 443
   si quieres HTTP/3). Nada más. La lista por defecto que crea Oracle solo abre el 22: agrega 80 y 443.

En una cuenta que no está en *Pay As You Go*, Oracle **apaga** (no borra) las instancias Always Free que pasan 7 días
casi ociosas (CPU, red y memoria por debajo del 20 % en el percentil 95). Esta aplicación casi siempre está en reposo,
así que sin *Pay As You Go* cuenta con que eso puede pasar y vuelve a encenderla desde la consola.

## 2. Endurecer el servidor

Conéctate como el usuario por defecto (`ubuntu`) y crea uno propio sin root:

```sh
sudo adduser --disabled-password --gecos "" deploy
sudo usermod -aG sudo deploy      # quita este grupo si no necesitas sudo a diario
# deploy has no password (key-only login), so sudo must not ask for one.
echo 'deploy ALL=(ALL) NOPASSWD:ALL' | sudo tee /etc/sudoers.d/90-deploy
sudo install -d -m 700 -o deploy -g deploy /home/deploy/.ssh
sudo install -m 600 -o deploy -g deploy ~/.ssh/authorized_keys /home/deploy/.ssh/authorized_keys
```

Prueba `ssh deploy@IP` y `sudo whoami` en otra terminal antes de seguir.

**SSH solo con llave y sin login de root** (`/etc/ssh/sshd_config.d/10-hardening.conf`; prueba el acceso de `deploy` en
otra terminal antes de cerrar la sesión actual):

```
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AllowUsers deploy
```

```sh
sudo sshd -t && sudo systemctl reload ssh
```

**Firewall del sistema** con solo 22/80/443. Las imágenes de Ubuntu de Oracle ya traen reglas de `iptables`
(`netfilter-persistent`, `/etc/iptables/rules.v4`) que solo dejan pasar SSH y que además protegen el servicio de metadatos
(cadena `InstanceServices`). **No uses `ufw` ahí**: choca con esas reglas. Agrega 80 y 443 antes del `REJECT` y guarda,
**antes de instalar Docker** (así no se guardan sus reglas):

```sh
N=$(sudo iptables -L INPUT -n --line-numbers | awk '$2=="REJECT"{print $1; exit}')
sudo iptables -I INPUT "$N" -p tcp -m state --state NEW --dport 443 -j ACCEPT
sudo iptables -I INPUT "$N" -p udp --dport 443 -j ACCEPT
sudo iptables -I INPUT "$N" -p tcp -m state --state NEW --dport 80 -j ACCEPT
sudo netfilter-persistent save
sudo iptables -L INPUT -n --line-numbers      # las tres reglas ACCEPT quedan antes del REJECT
```

En otro proveedor (Ubuntu sin esas reglas), usa `ufw`:

```sh
sudo ufw default deny incoming && sudo ufw default allow outgoing
sudo ufw allow 22/tcp && sudo ufw allow 80/tcp && sudo ufw allow 443/tcp && sudo ufw allow 443/udp
sudo ufw enable && sudo ufw status verbose
```

Ojo: Docker publica sus puertos saltándose el firewall del sistema (`iptables` `INPUT` o `ufw`). Por eso el Compose solo
publica 80 y 443 (en `caddy`); no agregues `ports:` a otros servicios.

**fail2ban** y **actualizaciones automáticas de seguridad** (`unattended-upgrades` ya viene activo en la imagen de Ubuntu de
Oracle):

```sh
sudo apt update && sudo apt install -y fail2ban unattended-upgrades age
sudo systemctl enable --now fail2ban
sudo dpkg-reconfigure -plow unattended-upgrades
```

**Docker** (repositorio oficial de Docker para Ubuntu: <https://docs.docker.com/engine/install/ubuntu/>); instala
`docker-ce` y el plugin `docker-compose-plugin`, y agrega `deploy` al grupo `docker` (equivale a root: solo ese usuario).

## 3. DuckDNS

1. En <https://www.duckdns.org> crea un sub-dominio (p. ej. `miempresa`) y apúntalo a la IP reservada: DuckDNS pone por
   defecto la IP del navegador, cámbiala por la de la VM y pulsa *update ip*. Deja IPv6 vacío si la VM no tiene.
   Cualquier nombre bajo él (`horarios.miempresa.duckdns.org`) resuelve a la misma IP sin gastar otro de los 5
   sub-dominios gratuitos: úsalo para dar a la aplicación su propio origen si en el mismo servidor vive otro sitio.
   Como la IP es reservada, con fijarla una vez en la web basta; el token y el script de abajo son opcionales.
2. Guarda el token en un archivo con permisos 600, fuera del repositorio (nunca en argumentos de línea de comandos):

   ```sh
   sudo install -d -m 755 /etc/dailyworktime
   sudo install -m 600 -o deploy /dev/null /etc/dailyworktime/duckdns.token
   nano /etc/dailyworktime/duckdns.token        # pega el token
   ```

3. Como la IP es reservada, basta correrlo una vez; si la quieres revalidar, agrégalo a `cron`:

   ```sh
   DUCKDNS_DOMAIN=miempresa-horarios deploy/duckdns/update.sh
   # crontab -e:  */5 * * * * DUCKDNS_DOMAIN=miempresa-horarios /opt/dailyworktime/deploy/duckdns/update.sh >/dev/null 2>&1
   ```

   El script se niega a leer un token cuyo archivo no tenga permisos 600 o 400.

## 4. Primer arranque

```sh
sudo install -d -o deploy -g deploy /opt/dailyworktime
git clone https://github.com/Ardoger/dailyworktime.git /opt/dailyworktime && cd /opt/dailyworktime
VERSION=$(git describe --tags --always)
docker build -t dailyworktime:"$VERSION" --build-arg VERSION="$VERSION" .   # en la VM arm64 compila nativo
```

Configura en la VM (el archivo `.env` nunca se commitea ni se copia desde otra máquina: los secretos se generan aquí y no
salen del servidor; un `.env` editado en Windows trae saltos `CRLF` y Compose toma el `\r` como parte de la contraseña).
Esto genera los secretos y los escribe en su sitio, incluidas las mismas contraseñas dentro de `DATABASE_URL` (usuario
`dwt_app`) y `MIGRATE_DATABASE_URL` (usuario `dwt_migrate`); cambia `D` por tu host:

```sh
cp deploy/.env.example deploy/.env && chmod 600 deploy/.env
PG=$(openssl rand -hex 32); MIG=$(openssl rand -hex 32); APP=$(openssl rand -hex 32); SES=$(openssl rand -hex 32)
D=horarios.miempresa.duckdns.org
sed -i \
  -e "s|^DOMAIN=.*|DOMAIN=$D|" \
  -e "s|^PUBLIC_URL=.*|PUBLIC_URL=https://$D|" \
  -e "s|^DWT_IMAGE=.*|DWT_IMAGE=dailyworktime:$VERSION|" \
  -e "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=$PG|" \
  -e "s|^DWT_MIGRATE_PASSWORD=.*|DWT_MIGRATE_PASSWORD=$MIG|" \
  -e "s|^DWT_APP_PASSWORD=.*|DWT_APP_PASSWORD=$APP|" \
  -e "s|^DATABASE_URL=.*|DATABASE_URL=postgres://dwt_app:$APP@postgres:5432/dailyworktime?sslmode=disable|" \
  -e "s|^MIGRATE_DATABASE_URL=.*|MIGRATE_DATABASE_URL=postgres://dwt_migrate:$MIG@postgres:5432/dailyworktime?sslmode=disable|" \
  -e "s|^SESSION_SECRET=.*|SESSION_SECRET=$SES|" \
  deploy/.env
unset PG MIG APP SES
grep -E '^(DOMAIN|PUBLIC_URL|DWT_IMAGE|TRUSTED_PROXY)=' deploy/.env
```

Deja `TRUSTED_PROXY=172.28.0.10`. `TEXT_READER=ocr` (Tesseract local) no necesita llaves: `ANTHROPIC_API_KEY`, Telegram y
SMTP pueden quedar vacíos.

**Telegram (opcional).** Usa un bot **solo para producción**: la aplicación recibe sus mensajes por *long polling* y
Telegram solo atiende a un proceso por bot, así que un servidor local con el mismo token provoca `409 Conflict`; además el
login web solo funciona en el dominio registrado. En BotFather regenera el token (`/revoke`) si el bot ya se usó en
pruebas, registra el dominio con `/setdomain` (el valor de `DOMAIN`) y pon en `deploy/.env` `TELEGRAM_BOT_TOKEN` y
`TELEGRAM_BOT_USERNAME` (sin `@`; sin él no aparece el botón de entrar con Telegram).

**Qué ve cada contenedor.** `deploy/.env` solo se usa para interpolar: el Compose le pasa a cada servicio únicamente lo que
necesita. `app` recibe `DATABASE_URL` (rol `dwt_app`, sin DDL) y sus variables propias, pero **no** las contraseñas de
`postgres`/`dwt_migrate` ni `MIGRATE_DATABASE_URL`; `migrate` recibe solo `MIGRATE_DATABASE_URL`; `postgres` recibe las
tres contraseñas para crear los roles. Así, si alguien ejecutara código en `app` (corre Chromium con `--no-sandbox`), no
llegaría a Postgres como superusuario ni como dueño del esquema. Si agregas una variable nueva a la aplicación, añádela
también al bloque `environment:` de `app` en `deploy/docker-compose.yml`.

**`TRUSTED_PROXY`**: Caddy tiene la dirección fija `172.28.0.10` en la red `edge` de Compose (`172.28.0.0/24`). El
servidor solo cree en `X-Forwarded-For` cuando el par TCP es esa IP; Caddy descarta el que mande el cliente y pone la IP
real. No lo amplíes a la subred.

Levanta el stack (Compose crea la base y los roles `dwt_migrate`/`dwt_app` la primera vez, corre `migrate` y luego `app`):

```sh
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml ps          # app "healthy", migrate "Exited (0)"
docker compose -f deploy/docker-compose.yml logs migrate
```

Crea el primer administrador (la contraseña se pide sin eco, nunca va en argumentos):

```sh
docker compose -f deploy/docker-compose.yml run --rm app admin create --email admin@example.org
```

Comprueba el sitio:

```sh
curl -I http://TU-DOMINIO                      # 308 hacia https://
curl -I https://TU-DOMINIO                     # sin cabecera Server
deploy/check-exposed.sh https://TU-DOMINIO     # rutas sensibles: 404 o la SPA
```

Revisa también SSL Labs (A o superior) y que desde fuera solo respondan 22, 80 y 443 (`nmap`). El resultado va en el
informe de `docs/SEGURIDAD.md`.

## 5. Respaldos y restauración

Opcional pero recomendado. Sin respaldos, perder la VM o su disco (instancia reclamada o borrada por error) significa
perder usuarios, horarios publicados y subidas. Si lo omites, al menos guarda de vez en cuando un `pg_dump` fuera del
servidor.

`deploy/backup/backup.sh` guarda cada día un `pg_dump` en formato custom comprimido y un `tar.gz` del volumen de subidas en
`BACKUP_DIR` (por defecto `/var/backups/dailyworktime`; usa **otro disco o volumen**), con permisos 600 y rotación a
`RETENTION_DAYS` (14). No recibe secretos: `pg_dump` corre dentro del contenedor de Postgres por su socket local.

Cifrado opcional con [age](https://github.com/FiloSottile/age): genera el par en **otra máquina**, deja en el servidor solo
la llave pública y guarda la privada fuera de él.

```sh
age-keygen -o dwt-backup.key                       # en tu equipo; imprime la llave pública "age1..."
sudo install -d -m 755 /etc/dailyworktime
echo 'AGE_RECIPIENT=age1...' | sudo tee /etc/dailyworktime/backup.env
```

Programa el respaldo con el temporizador de systemd (`deploy/backup/dailyworktime-backup.service` y `.timer`, ajusta las
rutas; el archivo trae también el ejemplo de `cron`) y pruébalo una vez a mano:

```sh
sudo cp deploy/backup/dailyworktime-backup.{service,timer} /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now dailyworktime-backup.timer
BACKUP_DIR=/mnt/backups deploy/backup/backup.sh && ls -l /mnt/backups
```

Opcional: copia `BACKUP_DIR` al Object Storage gratuito de Oracle (de preferencia ya cifrado).

**Restauración probada.** Un respaldo que nunca se restauró no cuenta. Pruébalo en una base vacía con otro nombre, sin tocar
la de producción (`restore.sh` se niega a escribir sobre una base con tablas):

```sh
RESTORE_DB=restore_test deploy/backup/restore.sh /mnt/backups/db-AAAAMMDDTHHMMSSZ.dump
# si está cifrado: AGE_IDENTITY_FILE=/ruta/dwt-backup.key ... db-....dump.age
docker compose -f deploy/docker-compose.yml exec postgres psql -U postgres -d restore_test -c '\dt'
docker compose -f deploy/docker-compose.yml exec postgres dropdb -U postgres restore_test
```

Recuperación total (servidor nuevo): levanta solo `postgres`, restaura la base y el almacenamiento en volúmenes vacíos y
arranca el resto:

```sh
docker compose -f deploy/docker-compose.yml up -d postgres
RESTORE_VOLUME=dailyworktime_storage deploy/backup/restore.sh db-....dump storage-....tar.gz
docker compose -f deploy/docker-compose.yml up -d
```

(`migrate up` al arrancar deja la base al día si el respaldo es de una versión anterior.)

## 6. Actualizar a una versión nueva

```sh
cd /opt/dailyworktime && deploy/backup/backup.sh            # respaldo antes de actualizar
git fetch --tags && git checkout v0.5.0                      # la versión que quieras
VERSION=$(git describe --tags --always)
docker build -t dailyworktime:"$VERSION" --build-arg VERSION="$VERSION" .
sed -i "s|^DWT_IMAGE=.*|DWT_IMAGE=dailyworktime:$VERSION|" deploy/.env
docker compose -f deploy/docker-compose.yml up -d           # vuelve a correr migrate y recrea app
docker compose -f deploy/docker-compose.yml ps
```

Para volver atrás, regresa `DWT_IMAGE` a la etiqueta anterior (las migraciones ya aplicadas no se deshacen solas: restaura
el respaldo si una migración lo requiere). Actualiza también `postgres:17` y `caddy:2` con `docker compose pull`; los parches
de seguridad del sistema llegan por `unattended-upgrades`.

## 7. Qué no hacer

- No publiques el puerto 5432, 8080 ni paneles (River UI, métricas); no agregues `ports:` a esos servicios.
- No pongas tokens ni contraseñas en argumentos de línea de comandos ni en el repositorio.
- No guardes la llave privada de age ni los respaldos sin cifrar en el mismo disco que los datos.
