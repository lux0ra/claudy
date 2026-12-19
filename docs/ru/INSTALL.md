# Руководство по установке

[English](../INSTALL.md) · **Русский**

Claudy работает на любом Linux VPS (Ubuntu, Debian, Rocky, Alma, Fedora) с архитектурой **AMD64** или **ARM64** как один статический бинарник — без Docker, Go и Node.js на сервере.

## 1. Скачайте и проверьте готовый бинарник

Выполните на вашем Linux-сервере:

```bash
# Укажите amd64 или arm64 в зависимости от архитектуры сервера
ARCH=amd64

# Зафиксируйте тег релиза один раз, чтобы все артефакты скачивались из одной версии
TAG=$(curl -fsSL https://api.github.com/repos/lux0ra/claudy/releases/latest | grep -m1 '"tag_name"' | cut -d'"' -f4)
BASE="https://github.com/lux0ra/claudy/releases/download/${TAG}"

curl -fLO "${BASE}/claudy-linux-${ARCH}"
curl -fLO "${BASE}/checksums.txt"
curl -fLO "${BASE}/checksums.txt.sig"
curl -fLO "${BASE}/install.sh"

# Проверьте SHA-256 контрольные суммы бинарника и install.sh
sha256sum -c checksums.txt --ignore-missing
```

> [!TIP]
> `checksums.txt.sig` — это подпись Ed25519 для `checksums.txt`. Встроенный updater проверяет её автоматически при каждом последующем обновлении без Go на сервере. Если нужна ручная проверка подписи до первой установки, выполните `go run ./cmd/claudy-sign verify checksums.txt checksums.txt.sig <public-key-base64>` на рабочей машине с установленным Go и клонированным репозиторием.

## 2. Установите как systemd-сервис

```bash
sudo bash install.sh "./claudy-linux-${ARCH}"
```

Скрипт `install.sh` автоматически:
- Создаст системного пользователя `claudy`.
- Установит бинарник в `/opt/claudy/claudy`.
- Создаст `/var/lib/claudy/{files,backups}` с правами `0700` и базовый `.env` в режиме `local`.
- Настроит и запустит systemd-сервис `claudy` на `127.0.0.1:8081`.

### Опционально: видеоминиатюры (FFmpeg)

Claudy полноценно работает без FFmpeg. Чтобы включить автоматическое создание видеоминиатюр и определение длительности:

```bash
sudo apt-get update && sudo apt-get install -y --no-install-recommends ffmpeg
```

## 3. Настройка HTTPS через Caddy

Скопируйте `Caddyfile.example` в `/etc/caddy/Caddyfile`, замените `files.example.com` на свой домен и перезагрузите Caddy:

```caddyfile
files.example.com {
    request_body {
        # Соответствует лимиту 2 GiB на бэкенде + запас на multipart
        max_size 2060MiB
    }

    reverse_proxy 127.0.0.1:8081 {
        flush_interval -1
    }
}
```

```bash
sudo caddy validate --config /etc/caddy/Caddyfile
sudo systemctl reload caddy
```

## 4. Первоначальная настройка

### Вариант А: веб-мастер (Setup Wizard)

Получите одноразовый Setup Token из журнала systemd:

```bash
sudo journalctl -u claudy -n 20 --no-pager
```

Откройте `https://ваш-домен/setup`, введите токен, задайте пароль администратора и выберите режим хранения (`Local`, `Object` или `Hybrid`). После завершения все маршруты `/api/setup/*` навсегда блокируются.

### Вариант Б: автоматическая настройка через `.env`

Отредактируйте `/var/lib/claudy/.env` (см. `.env.example`), задайте `BASE_URL`, `UPLOAD_TOKEN` (от 32 символов), `ADMIN_PASSWORD` (от 12 символов, отличный от `UPLOAD_TOKEN`) и `STORAGE_MODE` (`local`, `object` или `hybrid`; для S3-совместимых провайдеров укажите `OBJECT_STORAGE_PROVIDER=s3` и параметры `S3_*`), затем перезапустите сервис:

```bash
sudo systemctl restart claudy
```

## 5. Интеграции клиентов

- **MacShot**: URL `POST https://ваш-домен/api/upload`, заголовок `X-Upload-Token: <токен>`, поле `file`, шаблон ссылки `{json:url}`.
- **OBS Studio (macOS)**: добавьте `scripts/obs-luxora-cdn.lua` в **Инструменты → Скрипты**, укажите `https://ваш-домен/api/upload` и токен загрузки.

## Сборка из исходников

Нужна только для разработки или собственных сборок (требуются **Go 1.26+** и **Node.js 22+** на локальной сборочной машине — на сервере они не нужны):

```bash
git clone https://github.com/lux0ra/claudy.git
cd claudy
cd web && npm ci && npm run build && cd ..

# Linux AMD64
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o claudy-linux-amd64 .

# Linux ARM64
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o claudy-linux-arm64 .
```
