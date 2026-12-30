<p align="center">
  <img src="docs/assets/logo.svg" alt="Claudy" width="56" height="56" />
</p>

<h1 align="center">Claudy</h1>

<p align="center">
  <strong>Ваши файлы. Ваш сервер. Минимум ресурсов.</strong>
</p>

<p align="center">
  Лёгкая self-hosted платформа для обмена файлами, хостинга медиа и Markdown-заметок в одном Go-бинарнике.
</p>

<p align="center">
  <a href="README.md">English</a> · <strong>Русский</strong>
</p>

<p align="center">
  <a href="https://github.com/lux0ra/claudy/releases/latest"><strong>Скачать</strong></a> ·
  <a href="#быстрый-старт"><strong>Быстрый старт</strong></a> ·
  <a href="docs/ru/INSTALL.md"><strong>Документация</strong></a>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/license-AGPL--3.0--only-18181b?style=flat-square" alt="Лицензия: AGPL-3.0-only" />
  <img src="https://img.shields.io/badge/Go-1.26+-18181b?style=flat-square" alt="Go 1.26+" />
  <img src="https://img.shields.io/badge/Svelte-5-18181b?style=flat-square" alt="Svelte 5" />
</p>

<table align="center">
  <tr>
    <th align="center"><code>~20 МиБ</code> один бинарник</th>
    <th align="center">Без Docker</th>
    <th align="center">Без внешней БД</th>
  </tr>
  <tr>
    <td align="center">Go-бэкенд + встроенный Svelte 5 UI</td>
    <td align="center">Нативный systemd-сервис на Linux</td>
    <td align="center">Встроенная SQLite WAL</td>
  </tr>
</table>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/admin-dark.webp" />
    <img src="docs/assets/admin-light.webp" alt="Админ-панель Claudy" width="100%" />
  </picture>
</p>

## Возможности Claudy

Claudy — это приватная self-hosted платформа для скриншотов, записей экрана, любых файлов и Markdown-заметок. Она рассчитана на стабильную работу на скромных Linux VPS без контейнеров и отдельных серверов баз данных.

- **Короткие ссылки и приватность** — загружайте изображения, видео, архивы, PDF и бинарные файлы до 2 ГБ и получайте 12-символьные Base62-ссылки (`/{id}` и `/{id}.{ext}`) с QR-кодами, rich-превью для Discord / Telegram / iMessage (Open Graph + oEmbed 1.0) и копированием изображения или Markdown в один клик. Делайте файлы и папки приватными и делитесь ими по защищённым паролем, временным, одноразовым или кастомным ссылкам — включая режим фотогалереи с Lightbox и потоковое скачивание общей папки в ZIP.
- **Плавный просмотр медиа и архивов** — перемотка видео по HTTP Range, управление скоростью и PiP, zoom/pan/fit/1:1/fullscreen для изображений, нативный предпросмотр PDF с fallback-скачиванием, ограниченный листинг ZIP без распаковки (`archive/zip`, до 500 элементов и 5 000 записей в EOCD), опциональные метаданные через `ffprobe`, кеширование ETag / `304 Not Modified` и фоновые миниатюры.
- **Правила хранилищ и обслуживание** — маршрутизация по категориям и размеру файла (`явный выбор → размер → категория → по умолчанию`), опциональный fallback только при нехватке места (по умолчанию выключен), ограниченная очередь массового переноса Local ↔ Object Storage (хранится в памяти, сбрасывается при рестарте без потери исходного файла), ручная проверка SHA-256 и подтверждаемое удаление несвязанных объектов.
- **Удобная загрузка отовсюду** — drag-and-drop файлов и целых папок с сохранением структуры, вставка из буфера (`Cmd/Ctrl + V` для изображений, заметок и URL), загрузка по внешней ссылке с защитой от SSRF, возобновляемые загрузки по частям, опциональный **WebDAV Class 2** (`/dav/`) для монтирования в Finder / Windows, устанавливаемое **PWA** с Share Target и готовые пресеты для ShareX (`.sxcu`), MacShot, iOS Shortcuts и OBS Studio.
- **Встроенные Markdown- и код-заметки** — создавайте и просматривайте `.md`-документы в Split-редакторе с поддержкой таблиц и чекбоксов GFM, подсветкой синтаксиса, а также ленивой загрузкой диаграмм Mermaid и формул KaTeX.
- **Порядок и сохранность данных** — палитра команд `⌘K` / `Ctrl+K`, виртуальные вложенные папки с drag-and-drop и рекурсивным скачиванием в ZIP, цветные теги, избранное, корзина с настраиваемым сроком хранения, удаление EXIF/GPS без потерь и опциональная автооптимизация изображений (`Настройки → Политики`), дедупликация по SHA-256, ежедневные проверенные бэкапы SQLite, интерфейс на русском и английском языках и темы Light / Dark / Pure OLED.
- **Опциональный многопользовательский режим** — изолированные аккаунты (`admin` / `user`), регистрация по приглашениям или открытая регистрация, атомарные квоты хранилища, персональные API-токены и аналитика, а также общий доступ к папкам (`view` / `edit`); при отключении сохраняется привычный однопользовательский интерфейс.
- **Файловый менеджер и администрирование** — дерево папок, общие папки и теги доступны в боковой панели Files. Администратор может открыть **Manage files** для конкретного аккаунта через **Settings → Users** или **Analytics → Users**. Действия администратора записываются в журнал аудита.
- **Практичная безопасность по умолчанию** — хеширование паролей `Argon2id` (`32 MiB`, `t=3`, `p=1`) с ограничением параллельности и rate limiting, **ключи доступа (Passkeys / WebAuthn)** без внешних зависимостей (Touch ID / Face ID / Windows Hello), независимый 32-байтный `SessionSecret` вне бэкапов SQLite, cookie `HttpOnly` `SameSite=Strict`, CSRF-защита, настраиваемый список запрещённых расширений, отдельные SHA-256 API-токены и подписанные Ed25519-обновления.

