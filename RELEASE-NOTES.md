# YaJarvis Xray VPN — VLESS, REALITY & Auto Failover

VPN для Яндекс Станции с автоматическим переключением

Experimental community pre-release / экспериментальное обновление сообщества.

## RU — Восстановление после сетевых сбоев
- Сохранена обычная проверка за 2 секунды. При временной сетевой ошибке подтверждённый оператором узел можно дополнительно проверить за 4,5 секунды (не более одной попытки за 10 секунд).
- Потеря локальной IPv4-сети закрывает выход. При её возвращении сбрасываются старые таймауты и адреса узлов разрешаются заново. Перестроение ограничено, чтобы избежать постоянных перезапусков при нестабильном Wi-Fi.
- Исправлено лишнее переключение после восстановления медленного, но рабочего маршрута. При недавнем успешном замере разрешена лишь краткая отсрочка закрытия уже активного узла при двойном таймауте, пока проходит проверка. Явный отказ или неверный TLS-сертификат не считаются успехом.
- Не меняется допуск: свежие 2/2 для нового маршрута, только подтверждённые оператором ID в авто-режиме, никакого прямого fallback. Проверка без ключа не доказывает доступность аккаунта. Оборванная сессия не переносится.

## EN — Recovery from transient network failures
- Keep the 2-second fast path. Add one bounded 4.5-second recovery probe for an operator-approved candidate when fast checks fail due to a transport/timeout issue; rate-limited to one per 10 seconds.
- Local IPv4 loss closes the data route. Upon recovery, reset stale health/cooldown and resolve peers again. Rate-limit engine rebuilds on flapping links.
- Avoid immediately invalidating a slow route that just passed checks. A double timeout on a recently healthy approved route permits only short grace during reserve/recovery validation. Explicit refusal or an invalid TLS certificate never counts as success.
- Operator trust, strict certificate verification and fresh 2/2 proof for opening a route are unchanged. No direct fallback; interrupted sessions do not migrate. A keyless check cannot prove account access.

## Validation / Проверка
- 40/40 Go tests, four consecutive simulated local link-loss/reconnect cycles through API1 panel and scheduler, race detector for scheduler recovery, go vet and host executable smoke test.
- Linux ARM64 / ARMv7 static ELF built with Go 1.26.12. ARM64 installation and basic operation were checked on a speaker; extended outage/reconnect testing on physical hardware and ARMv7 hardware validation are not established. No promise of guaranteed availability or latency.
- Сохраните локальную приватную копию данных и установите ZIP для своей архитектуры поверх установленного плагина. Проверьте штатные авторизованные тесты нужных сервисов. Для отката используйте предыдущий архив той же архитектуры. Не удаляйте данные.
- Back up local settings privately, update in place using the matching architecture and verify actual authenticated service calls. Restore the previous same-architecture package to roll back without clearing plugin data.

Assets: jarvis-plugin-arm64.zip, jarvis-plugin-armv7.zip, corresponding-source.tar.gz, SHA256SUMS.txt. Verify checksums. The plugin is a community project, not an official YaJarvis or XTLS product.
