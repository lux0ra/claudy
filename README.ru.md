<p align="center">
  <img src="docs/assets/logo.svg" alt="Claudy" width="56" height="56" />
</p>

<h1 align="center">Claudy</h1>

<p align="center">
  Минималистичный self-hosted файловый хостинг, медиа-CDN и Markdown/код-заметки в одном Go-бинарнике.
</p>

<p align="center">
  <a href="README.md">English</a> · <strong>Русский</strong>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/license-AGPL--3.0--only-18181b?style=flat-square" alt="Лицензия: AGPL-3.0-only" />
  <img src="https://img.shields.io/badge/version-2.1.1-18181b?style=flat-square" alt="Версия 2.1.1" />
  <img src="https://img.shields.io/badge/CI-GitHub%20Actions-18181b?style=flat-square" alt="CI: GitHub Actions" />
  <img src="https://img.shields.io/badge/Go-1.26+-18181b?style=flat-square" alt="Go 1.26+" />
  <img src="https://img.shields.io/badge/Svelte-5-18181b?style=flat-square" alt="Svelte 5" />
</p>

<p align="center">
  <img src="docs/assets/admin.png" alt="Админ-панель Claudy" width="100%" />
</p>

---

## Почему Claudy

Claudy создан для личного использования и самостоятельного развёртывания на скромных серверах — включая VPS с 1 ГБ ОЗУ без swap.

- **Минимальное потребление RAM** — по реальным замерам **8,8 МиБ** в простое (пик **29,5 МиБ** при загрузке файлов и генерации видеоминиатюр через FFmpeg) на Oracle E2.1.Micro (951 МиБ RAM, без swap).
- **Единый статический Go-бинарник** — фронтенд на Svelte 5 собирается и встраивается через `go:embed`. Без Docker, Redis, PostgreSQL и серверного Node.js.
- **Простая самостоятельная установка** — скопируйте бинарник на любой Linux-сервер (`amd64` или `arm64`), запустите `install.sh` и пройдите веб-мастер настройки или задайте `.env`.
- **Гибкое хранилище** — по умолчанию работает полностью на локальном диске, с опциональным подключением Oracle Object Storage или гибридного режима.
- **Короткие ссылки, медиа и Markdown** — 12-символьные Base62-ссылки (`/{id}` просмотр, `/{id}.{ext}` прямой файл), перемотка видео по HTTP Range, возобновляемые загрузки до 2 ГБ и просмотрщик/редактор GFM + Mermaid + KaTeX.

## Возможности

| Категория | Функциональность |
|---|---|
| **Файлы и ссылки** | Любые типы файлов до 2 ГБ, короткие 12-символьные Base62-ссылки, HTTP Range / ETag / 304, безопасная отдача активных форматов (`.html`, `.svg`) как `attachment` + `sandbox` CSP |
| **Загрузка** | Multipart `/api/upload` (MacShot, OBS, CLI), возобновляемые загрузки по частям `/api/uploads/*`, drag-and-drop, вставка `Cmd/Ctrl + V`, лимиты параллельности |
| **Хранилище** | Режимы `local`, `object` (OCI) и `hybrid`, дедупликация по SHA-256, перемещение SSD ↔ OCI без изменения ссылок, резерв свободного места для ОС |
| **Управление файлами** | Переименование, поиск, фильтры (тип, хранилище, закреплённые), сортировка, закрепление (защита от автоудаления), индивидуальные сроки, массовые действия и потоковый ZIP (`ZIP Store`) |
| **Markdown и заметки** | Встроенный Pastebin/Gist, таблицы и чекбоксы GFM, подсветка кода, ленивые Mermaid (`strict`) и KaTeX (`trust: false`), Split-редактор, оглавление |
| **Медиа и эксплуатация** | Однопоточные миниатюры (защита ≤25 МП + опциональный FFmpeg), пакетная аналитика, алерты заполнения диска (70/85/95%), ежедневные бэкапы SQLite через `VACUUM INTO` |
| **Безопасность** | Отдельные SHA-256 API-токены, хеширование паролей `Argon2id` (`64 MiB`, `t=3`, `p=1`), независимый 32-байтный `SessionSecret`, `HttpOnly` `SameSite=Strict` сессии, CSRF double-submit + проверка `Origin`, одноразовый Setup Token |

<details>
<summary>Дополнительные скриншоты (Analytics, Markdown Viewer, Setup Wizard)</summary>

<p><strong>Аналитика и мониторинг сервера</strong></p>
<img src="docs/assets/analytics.png" alt="Аналитика Claudy" width="100%" />

<p><strong>Просмотр Markdown (GFM, оглавление, подсветка кода, Mermaid, KaTeX)</strong></p>
<img src="docs/assets/markdown-viewer.png" alt="Просмотр Markdown в Claudy" width="100%" />