<details>
<summary>Дополнительные скриншоты (Analytics, Markdown Viewer, Setup Wizard)</summary>

<p><strong>Аналитика и мониторинг сервера</strong></p>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/analytics-dark.webp" />
  <img src="docs/assets/analytics-light.webp" alt="Аналитика Claudy" width="100%" />
</picture>

<p><strong>Просмотр Markdown (GFM, оглавление, подсветка кода, Mermaid, KaTeX)</strong></p>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/markdown-viewer-dark.webp" />
  <img src="docs/assets/markdown-viewer-light.webp" alt="Просмотр Markdown в Claudy" width="100%" />
</picture>

<p><strong>Мастер первоначальной настройки</strong></p>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/setup-wizard-dark.webp" />
  <img src="docs/assets/setup-wizard-light.webp" alt="Setup Wizard Claudy" width="100%" />
</picture>

</details>

<a id="быстрый-старт"></a>
## ⚡ Быстрый старт

Установите готовый статический бинарник из [GitHub Releases](https://github.com/lux0ra/claudy/releases/latest) — **Go и Node.js на сервере не требуются**.

```bash
# 1. Выберите архитектуру сервера: amd64 или arm64
ARCH=amd64

# 2. Скачайте актуальный бинарник, контрольные суммы и установщик
curl -fLO "https://github.com/lux0ra/claudy/releases/latest/download/claudy-linux-${ARCH}"
curl -fLO "https://github.com/lux0ra/claudy/releases/latest/download/checksums.txt"
curl -fLO "https://github.com/lux0ra/claudy/releases/latest/download/install.sh"

# 3. Проверьте SHA-256 контрольную сумму
sha256sum -c checksums.txt --ignore-missing

# 4. Установите systemd-сервис (создаст пользователя, /opt/claudy и /var/lib/claudy)
sudo bash install.sh "./claudy-linux-${ARCH}"

# 5. Получите одноразовый Setup Token для первого запуска
sudo journalctl -u claudy -n 20 --no-pager
```

Настройте Caddy (или Nginx) перед `127.0.0.1:8081` для HTTPS и откройте `https://ваш-домен/setup` — либо задайте параметры напрямую в `/var/lib/claudy/.env` для автоматической настройки. Подробности см. в [Руководстве по установке](docs/ru/INSTALL.md).

## 📦 Режимы хранения

По умолчанию Claudy запускается в режиме `local` и не инициализирует облачные SDK без вашего выбора:

| Режим | Где хранятся файлы | Облачный аккаунт | Типичный сценарий |
|---|---|---|---|
| `local` *(по умолчанию)* | Локальный SSD / HDD / подключённый том | Не требуется | Обычный Linux VPS или homelab |
| `object` | Oracle Cloud Object Storage или S3-совместимое хранилище (AWS, R2, B2, MinIO и др.) | Требуется (OCI Instance Principal/Config или ключи S3) | Серверы с небольшим диском |
| `hybrid` | Локальный диск + Oracle / S3-совместимое хранилище | Требуется | Локальный стриминг видео + облако для скриншотов |

> [!NOTE]
> Даже в режиме `object` локальный диск используется для базы SQLite WAL, временных чанков возобновляемых загрузок и миниатюр. В режиме `hybrid` файлы можно переносить между локальным диском и объектным хранилищем без изменения публичных ссылок.

## Производительность и потребление ресурсов

На Linux ARM64 под systemd Claudy потребляет около **8–9 МиБ памяти cgroup** в простое до первого входа администратора (метрика cgroup memory, отдельно от Go heap и RSS процесса). Во время входа потребление памяти временно возрастает, так как для Argon2id настроен параметр памяти `32 MiB`.

## Сравнение с аналогами

Ключевые архитектурные отличия от других self-hosted файловых хостингов ([Zipline](https://github.com/diced/zipline), [Chibisafe](https://github.com/chibisafe/chibisafe), [Gokapi](https://github.com/Forceu/Gokapi), [PicoShare](https://github.com/mtlynch/picoshare)):

| Критерий | **Claudy** | Zipline | Chibisafe | Gokapi | PicoShare |
|---|---|---|---|---|---|
| **Развёртывание** | **Один Go-бинарник** | Node.js / Docker | Node.js / Docker | Один Go-бинарник | Один Go-бинарник |
| **База данных** | **Встроенная SQLite WAL** | PostgreSQL / PGlite | SQLite | SQLite | SQLite |
| **Гибридное хранилище** | **✅ (Local + OCI / S3)** | ❌ | ❌ | ❌ | ❌ |
| **Дедупликация файлов** | **✅ (SHA-256)** | ❌ | ❌ | ✅ | ❌ |
| **Markdown + Mermaid и KaTeX** | **✅** | ❌ | ❌ | ❌ | ❌ |
| **Встроенные бэкапы SQLite** | **✅ (`VACUUM INTO`)** | ❌ | ❌ | ❌ | ❌ |
| **Multi-user / Passkeys / OAuth** | **✅ Multi-user + Passkeys (WebAuthn; без OAuth/OIDC)** | ✅ | ✅ | ✅ | ❌ |

Claudy ориентирован на персональный и небольшой командный self-hosting в одном статическом бинарнике с минимальным обслуживанием. Если нужны OAuth2/OIDC или корпоративный SSO, лучше подойдут Zipline, Chibisafe или Gokapi.

## Архитектура

```mermaid
flowchart LR
  Clients["Браузер / PWA / WebDAV / MacShot / ShareX / OBS"] --> Caddy["Caddy (HTTPS)"]
  Caddy --> Claudy["Claudy Go-бинарник (127.0.0.1:8081)"]
  Claudy --> UI["Встроенный Svelte 5 SPA (go:embed)"]
  Claudy --> DB[("SQLite WAL")]
  Claudy --> Local["Локальный диск (SSD/HDD)"]
  Claudy -. "object / hybrid" .-> OCI["Oracle / S3-совместимое хранилище"]
```

## Сборка из исходников

Сборка из исходников нужна только для разработки или собственных правок (требуются **Go 1.26+** и **Node.js 22+** на сборочной машине):

```bash
git clone https://github.com/lux0ra/claudy.git
cd claudy
cd web && npm ci && npm run build && cd ..

# Linux AMD64 (или GOARCH=arm64)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o claudy .
```

## Документация

- [Руководство по установке (Linux, systemd, Caddy)](docs/ru/INSTALL.md)
- [Подключение Oracle Object Storage](docs/ru/ORACLE.md)
- [Справочник API](docs/ru/API.md)
- [Обновление, резервное копирование и откат](docs/ru/UPGRADE.md)
- [История изменений (Changelog)](CHANGELOG.md)
- [Политика безопасности (Security)](SECURITY.md)
- [Участие в разработке](CONTRIBUTING.md)

## Лицензия и авторство

Copyright © 2026 **luxora**. Claudy Server распространяется под лицензией **GNU Affero General Public License v3.0 only (`AGPL-3.0-only`)**. Полный текст см. в [LICENSE](LICENSE), условия атрибуции (раздел 7(b) AGPL-3.0) — в файле [NOTICE](NOTICE).

Если вы запускаете модифицированную версию Claudy в сети, раздел 13 AGPL-3.0 обязывает предоставить пользователям доступ к исходному коду. Для этого можно указать переменную `SOURCE_URL` в `.env` — ссылка аккуратно отобразится в футере интерфейса.
