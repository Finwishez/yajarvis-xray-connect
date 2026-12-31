# YaJarvis Xray VPN v0.2.6-beta | VLESS + REALITY · Auto Failover

Экспериментальная версия для YaJarvis. Community beta, not an official YaJarvis or XTLS product.

## RU — Что нового

- **Надёжнее выбор резерва.** При стабильной сети все допущенные резервы получают очередь на проверку. Чтобы заменить исправный маршрут, новый узел должен трижды показать существенное преимущество.
- **Честный двухсекундный замер.** Медленный TLS больше не отсекается на 1,5 с, если HTTPS успевает завершиться за 2 с. При таймауте показывается время ожидания, а не «0 мс».
- **Защита от ложных переключений.** Сохранена ограниченная дополнительная проба до 4,5 с при временной сетевой ошибке. Проверяются только допущенные узлы, прямого обхода туннеля нет.
- **Новое название в каталоге:** YaJarvis Xray VPN (ранее Xray Connect). Совместимо с прежним ID, настройками и допусками; код не менялся после проверки предварительной 0.2.6.

## EN — What's new

- **Fair reserve rotation.** On a stable network each eligible reserve is revisited. A healthy route is replaced only after the same challenger wins three consecutive comparisons by a material margin; failures do not need to wait for three samples.
- **One two-second end-to-end budget.** TLS is no longer cut short by an earlier 1.5s stage limit. Timeout diagnostics report elapsed time, not a misleading zero.
- **Stable recovery.** The rate-limited 4.5s transient-failure check remains. Automatic mode still requires individually approved nodes and fail-closed routing, without direct fallback.
- **New catalog name:** YaJarvis Xray VPN (formerly Xray Connect), preserving plugin ID, storage, permissions and approvals. The binaries are identical to the initially tested 0.2.6 build.

## Проверка / Validation

- 43 synthetic Go tests (including the opt-in memory test), targeted race detector, go vet and a real framed-API1 subprocess smoke test. Both Linux ARM64 and ARMv7 packages were built with Go 1.26.12.
- **31.12.2026, Station Lite 2 (ARM64):** активный gRPC-маршрут прошёл штатные проверки Gemini 670 мс / YouTube 298 мс. Авто-режим включён, 21 сохранённый узел, 2 допущены. Резерв показал Gemini 1132 мс / таймаут YouTube 2001 мс во внутренней проверке.
- **31 Dec 2026, Station Lite 2 (ARM64):** the initially tested build passed stock checks on the active gRPC route: Gemini 670 ms / YouTube 298 ms. Auto mode enabled, 21 stored and two approved nodes. A reserve returned Gemini 1132 ms / YouTube timeout 2001 ms in an internal check.
- These are one-time observations. Actual provider-outage failover, prolonged use, power-cycle recovery and physical ARMv7 operation have not been established for this release. Neither TCP ping nor service HTTPS delay is equivalent to voice response latency. Internal keyless HTTPS checks do not prove account or region access.

## Обновление / Upgrade

1. Сохраните локальный приватный бэкап, проверьте свободные память/место и контрольную сумму ZIP для архитектуры колонки.
2. Установите поверх Xray Connect, не удаляя данные и штатный VPN YaJarvis.
3. Проверьте авторизованные тесты нужных сервисов. Для отката восстановите предыдущий ZIP той же архитектуры; при необходимости сначала верните прежний профиль в штатном VPN.

Back up your settings privately and verify disk/memory and the checksum of the ZIP for your speaker architecture. Update over the existing Xray Connect without deleting data or the stock YaJarvis VPN. Verify actual authenticated service tests; use the previous same-architecture package to roll back.

## Assets

| File | Purpose |
|---|---|
| jarvis-plugin-arm64.zip | Linux ARM64 speaker |
| jarvis-plugin-armv7.zip | Linux ARMv7 speaker |
| corresponding-source.tar.gz | Complete buildable source and licenses |
| SHA256SUMS | Checksums |

Choose one installable archive. Your provider subscription and credentials are not included. Do not share links or private backups. See README.md, BETA-QA.md and SECURITY.md for setup and limitations.
