# Performance & Footprint

[Русский](ru/MEMORY.md) · [README](../README.md)

The original v2.2.0 measurements in this table were collected on an **Oracle Cloud E2.1.Micro** instance (`2 vCPU AMD EPYC`, `951 MiB RAM`, `0 swap`, Ubuntu 26.04 LTS, SQLite WAL):

| Workload | Scope | Measured RAM / Latency | Notes |
|---|---|---|---|
| **Idle** | Full application (`systemd`) | **7.9 – 9.3 MiB RSS** | After startup and natural Go memory scavenging (`GOGC=50`, `GOMEMLIMIT=64 MiB`) |
| **Regular API & streaming I/O** | Full application (`systemd`) | **~9 – 25 MiB RSS** | 256 KiB pooled buffers (`sync.Pool`), `sendfile(2)` zero-copy local downloads, split SQLite WAL read/write pools |
| **Image & video thumbnails** | Full application (`systemd`) | **29.5 MiB peak RSS** | Single-worker queue, ≤25 MP image guard, fast typed resizer, optional FFmpeg |
| **Argon2id login** (`m=32 MiB, t=3, p=1`) | Isolated process benchmark | **67.5 MiB peak RSS**, **245 ms** avg | `31.3 MiB` after 5 min idle, `3.4 MiB` after 15 min idle (no forced GC); `MAX_CONCURRENT_HASHES=1` bounds concurrent login RAM |

- **Binary & frontend**: `~20 MiB` static Linux binary (`CGO_ENABLED=0`), `51 KB` gzipped main frontend bundle (Markdown, Mermaid, KaTeX, Analytics, Settings, and Setup Wizard are lazy-loaded).
- **System requirements**: Linux `amd64` or `arm64`, reverse proxy (Caddy or Nginx) for HTTPS, optional `ffmpeg`/`ffprobe` for video thumbnails. Tested on `951 MiB` RAM without swap; `256 MiB` RAM is a preliminary estimate and has not been benchmarked directly.

## Memory after one login

The three versions were built with Go 1.27.5 and tested in separate Linux ARM64 containers with cgroup v2, the same local storage setup and a precomputed Argon2id password hash. Each instance handled one login. A local probe in the measurement builds read the metrics without authenticating. Values are in MiB and describe this test environment.

| Version | Sampling point | RSS | PSS | cgroup memory | Go heap objects |
|---|---|---:|---:|---:|---:|
| v2.1.2 | Startup, before login | 16.55 | 16.54 | 7.41 | 0.26 |
| v2.1.2 | After one login | 49.36 | 49.36 | 39.91 | 32.45 |
| v2.1.2 | 60 seconds idle | 49.43 | 49.42 | 40.16 | 32.45 |
| v2.2.0 | Startup, before login | 17.05 | 17.04 | 7.68 | 0.30 |
| v2.2.0 | After one login | 51.99 | 51.98 | 42.43 | 32.47 |
| v2.2.0 | 60 seconds idle | 52.00 | 51.99 | 42.43 | 32.47 |
| v2.2.1-hotfix.1 | Startup, before login | 17.25 | 17.24 | 7.92 | 0.28 |
| v2.2.1-hotfix.1 | After one login | 50.20 | 50.20 | 40.67 | 32.46 |
| v2.2.1-hotfix.1 | 60 seconds idle | 50.24 | 50.24 | 40.67 | 32.46 |

- **RSS** counts resident process pages, including shared pages and file-backed mappings.
- **PSS** divides shared resident pages among the processes that map them.
- **cgroup memory** is Linux `memory.current`. It counts memory charged to the cgroup, including anonymous memory, page cache and kernel memory. File pages can be charged outside the application's cgroup.
- **Go heap objects** tracks memory occupied by live objects and dead objects the collector has yet to reclaim. The separate `/gc/heap/live:bytes` metric reports objects marked live by the most recent GC. [Go runtime metrics](https://pkg.go.dev/runtime/metrics)

One Argon2id login adds about 32 MiB to the Go heap in all three versions. The heap still included that allocation at 60 seconds. At 128 seconds, after the next automatic GC in the hotfix run, live objects accounted for **0.44 MiB**, while **32.05 MiB** of free heap pages remained available for reuse and had yet to be returned to Linux. RSS was still **50.26 MiB**. GC makes memory available to Go and the runtime returns free pages to the OS separately, so a high RSS can persist after the live heap drops. [Go GC guide](https://go.dev/doc/gc-guide#A_note_about_virtual_memory)

v2.1.2 used `GOGC=100` with no configured Go memory limit. v2.2.0 and the hotfix used `GOGC=50` and `GOMEMLIMIT=64MiB`. Separate hotfix runs with `GOMEMLIMIT=48MiB` or `GOGC=25` showed no RSS savings at 60 seconds. The defaults remain `GOGC=50`, `GOMEMLIMIT=64MiB` and Argon2id with 32 MiB, three iterations and one lane. `GOMEMLIMIT` is a soft limit on Go runtime memory. [Go GC guide](https://go.dev/doc/gc-guide#Memory_limit)

In a separate production spot check on Linux AMD64 in hybrid mode, RSS reached 75.3 MiB shortly after several logins and later fell to about 55 MiB. The controlled ARM64 runs above used local storage and one login per instance.