<p><strong>Мастер первоначальной настройки</strong></p>
<img src="docs/assets/setup-wizard.png" alt="Setup Wizard Claudy" width="100%" />

</details>

## Системные требования

- **ОС**: Linux (Ubuntu, Debian, Rocky, Alma, Fedora) — `amd64` или `arm64`.
- **ОЗУ**: от 256 МиБ свободной памяти (проверено на 951 МиБ без swap).
- **Reverse Proxy**: Caddy (рекомендуется для автоматического HTTPS) или Nginx.
- **Опционально**: `ffmpeg` + `ffprobe` для видеоминиатюр и длительности видео.
- **Для сборки из исходников** (только локально): Go 1.26+ и Node.js 22+.

## ⚡ Быстрый старт

Соберите статический бинарник локально (на сервере Node.js не требуется):

```bash
cd web && npm ci && npm run build && cd ..
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o claudy .
```

Скопируйте `claudy` и `install.sh` на Linux-сервер и выполните установку:

```bash
sudo bash install.sh ./claudy
sudo journalctl -u claudy -n 20 --no-pager
```

> [!TIP]
> При первом запуске без учётных данных в `.env` Claudy выведет одноразовый **Setup Token** в журнал systemd. Откройте `https://ваш-домен/setup` за Caddy для завершения настройки или укажите параметры напрямую в `.env` для автоматического запуска.

## Режимы хранения

Режим задаётся переменной `STORAGE_MODE` или выбирается в мастере настройки:

| Режим | Где хранятся файлы | Нужен ли аккаунт Oracle | Подходит для |
|---|---|---|---|
| `local` *(по умолчанию)* | Локальный SSD / HDD / подключённый диск | Нет (OCI SDK не инициализируется) | Любой обычный Linux VPS |
| `object` | Oracle Cloud Object Storage | Да (Instance Principal или OCI Config) | Серверы с маленьким диском |
| `hybrid` | Локальный SSD + Oracle Object Storage | Да | Быстрый стриминг видео с SSD + OCI для скриншотов |

> [!NOTE]
> Даже в режиме `object` локальный диск используется для базы SQLite WAL, временных файлов возобновляемых загрузок и миниатюр.

## Архитектура

```mermaid
flowchart LR
  Clients["Браузер / MacShot / OBS / CLI"] --> Caddy["Caddy (HTTPS)"]
  Caddy --> Claudy["Claudy Go-бинарник (127.0.0.1:8081)"]
  Claudy --> UI["Встроенный Svelte 5 SPA (go:embed)"]
  Claudy --> DB[("SQLite WAL")]
  Claudy --> Local["Локальный диск (SSD/HDD)"]
  Claudy -. "object / hybrid" .-> OCI["Oracle Object Storage"]
```

- **Потоковая передача**: файлы до 2 ГБ записываются потоково на диск через пул буферов 64 КБ (`sync.Pool`) с одновременным подсчётом SHA-256 — без буферизации в RAM и без записи в `/tmp` (`tmpfs`).
- **Реальные замеры в production**: `8,8 МиБ` RAM в простое (`9,1 МиБ` при обычной работе API; `29,5 МиБ` в пике при генерации миниатюр изображений и видео через FFmpeg), `20 МБ` автономный Linux-бинарник (`CGO_ENABLED=0`), `51 КБ` gzipped основной JS-бандл с ленивой загрузкой Markdown, Mermaid, KaTeX, Analytics, Settings и Setup Wizard.

## Документация

- [Руководство по установке (Linux, systemd, Caddy)](docs/ru/INSTALL.md)
- [Подключение Oracle Object Storage](docs/ru/ORACLE.md)
- [Справочник API](docs/ru/API.md)
- [Обновление, резервное копирование и откат](docs/ru/UPGRADE.md)
- [История изменений (Changelog)](CHANGELOG.md)
- [Политика безопасности (Security)](SECURITY.md)

## Участие в разработке

Приветствуются улучшения, направленные на надёжность, безопасность и минимальное потребление ресурсов. Перед отправкой pull request ознакомьтесь с [CONTRIBUTING.md](CONTRIBUTING.md).

## Лицензия

Claudy Server распространяется под лицензией **GNU Affero General Public License v3.0 only (`AGPL-3.0-only`)**. Полный текст см. в файле [LICENSE](LICENSE).

Если вы запускаете модифицированную версию Claudy в сети, раздел 13 AGPL-3.0 обязывает предоставить пользователям доступ к исходному коду. Для этого можно указать переменную `SOURCE_URL` в `.env` — ссылка аккуратно отобразится в футере интерфейса.
