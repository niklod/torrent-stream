# Torrent Streaming Service — Plan

## Context

Цель — создать self-hosted сервис, который принимает torrent magnet-ссылку и стримит видео в браузер в реальном времени, без ожидания полной загрузки.

**Расположение:** отдельный репозиторий `~/code/src/torrent-stream` (не часть spock).

## Tech Stack

- **Go** — бэкенд
- **anacrolix/torrent** — торрент-клиент с поддержкой sequential download и `io.ReadSeeker`
- **net/http** (stdlib) — HTTP сервер с Range Requests
- **ffmpeg** (внешний бинарник) — транскодинг MKV/AVI → MP4 для браузера
- **HTML/CSS/JS** — минимальный фронт, без фреймворков

## Структура проекта

```
torrent-stream/
├── cmd/
│   └── server/
│       └── main.go                 # Точка входа, запуск HTTP сервера
├── internal/
│   ├── torrent/
│   │   ├── client.go               # Обёртка над anacrolix/torrent
│   │   ├── client_test.go
│   │   └── fileselect.go           # Логика выбора видеофайла из торрента
│   ├── stream/
│   │   ├── handler.go              # HTTP handler для стриминга видео (Range Requests)
│   │   └── handler_test.go
│   ├── transcode/
│   │   ├── ffmpeg.go               # Пайплайн транскодинга через ffmpeg
│   │   └── ffmpeg_test.go
│   └── api/
│       ├── handler.go              # REST API: добавить магнет, статус, список
│       └── handler_test.go
├── web/
│   ├── index.html                  # SPA: форма ввода + видеоплеер
│   ├── style.css
│   └── app.js
├── go.mod
├── go.sum
├── Makefile
└── README.md
```

## Этапы реализации

### Этап 1: Скелет проекта и торрент-клиент

**Цель:** скачивание торрента по magnet-ссылке с sequential приоритизацией.

1. Инициализировать Go модуль, подключить `anacrolix/torrent`
2. Реализовать `internal/torrent/client.go`:
   - `Client` struct — обёртка над `torrent.Client`
   - `NewClient(downloadDir string) (*Client, error)` — создание клиента с конфигом
   - `AddMagnet(ctx context.Context, magnet string) (*ActiveTorrent, error)` — добавление магнета, ожидание метаданных
   - `ActiveTorrent` struct — хранит `torrent.Torrent`, выбранный файл, прогресс
3. Реализовать `internal/torrent/fileselect.go`:
   - `SelectVideoFile(t *torrent.Torrent) (*torrent.File, error)` — выбор самого большого видеофайла (по расширению: mp4, mkv, avi, webm)
4. После выбора файла — вызвать `.Download()` на нём (anacrolix автоматически приоритизирует sequential)

### Этап 2: HTTP стриминг

**Цель:** отдача видеофайла через HTTP с поддержкой Range Requests (перемотка).

1. Реализовать `internal/stream/handler.go`:
   - `StreamHandler` — принимает `ActiveTorrent`, создаёт `io.ReadSeeker` из торрент-файла
   - Использовать `http.ServeContent(w, r, filename, modTime, readSeeker)` — stdlib уже обрабатывает Range Requests и отдаёт HTTP 206
2. Endpoint: `GET /stream/{id}` — стриминг видео для конкретного торрента
3. Буферизация: перед началом отдачи убедиться, что первые N мегабайт скачаны (настраиваемый порог, дефолт 5MB)

### Этап 3: REST API

**Цель:** управление торрентами через API.

Endpoints:
- `POST /api/torrents` — добавить magnet-ссылку, body: `{"magnet": "magnet:?xt=..."}`, response: `{"id": "...", "name": "...", "files": [...]}`
- `GET /api/torrents` — список активных торрентов
- `GET /api/torrents/{id}` — статус: прогресс, скорость, пиры, выбранный файл
- `DELETE /api/torrents/{id}` — остановить и удалить торрент

Хранение: in-memory map с mutex (для MVP достаточно, persistence не нужен).

### Этап 4: Web UI

**Цель:** минимальный интерфейс для управления и просмотра.

1. `web/index.html` — одностраничное приложение:
   - Форма ввода magnet-ссылки
   - Список активных торрентов с прогрессом
   - HTML5 `<video>` плеер с `src="/stream/{id}"` — браузер сам делает Range Requests
2. `web/app.js`:
   - Fetch API для взаимодействия с REST
   - Поллинг статуса каждые 2 секунды для обновления прогресса
3. Статика раздаётся через `http.FileServer` или `embed` (Go 1.16+)

### Этап 5: Транскодинг (MKV/AVI → MP4)

**Цель:** поддержка форматов, которые браузер не играет нативно.

1. Реализовать `internal/transcode/ffmpeg.go`:
   - Определение необходимости транскодинга по расширению/кодеку файла
   - Запуск ffmpeg как subprocess: чтение из pipe (торрент ReadSeeker) → запись в pipe (HTTP response)
   - Команда: `ffmpeg -i pipe:0 -c:v libx264 -preset ultrafast -c:a aac -movflags frag_keyframe+empty_moov -f mp4 pipe:1`
   - `-movflags frag_keyframe+empty_moov` — критично для стриминга MP4 (fragmented MP4, позволяет начать воспроизведение без moov atom в конце файла)
   - `-preset ultrafast` — минимальная задержка
2. Если файл уже mp4/webm — пропустить транскодинг, отдать напрямую
3. Ограничение: при транскодинге перемотка работает ограниченно (только вперёд или с рестартом пайплайна)

### Этап 6: Улучшения и edge cases

1. **Cleanup** — автоматическое удаление данных торрентов при остановке/удалении
2. **Graceful shutdown** — корректное закрытие торрент-клиента и ffmpeg процессов при SIGTERM
3. **Конфиг** — порт, download directory, max concurrent torrents, buffer size — через env vars или флаги
4. **Subtitle support** — если в торренте есть .srt файлы, отдавать их через отдельный endpoint для `<track>` тега
5. **Error handling** — таймаут на получение метаданных, обработка мёртвых торрентов (0 peers)

## Ключевые технические решения

| Вопрос | Решение | Почему |
|--------|---------|--------|
| Торрент-библиотека | `anacrolix/torrent` | Зрелая, поддерживает sequential, реализует `io.ReadSeeker` |
| HTTP стриминг | `http.ServeContent` | Stdlib, автоматические Range Requests, zero-copy |
| Транскодинг | ffmpeg subprocess | Универсальный, поддерживает всё, pipe-friendly |
| Фронтенд | Vanilla HTML/JS | Минимальная сложность для MVP, нет сборки |
| Хранение состояния | In-memory map | MVP не требует persistence |

## Верификация

1. Запустить сервер: `go run ./cmd/server`
2. Открыть `http://localhost:8080` в браузере
3. Вставить magnet-ссылку на торрент с MP4 файлом (например, Big Buck Bunny — легальный торрент)
4. Убедиться, что видео начинает играть до полной загрузки
5. Проверить перемотку — Range Requests должны работать
6. Проверить MKV торрент — транскодинг должен включиться автоматически
7. `make test` — юнит-тесты проходят
