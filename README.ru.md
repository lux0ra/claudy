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
  <img src="https://img.shields.io/badge/version-2.2.1-18181b?style=flat-square" alt="Версия 2.2.1" />
  <img src="https://img.shields.io/badge/license-AGPL--3.0--only-18181b?style=flat-square" alt="Лицензия: AGPL-3.0-only" />
  <img src="https://img.shields.io/badge/Go-1.26+-18181b?style=flat-square" alt="Go 1.26+" />
  <img src="https://img.shields.io/badge/Svelte-5-18181b?style=flat-square" alt="Svelte 5" />
</p>

| `~9 МиБ` RAM в простое | `~20 МиБ` один бинарник | Без Docker | Без внешней БД |
| :---: | :---: | :---: | :---: |
| Замерено на VPS с 1 ГБ ОЗУ | Go-бэкенд + встроенный Svelte 5 UI | Нативный systemd-сервис на Linux | Встроенная SQLite WAL |

<p align="center">
  <img src="docs/assets/admin.png" alt="Админ-панель Claudy" width="100%" />
</p>

## Возможности Claudy

Claudy — это приватная self-hosted платформа для скриншотов, записей экрана, любых файлов и Markdown-заметок. Она рассчитана на стабильную работу на скромных Linux VPS без контейнеров и отдельных серверов баз данных.

- **Короткие ссылки для любых файлов** — загружайте изображения, видео, архивы, PDF и бинарные файлы до 2 ГБ и получайте аккуратные 12-символьные Base62-ссылки (`/{id}` для просмотра и `/{id}.{ext}` для прямой отдачи).
- **Плавный просмотр медиа** — мгновенная перемотка видео по HTTP Range, кеширование через ETag / `304 Not Modified` и опциональные миниатюры в фоне (изображения до 25 МП и кадры видео через FFmpeg).
- **Удобная загрузка отовсюду** — drag-and-drop в веб-панели, вставка из буфера (`Cmd/Ctrl + V`), возобновляемые загрузки по частям для больших файлов, а также прямой API для MacShot, OBS Studio, ShareX и CLI.
- **Встроенные Markdown- и код-заметки** — создавайте и просматривайте `.md`-документы в Split-редакторе с поддержкой таблиц и чекбоксов GFM, подсветкой синтаксиса, а также ленивой загрузкой диаграмм Mermaid и формул KaTeX.
- **Порядок и сохранность данных** — поиск, фильтры, закрепление важных файлов (защита от автоудаления), настраиваемые сроки хранения, потоковое скачивание архивом ZIP, дедупликация по SHA-256 и ежедневные проверенные бэкапы SQLite.
- **Практичная безопасность по умолчанию** — хеширование паролей `Argon2id` (`32 MiB`, `t=3`, `p=1`) с ограничением параллельности и rate limiting, независимый 32-байтный `SessionSecret` вне бэкапов SQLite, cookie `HttpOnly` `SameSite=Strict`, CSRF-защита и отдельные SHA-256 API-токены.

<details>
<summary>Дополнительные скриншоты (Analytics, Markdown Viewer, Setup Wizard)</summary>

<p><strong>Аналитика и мониторинг сервера</strong></p>
<img src="docs/assets/analytics.png" alt="Аналитика Claudy" width="100%" />

<p><strong>Просмотр Markdown (GFM, оглавление, подсветка кода, Mermaid, KaTeX)</strong></p>
<img src="docs/assets/markdown-viewer.png" alt="Просмотр Markdown в Claudy" width="100%" />

<p><strong>Мастер первоначальной настройки</strong></p>
<img src="docs/assets/setup-wizard.png" alt="Setup Wizard Claudy" width="100%" />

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
curl -fLO "https://raw.githubusercontent.com/lux0ra/claudy/main/install.sh"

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

## Производительность и потребление ресурсов (v2.2.0)

Все замеры выполнены на сервере **Oracle Cloud E2.1.Micro** (`2 vCPU AMD EPYC`, `951 МиБ RAM`, `0 swap`, Ubuntu 26.04 LTS, SQLite WAL):

| Сценарий | Область замера | Измеренные RAM / время | Комментарий |
|---|---|---|---|
| **Простой (idle)** | Полное приложение (`systemd`) | **7,9 – 9,3 МиБ RSS** | Сразу после старта и после естественного возврата памяти Go (`GOGC=50`, `GOMEMLIMIT=64 MiB`) |
| **Обычные запросы и потоковый I/O** | Полное приложение (`systemd`) | **~9 – 25 МиБ RSS** | Пул буферов 256 КБ (`sync.Pool`), zero-copy отдача через `sendfile(2)`, раздельные read/write пулы SQLite WAL |
| **Генерация миниатюр** | Полное приложение (`systemd`) | **29,5 МиБ пик RSS** | Однопоточная очередь, лимит ≤25 МП, оптимизированный ресайзер, опциональный FFmpeg |
| **Вход Argon2id** (`m=32 MiB, t=3, p=1`) | Изолированный бенчмарк | **67,5 МиБ пик RSS**, **245 мс** в среднем | `31,3 МиБ` через 5 мин простоя, `3,4 МиБ` через 15 мин (без принудительного GC); `MAX_CONCURRENT_HASHES=1` ограничивает пик памяти |

- **Бинарник и фронтенд**: `~20 МиБ` автономный Linux-бинарник (`CGO_ENABLED=0`), `51 КБ` gzipped основной JS-бандл (Markdown, Mermaid, KaTeX, Analytics, Settings и Setup Wizard загружаются лениво).
- **Системные требования**: Linux `amd64` или `arm64`, reverse proxy (Caddy или Nginx) для HTTPS, опционально `ffmpeg`/`ffprobe` для видеоминиатюр. Проверено на `951 МиБ` ОЗУ без swap; минимальный порог `256 МиБ` ОЗУ указан предварительно и отдельно не тестировался.

## Сравнение с аналогами

Сравнение возможностей и развёртывания по официальной документации:

| Критерий | **Claudy** | Zipline | Chibisafe | Gokapi | PicoShare |
|---|---|---|---|---|---|
| **Автономный бинарник** | **✅** | ❌ (Node.js) | ❌ (Node.js) | ✅ | ✅ |
| **Без Docker** | **✅** | ⚠️ Основной — Docker | ⚠️ Основной — Docker | ✅ | ✅ |
| **Без внешней БД** | **✅ (SQLite WAL)** | ⚠️ Опционально (PGlite) | ✅ (SQLite) | ✅ (SQLite) | ✅ (SQLite) |
| **Встроенная веб-панель** | **✅** | ✅ | ✅ | ✅ | ✅ |
| **RAM в простое (по замерам)** | **~8–10 МиБ** | ~120 МБ | — | 5–15 МБ | ~8 МБ |
| **Возобновляемые / чанковые загрузки** | **✅** | ✅ (чанки) | ✅ (чанки) | ✅ (чанки) | ❌ |
| **Дедупликация файлов** | **✅ (SHA-256)** | ❌ | ❌ | ✅ | ❌ |
| **Markdown с Mermaid и KaTeX** | **✅** | ⚠️ Базовые заметки | ⚠️ Сниппеты | ❌ | ❌ |
| **Аналитика трафика и хранилища** | **✅** | ✅ | ⚠️ Базовая | ⚠️ Логи | ⚠️ Счётчик скачиваний |
| **Встроенные авто-бэкапы** | **✅ (`VACUUM INTO`)** | ❌ (внешние) | ❌ (внешние) | ❌ (внешние) | ⚠️ Litestream |
| **Индивидуальные сроки хранения** | **✅ (+ закрепление)** | ✅ | ✅ | ✅ (+ лимит скачиваний) | ✅ |
| **Гибридное хранилище** | **✅ (Local + OCI / S3)** | ❌ (одно хранилище) | ❌ (одно хранилище) | ❌ (одно хранилище) | ❌ (только SQLite) |
| **Мастер первоначальной настройки** | **✅** | ❌ | ❌ | ✅ | ❌ |
| **Многопользовательский режим** | **❌** | ✅ | ✅ | ✅ | ❌ (гостевые ссылки) |
| **OAuth / OIDC и 2FA** | **❌** | ✅ | ⚠️ Частично | ✅ | ❌ |
| **S3-совместимые хранилища** | **✅ (OCI + S3/R2/B2/MinIO)** | ✅ | ✅ | ✅ | ❌ (Litestream S3) |

**Для чего лучше всего подходит Claudy**: богатый функционал для персонального self-hosting — хостинг медиа, возобновляемые загрузки, дедупликация, Markdown-заметки с Mermaid и KaTeX, аналитика, гибридное локальное + OCI/S3-хранилище и автоматические бэкапы в одном бинарнике при минимальном потреблении ресурсов и простой архитектуре. Если вам нужны многопользовательские аккаунты или OAuth2/OIDC, лучше подойдут Zipline, Chibisafe или Gokapi.

*Источники документации и замеров RAM в простое: [Zipline](https://zipline.diced.sh) (selfhosting.sh) · [Chibisafe](https://chibisafe.app) (нет достоверного замера) · [Gokapi](https://github.com/Forceu/Gokapi) (SelfHost Atlas) · [PicoShare](https://github.com/mtlynch/picoshare) (JustSelfHost). Замеры RAM получены в разных окружениях и носят ориентировочный характер.*

## Архитектура

```mermaid
flowchart LR
  Clients["Браузер / MacShot / OBS / CLI"] --> Caddy["Caddy (HTTPS)"]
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

## Лицензия

Claudy Server распространяется под лицензией **GNU Affero General Public License v3.0 only (`AGPL-3.0-only`)**. Полный текст см. в файле [LICENSE](LICENSE).

Если вы запускаете модифицированную версию Claudy в сети, раздел 13 AGPL-3.0 обязывает предоставить пользователям доступ к исходному коду. Для этого можно указать переменную `SOURCE_URL` в `.env` — ссылка аккуратно отобразится в футере интерфейса.
